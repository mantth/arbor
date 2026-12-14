package runtime

import (
	"context"
	"fmt"

	"github.com/songsong/ateam/backend/internal/domain"
)

type Registry struct {
	order    []string
	adapters map[string]Adapter
}

func NewRegistry() *Registry {
	r := &Registry{
		adapters: make(map[string]Adapter),
	}
	r.Register(NewClaudeCodeAdapter())
	r.Register(NewCodexAdapter())
	r.Register(NewACPAdapter())
	r.Register(NewCustomCmdAdapter())
	return r
}

func (r *Registry) Register(a Adapter) {
	if _, exists := r.adapters[a.Type()]; !exists {
		r.order = append(r.order, a.Type())
	}
	r.adapters[a.Type()] = a
}

func (r *Registry) Get(runtimeType string) (Adapter, error) {
	a, ok := r.adapters[runtimeType]
	if !ok {
		return nil, fmt.Errorf("unsupported local runtime type: %s", runtimeType)
	}
	return a, nil
}

func (r *Registry) DetectAll(ctx context.Context) []domain.DetectedRuntime {
	out := make([]domain.DetectedRuntime, 0, len(r.order))
	for _, rt := range r.order {
		out = append(out, r.adapters[rt].Detect(ctx, ""))
	}
	return out
}

func (r *Registry) Test(ctx context.Context, runtimeType, binaryOverride string) (domain.DetectedRuntime, error) {
	a, err := r.Get(runtimeType)
	if err != nil {
		return domain.DetectedRuntime{}, err
	}
	return a.Detect(ctx, binaryOverride), nil
}

// EvictAgent discards any cached session or process state for an agent across
// stateful adapters (for example the persistent ACP process pool). The next run
// then starts from a clean session.
func (r *Registry) EvictAgent(agentID string) {
	if agentID == "" {
		return
	}
	for _, a := range r.adapters {
		if evictor, ok := a.(interface{ EvictAgent(string) }); ok {
			evictor.EvictAgent(agentID)
		}
	}
}

// EvictAgentSession discards cached process state for a single session scope of
// an agent (e.g., "" for the shared room/group session or "dm:<id>" for a DM
// session) without disturbing other sessions of the same agent.
func (r *Registry) EvictAgentSession(agentID, sessionKey string) {
	if agentID == "" {
		return
	}
	for _, a := range r.adapters {
		if evictor, ok := a.(interface{ EvictAgentSession(string, string) }); ok {
			evictor.EvictAgentSession(agentID, sessionKey)
		}
	}
}

// Close shuts down any stateful adapters (such as persistent ACP process pools).
func (r *Registry) Close() {
	for _, a := range r.adapters {
		if closer, ok := a.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
}
