package access

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/songsong/arbor/backend/internal/domain"
)

func testRenderContext() RenderContext {
	return RenderContext{
		Agent: domain.Agent{
			ID:     "agt_test",
			TeamID: "team_test",
			Name:   "Backend Agent",
			Token:  "at_secret1234567890abcdef",
		},
		Team: domain.Team{
			ID:   "team_test",
			Name: "Core Platform",
		},
		ServerURL:  "http://127.0.0.1:8080",
		MCPURL:     "http://127.0.0.1:8080/mcp",
		BinaryPath: "/opt/arbor/bin/arbor",
		Lang:       "en",
	}
}

func TestBuiltinPlugins(t *testing.T) {
	reg := NewRegistry()
	cfg, err := reg.Render(testRenderContext())
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if len(cfg) != 3 {
		t.Fatalf("expected 3 built-in plugins, got %d", len(cfg))
	}
	if cfg[0].ID != "mcp-stdio" || cfg[1].ID != "mcp-http" || cfg[2].ID != "cli" {
		t.Fatalf("unexpected plugin order: %v %v %v", cfg[0].ID, cfg[1].ID, cfg[2].ID)
	}
	if !strings.Contains(cfg[0].Content, "/opt/arbor/bin/arbor") {
		t.Fatalf("stdio config missing resolved binary: %s", cfg[0].Content)
	}
	if !strings.Contains(cfg[0].Content, "at_secret1234567890abcdef") {
		t.Fatalf("stdio config missing agent token")
	}
	if !strings.Contains(cfg[1].Content, "http://127.0.0.1:8080/mcp") {
		t.Fatalf("http config missing MCP URL: %s", cfg[1].Content)
	}
	if !strings.Contains(cfg[2].Content, "at_secret1234567890abcdef") {
		t.Fatalf("CLI config missing agent token")
	}
}

func TestManifestPlugin(t *testing.T) {
	dir := t.TempDir()
	manifest := `{
  "id": "my-tool",
  "label": "My Tool",
  "icon": "wrench",
  "order": 100,
  "language": "json",
  "template": "{\"url\":\"{{mcp_url}}\",\"token\":\"{{agent_token}}\",\"team\":\"{{team_name}}\"}"
}`
	if err := os.WriteFile(filepath.Join(dir, "my-tool.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	if err := reg.LoadManifests(dir); err != nil {
		t.Fatalf("LoadManifests failed: %v", err)
	}
	cfg, err := reg.Render(testRenderContext())
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if len(cfg) != 4 {
		t.Fatalf("expected 4 plugins, got %d", len(cfg))
	}
	custom := cfg[3]
	if custom.ID != "my-tool" || custom.Label != "My Tool" {
		t.Fatalf("unexpected manifest plugin: %+v", custom)
	}
	if !strings.Contains(custom.Content, "http://127.0.0.1:8080/mcp") ||
		!strings.Contains(custom.Content, "at_secret1234567890abcdef") ||
		!strings.Contains(custom.Content, "Core Platform") {
		t.Fatalf("manifest placeholders were not rendered: %s", custom.Content)
	}
}

func TestManifestDuplicateDoesNotOverrideBuiltin(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"id":"cli","label":"CLI Override","template":"echo nope"}`
	if err := os.WriteFile(filepath.Join(dir, "cli.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	if err := reg.LoadManifests(dir); err == nil {
		t.Fatal("expected duplicate manifest id to be reported")
	}
	cfg, err := reg.Render(testRenderContext())
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if len(cfg) != 3 {
		t.Fatalf("duplicate manifest should not add a plugin, got %d", len(cfg))
	}
	for _, item := range cfg {
		if item.ID == "cli" && item.Label == "CLI Override" {
			t.Fatal("duplicate manifest overrode built-in plugin")
		}
	}
}

func TestSyncTargets(t *testing.T) {
	reg := NewRegistry()
	targets := reg.SyncTargets()
	if len(targets) < 3 {
		t.Fatalf("expected at least 3 IDE sync targets, got %d", len(targets))
	}
	if _, ok := reg.SyncTarget("cursor"); !ok {
		t.Fatal("expected cursor sync target")
	}
	if _, ok := reg.SyncTarget("missing"); ok {
		t.Fatal("unexpected missing sync target")
	}
}
