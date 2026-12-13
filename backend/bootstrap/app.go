package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/songsong/ateam/backend/internal/api"
	"github.com/songsong/ateam/backend/internal/broker"
	"github.com/songsong/ateam/backend/internal/config"
	"github.com/songsong/ateam/backend/internal/dispatcher"
	"github.com/songsong/ateam/backend/internal/runtime"
	"github.com/songsong/ateam/backend/internal/service"
	"github.com/songsong/ateam/backend/internal/store"
)

type Options struct {
	Addr                  string
	DBDriver              string
	DatabaseURL           string
	RedisURL              string
	StorageDir            string
	LogsDir               string
	AdminToken            string
	FrontendDistDir       string
	LeaseTimeout          time.Duration
	OnlineTTL             time.Duration
	RunTimeout            time.Duration
	RunRetentionDays      int
	RunMaxPerTeam         int
	SeedDemo              bool
	EnableLocalDispatcher bool
}

func OptionsFromEnv() Options {
	cfg := config.Load()
	logsDir := os.Getenv("ATEAM_LOGS_DIR")
	if logsDir == "" {
		logsDir = filepath.Join(filepath.Dir(cfg.StorageDir), "logs")
	}
	return Options{
		Addr:                  cfg.Addr,
		DBDriver:              cfg.DBDriver,
		DatabaseURL:           cfg.DatabaseURL,
		RedisURL:              cfg.RedisURL,
		StorageDir:            cfg.StorageDir,
		LogsDir:               logsDir,
		AdminToken:            cfg.AdminToken,
		FrontendDistDir:       cfg.FrontendDistDir,
		LeaseTimeout:          cfg.LeaseTimeout,
		OnlineTTL:             cfg.OnlineTTL,
		RunTimeout:            10 * time.Minute,
		RunRetentionDays:      cfg.RunRetentionDays,
		RunMaxPerTeam:         cfg.RunMaxPerTeam,
		SeedDemo:              os.Getenv("ATEAM_NO_SEED") != "true",
		EnableLocalDispatcher: os.Getenv("ATEAM_DISABLE_LOCAL_DISPATCHER") != "true",
	}
}

// EnsureLocalAdminToken loads or generates a persistent random admin token stored with 0600 permissions.
func EnsureLocalAdminToken(dataDir string) (string, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	tokenPath := filepath.Join(dataDir, "admin.token")
	if raw, err := os.ReadFile(tokenPath); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok, nil
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := "atc_" + hex.EncodeToString(buf)
	if err := os.WriteFile(tokenPath, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

type App struct {
	opts       Options
	store      *store.Store
	broker     *broker.Broker
	hub        *service.Hub
	supervisor *dispatcher.Supervisor
	terminals  *runtime.TerminalManager
	apiServer  *api.Server
	httpServer *http.Server
	listener   net.Listener
	baseURL    string
	errCh      chan error
}

func Start(ctx context.Context, opts Options) (*App, error) {
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:0"
	}
	if opts.LeaseTimeout <= 0 {
		opts.LeaseTimeout = 300 * time.Second
	}
	if opts.OnlineTTL <= 0 {
		opts.OnlineTTL = 45 * time.Second
	}
	if opts.RunTimeout <= 0 {
		opts.RunTimeout = 10 * time.Minute
	}
	if opts.LogsDir == "" {
		opts.LogsDir = "./data/logs"
	}

	st, err := store.Open(opts.DBDriver, opts.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("open store (%s): %w", opts.DBDriver, err)
	}
	if err := st.EnsureAgentWakePermission(context.Background()); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("apply agent.wake permission migration: %w", err)
	}
	if err := st.EnsureProjects(context.Background()); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("ensure projects: %w", err)
	}

	br := broker.New(opts.RedisURL, opts.OnlineTTL)

	hub, err := service.NewHub(st, br, opts.StorageDir, opts.LeaseTimeout)
	if err != nil {
		br.Close()
		_ = st.Close()
		return nil, fmt.Errorf("init hub: %w", err)
	}

	if opts.SeedDemo {
		if err := hub.SeedDemoIfEmpty(ctx); err != nil {
			log.Printf("[ateam] warning: demo seed failed: %v", err)
		}
	}

	ln, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		br.Close()
		_ = st.Close()
		return nil, fmt.Errorf("listen %s: %w", opts.Addr, err)
	}

	baseURL := resolveLocalBaseURL(ln.Addr())
	apiSrv := api.NewServer(hub, opts.AdminToken, opts.FrontendDistDir)

	var sup *dispatcher.Supervisor
	var terminals *runtime.TerminalManager
	if opts.EnableLocalDispatcher {
		terminals = runtime.NewTerminalManager()
		terminals.SetServerURL(baseURL)
		apiSrv.SetTerminalManager(terminals)

		reg := runtime.NewRegistry()
		sup = dispatcher.NewSupervisor(hub, reg, opts.LogsDir, opts.RunTimeout)
		if opts.RunRetentionDays > 0 || opts.RunMaxPerTeam > 0 {
			sup.SetRetentionPolicy(opts.RunRetentionDays, opts.RunMaxPerTeam)
		}
		sup.SetServerURL(baseURL)
		apiSrv.SetSupervisor(sup)
		sup.Start(context.Background())
	}

	httpSrv := &http.Server{
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	app := &App{
		opts:       opts,
		store:      st,
		broker:     br,
		hub:        hub,
		supervisor: sup,
		terminals:  terminals,
		apiServer:  apiSrv,
		httpServer: httpSrv,
		listener:   ln,
		baseURL:    baseURL,
		errCh:      make(chan error, 1),
	}

	go func() {
		log.Printf("[ateam] listening on %s (base=%s, db=%s, broker=%s, local_dispatcher=%v)",
			ln.Addr().String(), baseURL, st.Driver(), br.Backend(), opts.EnableLocalDispatcher)
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.errCh <- err
		}
		close(app.errCh)
	}()

	return app, nil
}

func (a *App) BaseURL() string    { return a.baseURL }
func (a *App) Addr() string       { return a.listener.Addr().String() }
func (a *App) AdminToken() string { return a.opts.AdminToken }
func (a *App) Err() <-chan error  { return a.errCh }

func (a *App) Shutdown(ctx context.Context) error {
	if a.supervisor != nil {
		a.supervisor.Stop()
	}
	if a.terminals != nil {
		_ = a.terminals.Close()
	}
	var firstErr error
	if a.httpServer != nil {
		if err := a.httpServer.Shutdown(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if a.apiServer != nil {
		a.apiServer.Close()
	}
	if a.broker != nil {
		a.broker.Close()
	}
	if a.store != nil {
		if err := a.store.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func resolveLocalBaseURL(addr net.Addr) string {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		return "http://" + addr.String()
	}
	host := tcpAddr.IP.String()
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%d", host, tcpAddr.Port)
}
