package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var manifestIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// DefaultManifestDir returns the directory scanned for declarative access
// plugins. ARBOR_ACCESS_PLUGINS_DIR overrides the per-user default.
func DefaultManifestDir() string {
	if dir := strings.TrimSpace(os.Getenv("ARBOR_ACCESS_PLUGINS_DIR")); dir != "" {
		return dir
	}
	configDir, err := os.UserConfigDir()
	if err != nil || configDir == "" {
		return ""
	}
	return filepath.Join(configDir, "arbor", "access-plugins")
}

type manifest struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Labels   map[string]string `json:"labels"`
	Icon     string            `json:"icon"`
	Order    int               `json:"order"`
	Language string            `json:"language"`
	Template string            `json:"template"`
}

type manifestPlugin struct {
	id       string
	label    string
	labels   map[string]string
	icon     string
	order    int
	language string
	template string
}

func (p manifestPlugin) ID() string {
	return p.id
}

func (p manifestPlugin) Render(ctx RenderContext) (PluginConfig, error) {
	replacer := strings.NewReplacer(
		"{{server_url}}", ctx.ServerURL,
		"{{mcp_url}}", ctx.MCPURL,
		"{{agent_id}}", ctx.Agent.ID,
		"{{agent_name}}", ctx.Agent.Name,
		"{{agent_token}}", ctx.Agent.Token,
		"{{team_id}}", ctx.Team.ID,
		"{{team_name}}", ctx.Team.Name,
		"{{arbor_binary}}", ctx.BinaryPath,
	)
	label := p.label
	if localizedLabel := strings.TrimSpace(p.labels[ctx.Lang]); localizedLabel != "" {
		label = localizedLabel
	}
	return PluginConfig{
		ID:       p.id,
		Label:    label,
		Icon:     p.icon,
		Order:    p.order,
		Language: p.language,
		Content:  replacer.Replace(p.template),
	}, nil
}

// LoadManifests loads declarative JSON plugins from dir. A missing directory is
// not an error. Invalid files are skipped and reported in the returned error.
func (r *Registry) LoadManifests(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read access plugins dir: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	var errs []error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		var m manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		m.ID = strings.TrimSpace(m.ID)
		m.Label = strings.TrimSpace(m.Label)
		m.Icon = strings.TrimSpace(m.Icon)
		m.Language = strings.TrimSpace(m.Language)
		if !manifestIDPattern.MatchString(m.ID) {
			errs = append(errs, fmt.Errorf("%s: invalid plugin id %q", path, m.ID))
			continue
		}
		if m.Label == "" {
			m.Label = m.ID
		}
		if m.Icon == "" {
			m.Icon = "plug"
		}
		if m.Language == "" {
			m.Language = "text"
		}
		if m.Order <= 0 {
			m.Order = 100
		}
		if strings.TrimSpace(m.Template) == "" {
			errs = append(errs, fmt.Errorf("%s: template is required", path))
			continue
		}
		plugin := manifestPlugin{
			id:       m.ID,
			label:    m.Label,
			labels:   m.Labels,
			icon:     m.Icon,
			order:    m.Order,
			language: m.Language,
			template: m.Template,
		}
		if !r.RegisterPlugin(plugin) {
			errs = append(errs, fmt.Errorf("%s: duplicate plugin id %q", path, m.ID))
		}
	}
	return errors.Join(errs...)
}
