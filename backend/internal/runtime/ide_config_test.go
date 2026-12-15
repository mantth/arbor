package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncIDEMCPConfigMergeAndBackup(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mcp.json")

	// Seed an existing config with another server that must be preserved.
	existing := `{"mcpServers":{"other-tool":{"command":"npx","args":["other"]}}}`
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatalf("write seed config: %v", err)
	}

	res, err := SyncIDEMCPConfig(IDEClientCursor, "Backend Agent", "http://127.0.0.1:18080/mcp", "at_secret1234567890abcdef", cfgPath)
	if err != nil {
		t.Fatalf("SyncIDEMCPConfig failed: %v", err)
	}
	if res.ServerKey != "arbor-backend-agent" {
		t.Fatalf("unexpected server key: %s", res.ServerKey)
	}
	if res.BackupPath == "" {
		t.Fatalf("expected backup file to be created")
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read merged config: %v", err)
	}
	var parsed struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal merged config: %v", err)
	}
	if _, ok := parsed.MCPServers["other-tool"]; !ok {
		t.Fatalf("expected existing other-tool server to be preserved")
	}
	entry, ok := parsed.MCPServers["arbor-backend-agent"]
	if !ok {
		t.Fatalf("expected arbor-backend-agent entry")
	}
	if entry["url"] != "http://127.0.0.1:18080/mcp" {
		t.Fatalf("unexpected url: %v", entry["url"])
	}
}
