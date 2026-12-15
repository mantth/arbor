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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/songsong/ateam/backend/internal/api"
	"github.com/songsong/ateam/backend/internal/broker"
	"github.com/songsong/ateam/backend/internal/config"
	"github.com/songsong/ateam/backend/internal/dispatcher"
	"github.com/songsong/ateam/backend/internal/runtime"
	"github.com/songsong/ateam/backend/internal/service"
	"github.com/songsong/ateam/backend/internal/store"
)

const settingKeyMCPPort = "mcp_port"

type Options struct {
	Addr                  string
	MCPPort               int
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
		MCPPort:               cfg.MCPPort,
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
	mainPort   int
	errCh      chan error

	mcpMu          sync.Mutex
	mcpPort        int
	mcpListener    net.Listener
	mcpHTTPServer  *http.Server
	mcpBaseURL     string
	mcpFallbackErr string
	onMCPChanged   func(mcpURL string)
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
	mainPort := extractTCPPort(ln.Addr())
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
		mainPort:   mainPort,
		mcpBaseURL: baseURL,
		errCh:      make(chan error, 1),
	}

	apiSrv.SetMCPController(app)

	// Restore configured fixed MCP port (env override takes precedence over persisted DB setting).
	initialMCPPort := opts.MCPPort
	if initialMCPPort <= 0 {
		if rawPort, err := st.GetSetting(context.Background(), settingKeyMCPPort); err == nil && strings.TrimSpace(rawPort) != "" {
			if parsed, err := strconv.Atoi(strings.TrimSpace(rawPort)); err == nil && parsed >= 1024 && parsed <= 65535 {
				initialMCPPort = parsed
			}
		}
	}
	if initialMCPPort >= 1024 && initialMCPPort <= 65535 {
		if err := app.bindMCPPortLocked(initialMCPPort); err != nil {
			log.Printf("[ateam] warning: failed to bind saved MCP port %d, falling back to %s: %v", initialMCPPort, baseURL, err)
			app.mcpPort = initialMCPPort
			app.mcpBaseURL = baseURL
			app.mcpFallbackErr = err.Error()
		}
	}
	app.syncMCPURLTargets(app.MCPURL())

	go func() {
		log.Printf("[ateam] listening on %s (base=%s, mcp=%s, db=%s, broker=%s, local_dispatcher=%v)",
			ln.Addr().String(), baseURL, app.MCPURL(), st.Driver(), br.Backend(), opts.EnableLocalDispatcher)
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

func (a *App) MCPURL() string {
	return a.GetMCPSettings().MCPURL
}

func (a *App) SetOnMCPChanged(fn func(mcpURL string)) {
	a.mcpMu.Lock()
	a.onMCPChanged = fn
	a.mcpMu.Unlock()
}

func (a *App) GetMCPSettings() api.MCPSettings {
	a.mcpMu.Lock()
	defer a.mcpMu.Unlock()
	base := a.mcpBaseURL
	if base == "" {
		base = a.baseURL
	}
	activePort := a.mainPort
	fixed := false
	if a.mcpListener != nil {
		activePort = extractTCPPort(a.mcpListener.Addr())
		fixed = true
	} else if a.mcpPort > 0 && a.mcpPort == a.mainPort && a.mcpFallbackErr == "" {
		activePort = a.mainPort
		fixed = true
	}
	return api.MCPSettings{
		Port:          a.mcpPort,
		ActivePort:    activePort,
		BaseURL:       base,
		MCPURL:        base + "/mcp",
		Fixed:         fixed,
		FallbackError: a.mcpFallbackErr,
	}
}

func (a *App) UpdateMCPPort(ctx context.Context, port int) (api.MCPSettings, error) {
	if port != 0 && (port < 1024 || port > 65535) {
		return api.MCPSettings{}, fmt.Errorf("port must be 0 (random) or between 1024 and 65535")
	}

	a.mcpMu.Lock()
	if port == 0 {
		a.closeMCPListenerLocked()
		a.mcpPort = 0
		a.mcpBaseURL = a.baseURL
		a.mcpFallbackErr = ""
	} else if port != a.mcpPort || a.mcpFallbackErr != "" {
		if err := a.bindMCPPortLocked(port); err != nil {
			a.mcpMu.Unlock()
			return api.MCPSettings{}, err
		}
	}
	cb := a.onMCPChanged
	a.mcpMu.Unlock()

	if err := a.store.SetSetting(ctx, settingKeyMCPPort, strconv.Itoa(port)); err != nil {
		return api.MCPSettings{}, fmt.Errorf("persist mcp port: %w", err)
	}

	settings := a.GetMCPSettings()
	a.syncMCPURLTargets(settings.MCPURL)
	if cb != nil {
		cb(settings.MCPURL)
	}
	log.Printf("[ateam] MCP port updated: configured=%d active=%d url=%s", settings.Port, settings.ActivePort, settings.MCPURL)
	return settings, nil
}

func (a *App) bindMCPPortLocked(port int) error {
	if port == a.mainPort {
		a.closeMCPListenerLocked()
		a.mcpPort = port
		a.mcpBaseURL = a.baseURL
		a.mcpFallbackErr = ""
		return nil
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	a.closeMCPListenerLocked()

	srv := &http.Server{
		Handler:           a.apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	a.mcpListener = ln
	a.mcpHTTPServer = srv
	a.mcpPort = port
	a.mcpBaseURL = resolveLocalBaseURL(ln.Addr())
	a.mcpFallbackErr = ""

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[ateam] dedicated MCP listener (%s) stopped: %v", addr, err)
		}
	}()
	return nil
}

func (a *App) closeMCPListenerLocked() {
	if a.mcpHTTPServer != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = a.mcpHTTPServer.Shutdown(shutCtx)
		cancel()
		a.mcpHTTPServer = nil
	}
	if a.mcpListener != nil {
		_ = a.mcpListener.Close()
		a.mcpListener = nil
	}
}

func (a *App) syncMCPURLTargets(mcpURL string) {
	if a.supervisor != nil {
		a.supervisor.SetMCPServerURL(mcpURL)
	}
	if a.terminals != nil {
		a.terminals.SetMCPServerURL(mcpURL)
	}
}

func (a *App) Shutdown(ctx context.Context) error {
	if a.supervisor != nil {
		a.supervisor.Stop()
	}
	if a.terminals != nil {
		_ = a.terminals.Close()
	}
	a.mcpMu.Lock()
	a.closeMCPListenerLocked()
	a.mcpMu.Unlock()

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

func extractTCPPort(addr net.Addr) int {
	if tcpAddr, ok := addr.(*net.TCPAddr); ok {
		return tcpAddr.Port
	}
	return 0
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
