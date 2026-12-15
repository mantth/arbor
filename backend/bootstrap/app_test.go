package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func reserveFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestMCPFixedPortLiveSwitchAndPersistence(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ateam.db")
	token := "test-admin-token"

	opts := Options{
		Addr:                  "127.0.0.1:0",
		DBDriver:              "sqlite",
		DatabaseURL:           dbPath,
		StorageDir:            filepath.Join(dir, "files"),
		LogsDir:               filepath.Join(dir, "logs"),
		AdminToken:            token,
		SeedDemo:              false,
		EnableLocalDispatcher: true,
	}

	app, err := Start(context.Background(), opts)
	if err != nil {
		t.Fatalf("start app: %v", err)
	}

	initial := app.GetMCPSettings()
	if initial.Fixed || initial.Port != 0 {
		t.Fatalf("expected initial random MCP port, got %+v", initial)
	}

	fixedPort := reserveFreePort(t)
	body, _ := json.Marshal(map[string]int{"port": fixedPort})
	req, _ := http.NewRequest(http.MethodPut, app.BaseURL()+"/api/v1/local/mcp-settings", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		_ = app.Shutdown(context.Background())
		t.Fatalf("PUT mcp-settings failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = app.Shutdown(context.Background())
		t.Fatalf("expected 200 on PUT mcp-settings, got %d", resp.StatusCode)
	}

	updated := app.GetMCPSettings()
	if !updated.Fixed || updated.Port != fixedPort || updated.ActivePort != fixedPort {
		_ = app.Shutdown(context.Background())
		t.Fatalf("expected fixed MCP port %d, got %+v", fixedPort, updated)
	}
	if updated.MCPURL != fmt.Sprintf("http://127.0.0.1:%d/mcp", fixedPort) {
		_ = app.Shutdown(context.Background())
		t.Fatalf("unexpected MCP URL: %s", updated.MCPURL)
	}

	// Verify the dedicated fixed port actually serves HTTP requests immediately.
	healthResp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/v1/health", fixedPort))
	if err != nil {
		_ = app.Shutdown(context.Background())
		t.Fatalf("GET health on fixed MCP port failed: %v", err)
	}
	_ = healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		_ = app.Shutdown(context.Background())
		t.Fatalf("expected 200 health on fixed MCP port, got %d", healthResp.StatusCode)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := app.Shutdown(shutCtx); err != nil {
		cancel()
		t.Fatalf("shutdown app1: %v", err)
	}
	cancel()

	// Restart against the same DB and verify fixed MCP port is restored automatically.
	app2, err := Start(context.Background(), opts)
	if err != nil {
		t.Fatalf("restart app2: %v", err)
	}
	defer func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = app2.Shutdown(ctx)
	}()

	restored := app2.GetMCPSettings()
	if !restored.Fixed || restored.Port != fixedPort || restored.ActivePort != fixedPort {
		t.Fatalf("expected restored fixed MCP port %d, got %+v", fixedPort, restored)
	}

	// Switch back to random port (0) and verify persistence & cleanup.
	reset, err := app2.UpdateMCPPort(context.Background(), 0)
	if err != nil {
		t.Fatalf("reset MCP port to random failed: %v", err)
	}
	if reset.Fixed || reset.Port != 0 {
		t.Fatalf("expected random MCP port after reset, got %+v", reset)
	}
}
