package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

const (
	IDEClientCursor        = "cursor"
	IDEClientWindsurf      = "windsurf"
	IDEClientClaudeDesktop = "claude_desktop"
)

type SyncResult struct {
	ClientType string `json:"client_type"`
	ServerKey  string `json:"server_key"`
	ConfigPath string `json:"config_path"`
	BackupPath string `json:"backup_path,omitempty"`
}

func ListIDEClients() []domain.IDEClientInfo {
	home, _ := os.UserHomeDir()
	defs := []struct {
		typ   string
		label string
		path  string
	}{
		{
			typ:   IDEClientCursor,
			label: "Cursor",
			path:  filepath.Join(home, ".cursor", "mcp.json"),
		},
		{
			typ:   IDEClientWindsurf,
			label: "Windsurf",
			path:  filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"),
		},
		{
			typ:   IDEClientClaudeDesktop,
			label: "Claude Desktop",
			path:  claudeDesktopConfigPath(home),
		},
	}

	out := make([]domain.IDEClientInfo, 0, len(defs))
	for _, d := range defs {
		_, fileErr := os.Stat(d.path)
		_, dirErr := os.Stat(filepath.Dir(d.path))
		out = append(out, domain.IDEClientInfo{
			Type:       d.typ,
			Label:      d.label,
			ConfigPath: d.path,
			Exists:     fileErr == nil,
			Detected:   fileErr == nil || dirErr == nil,
		})
	}
	return out
}

func claudeDesktopConfigPath(home string) string {
	switch goruntime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Claude", "claude_desktop_config.json")
		}
		return filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	default:
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}

func resolveIDEConfigPath(clientType string) (string, error) {
	for _, c := range ListIDEClients() {
		if c.Type == clientType {
			return c.ConfigPath, nil
		}
	}
	return "", fmt.Errorf("unsupported IDE client type: %s", clientType)
}

// SyncIDEMCPConfig merges the agent's Arbor MCP server entry into the target IDE's config file with automatic backup.
func SyncIDEMCPConfig(clientType, agentName, mcpURL, token, configPathOverride string) (SyncResult, error) {
	cfgPath := strings.TrimSpace(configPathOverride)
	if cfgPath == "" {
		var err error
		cfgPath, err = resolveIDEConfigPath(clientType)
		if err != nil {
			return SyncResult{}, err
		}
	}

	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return SyncResult{}, fmt.Errorf("create config directory: %w", err)
	}

	root := make(map[string]any)
	var backupPath string
	if raw, err := os.ReadFile(cfgPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return SyncResult{}, fmt.Errorf("parse existing IDE config %s: %w", cfgPath, err)
		}
		backupPath = fmt.Sprintf("%s.bak.%s", cfgPath, time.Now().UTC().Format("20060102-150405"))
		if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
			return SyncResult{}, fmt.Errorf("write backup file: %w", err)
		}
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = make(map[string]any)
	}

	serverKey := "arbor-" + sanitizeServerKey(agentName)
	servers[serverKey] = map[string]any{
		"type": "http",
		"url":  mcpURL,
		"headers": map[string]string{
			"Authorization": "Bearer " + token,
		},
	}
	root["mcpServers"] = servers

	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return SyncResult{}, err
	}
	encoded = append(encoded, '\n')

	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, encoded, 0o600); err != nil {
		return SyncResult{}, fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return SyncResult{}, fmt.Errorf("replace config file: %w", err)
	}

	return SyncResult{
		ClientType: clientType,
		ServerKey:  serverKey,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
	}, nil
}
