package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/songsong/ateam/backend/bootstrap"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func resolveDesktopDataDir() string {
	if custom := os.Getenv("ATEAM_DATA_DIR"); custom != "" {
		return custom
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".ateam")
	}
	return filepath.Join(cfgDir, "ATeam")
}

func main() {
	dataDir := resolveDesktopDataDir()
	adminToken, err := bootstrap.EnsureLocalAdminToken(dataDir)
	if err != nil {
		log.Fatalf("[ateam-desktop] failed to prepare admin token: %v", err)
	}

	// Start embedded ATeam engine on 127.0.0.1:0 (random local port).
	engine, err := bootstrap.Start(context.Background(), bootstrap.Options{
		Addr:                  "127.0.0.1:0",
		DBDriver:              "sqlite",
		DatabaseURL:           filepath.Join(dataDir, "ateam.db"),
		StorageDir:            filepath.Join(dataDir, "files"),
		LogsDir:               filepath.Join(dataDir, "logs"),
		AdminToken:            adminToken,
		LeaseTimeout:          300 * time.Second,
		OnlineTTL:             45 * time.Second,
		RunTimeout:            10 * time.Minute,
		SeedDemo:              true,
		EnableLocalDispatcher: true,
	})
	if err != nil {
		log.Fatalf("[ateam-desktop] failed to start embedded engine: %v", err)
	}

	connInfo := ConnectionInfo{
		IsDesktop:  true,
		BaseURL:    engine.BaseURL(),
		MCPURL:     engine.MCPURL(),
		AdminToken: engine.AdminToken(),
		DataDir:    dataDir,
	}
	nativeSvc := NewNativeService(connInfo)

	quitting := false

	app := application.New(application.Options{
		Name:        "ATeam",
		Description: "Local Multi-Agent Collaboration Hub",
		Icon:        appIconPNG,
		Services: []application.Service{
			application.NewService(nativeSvc),
		},
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(frontendAssetsFS()),
			Middleware: DesktopBridgeMiddleware(nativeSvc),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: func() {
			quitting = true
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := engine.Shutdown(ctx); err != nil {
				log.Printf("[ateam-desktop] engine shutdown warning: %v", err)
			}
		},
	})
	nativeSvc.SetApp(app)

	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "main",
		Title:           "ATeam · Local Multi-Agent Hub",
		Width:           1320,
		Height:          860,
		MinWidth:        980,
		MinHeight:       640,
		InitialPosition: application.WindowCentered,
		URL:             "/",
	})

	// Closing the window hides it to the system tray so local agent dispatch keeps running.
	mainWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting {
			mainWindow.Hide()
			e.Cancel()
		}
	})

	// System Tray for background operation & quick actions.
	tray := app.SystemTray.New()
	tray.SetIcon(trayIconPNG)
	tray.SetTooltip("ATeam · Local Multi-Agent Hub (" + engine.BaseURL() + ")")
	trayMenu := app.NewMenu()
	trayMenu.Add("Show ATeam").OnClick(func(ctx *application.Context) {
		mainWindow.Show()
		mainWindow.Focus()
	})
	mcpMenuItem := trayMenu.Add("Local MCP: " + connInfo.MCPURL)
	mcpMenuItem.SetEnabled(false)
	trayMenu.AddSeparator()
	trayMenu.Add("Quit ATeam").OnClick(func(ctx *application.Context) {
		quitting = true
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	tray.OnClick(func() {
		mainWindow.Show()
		mainWindow.Focus()
	})

	engine.SetOnMCPChanged(func(mcpURL string) {
		nativeSvc.UpdateMCPURL(mcpURL)
		mcpMenuItem.SetLabel("Local MCP: " + mcpURL)
		trayMenu.Update()
	})

	if err := app.Run(); err != nil {
		log.Fatalf("[ateam-desktop] runtime error: %v", err)
	}
}
