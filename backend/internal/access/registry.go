package access

import (
	"sort"
	"strings"

	"github.com/songsong/arbor/backend/internal/domain"
)

// Registry holds the active access plugins and IDE sync targets.
type Registry struct {
	plugins   []Plugin
	pluginIDs map[string]struct{}
	targets   []SyncTarget
	targetIDs map[string]struct{}
}

// NewRegistry returns a registry preloaded with the built-in access methods and
// IDE sync targets.
func NewRegistry() *Registry {
	reg := &Registry{
		pluginIDs: make(map[string]struct{}),
		targetIDs: make(map[string]struct{}),
	}
	registerBuiltinPlugins(reg)
	registerBuiltinSyncTargets(reg)
	return reg
}

// RegisterPlugin adds a plugin if its ID is new.
func (r *Registry) RegisterPlugin(p Plugin) bool {
	if p == nil {
		return false
	}
	id := strings.TrimSpace(p.ID())
	if id == "" {
		return false
	}
	if _, exists := r.pluginIDs[id]; exists {
		return false
	}
	r.pluginIDs[id] = struct{}{}
	r.plugins = append(r.plugins, p)
	return true
}

// RegisterSyncTarget adds a sync target if its ID is new.
func (r *Registry) RegisterSyncTarget(t SyncTarget) bool {
	if t == nil {
		return false
	}
	id := strings.TrimSpace(t.ID())
	if id == "" {
		return false
	}
	if _, exists := r.targetIDs[id]; exists {
		return false
	}
	r.targetIDs[id] = struct{}{}
	r.targets = append(r.targets, t)
	return true
}

// Render returns the access tabs for one agent, sorted by plugin order.
func (r *Registry) Render(ctx RenderContext) ([]PluginConfig, error) {
	out := make([]PluginConfig, 0, len(r.plugins))
	for _, p := range r.plugins {
		cfg, err := p.Render(ctx)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(cfg.ID) == "" {
			cfg.ID = p.ID()
		}
		if strings.TrimSpace(cfg.Content) == "" {
			continue
		}
		out = append(out, cfg)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Label < out[j].Label
	})
	return out, nil
}

// SyncTargets returns metadata for every registered sync target.
func (r *Registry) SyncTargets() []domain.IDEClientInfo {
	out := make([]domain.IDEClientInfo, 0, len(r.targets))
	for _, t := range r.targets {
		out = append(out, t.Info())
	}
	return out
}

// SyncTarget looks up a sync target by ID.
func (r *Registry) SyncTarget(id string) (SyncTarget, bool) {
	for _, t := range r.targets {
		if t.ID() == id {
			return t, true
		}
	}
	return nil, false
}
