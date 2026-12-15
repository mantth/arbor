// Package access renders agent access/configuration snippets and sync targets
// through a small plugin registry. Built-in plugins cover Arbor MCP and CLI
// access; declarative manifest plugins can add more access methods.
package access

import (
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/runtime"
)

// RenderContext contains everything a built-in or manifest plugin may expose.
type RenderContext struct {
	Agent      domain.Agent
	Team       domain.Team
	ServerURL  string
	MCPURL     string
	BinaryPath string
	Lang       string
}

// PluginConfig is one rendered access tab in the UI.
type PluginConfig struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Icon     string `json:"icon"`
	Order    int    `json:"order"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

// Plugin renders a single access method.
type Plugin interface {
	ID() string
	Render(ctx RenderContext) (PluginConfig, error)
}

// SyncContext describes the agent and server that a sync target should use.
type SyncContext struct {
	Agent     domain.Agent
	Team      domain.Team
	ServerURL string
	MCPURL    string
}

// SyncTarget is an external client (IDE, editor, desktop app) that can receive
// the agent's Arbor MCP configuration.
type SyncTarget interface {
	ID() string
	Info() domain.IDEClientInfo
	Sync(ctx SyncContext) (runtime.SyncResult, error)
}
