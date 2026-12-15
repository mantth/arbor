package access

import (
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/runtime"
)

func registerBuiltinSyncTargets(reg *Registry) {
	for _, client := range runtime.ListIDEClients() {
		reg.RegisterSyncTarget(ideSyncTarget{info: client})
	}
}

type ideSyncTarget struct {
	info domain.IDEClientInfo
}

func (t ideSyncTarget) ID() string {
	return t.info.Type
}

func (t ideSyncTarget) Info() domain.IDEClientInfo {
	return t.info
}

func (t ideSyncTarget) Sync(ctx SyncContext) (runtime.SyncResult, error) {
	return runtime.SyncIDEMCPConfig(t.info.Type, ctx.Agent.Name, ctx.MCPURL, ctx.Agent.Token, "")
}
