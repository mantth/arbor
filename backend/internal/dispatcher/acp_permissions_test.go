package dispatcher

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/songsong/ateam/backend/internal/broker"
	"github.com/songsong/ateam/backend/internal/domain"
	"github.com/songsong/ateam/backend/internal/runtime"
	"github.com/songsong/ateam/backend/internal/service"
	"github.com/songsong/ateam/backend/internal/store"
)

func TestSupervisorInteractivePermissionLifecycle(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open("sqlite", filepath.Join(dir, "perm.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	br := broker.New("", 30*time.Second)
	defer br.Close()

	hub, err := service.NewHub(st, br, filepath.Join(dir, "files"), 30*time.Second)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	sup := NewSupervisor(hub, runtime.NewRegistry(), filepath.Join(dir, "logs"), 30*time.Second)

	var recorded []runtime.LogChunk
	decisionCh := make(chan runtime.ACPPermissionDecision, 1)
	errCh := make(chan error, 1)

	go func() {
		dec, err := sup.awaitInteractivePermission(
			context.Background(),
			"team_1",
			"run_1",
			"agt_1",
			"dms_1",
			runtime.ACPPermissionPrompt{
				ToolCallID: "tc_1",
				Title:      "Bash",
				ToolKind:   "execute",
				Command:    "ls -la",
				Options: []domain.ACPPermissionOption{
					{OptionID: "allow_1", Name: "Allow once", Kind: "allow_once"},
					{OptionID: "reject_1", Name: "Reject", Kind: "reject_once"},
				},
			},
			func(chunk runtime.LogChunk) {
				recorded = append(recorded, chunk)
			},
		)
		if err != nil {
			errCh <- err
			return
		}
		decisionCh <- dec
	}()

	// Wait until pending permission is registered.
	var permID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list := sup.ListPendingPermissions("team_1", "agt_1", "dms_1", "run_1")
		if len(list) == 1 {
			permID = list[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if permID == "" {
		t.Fatalf("expected pending permission to be registered")
	}

	resolved, err := sup.RespondPermission("team_1", permID, "selected", "allow_1")
	if err != nil {
		t.Fatalf("RespondPermission failed: %v", err)
	}
	if resolved.Status != domain.ACPPermissionStatusResolved || resolved.SelectedOptionID != "allow_1" {
		t.Fatalf("unexpected resolved permission: %+v", resolved)
	}

	select {
	case err := <-errCh:
		t.Fatalf("awaitInteractivePermission returned error: %v", err)
	case dec := <-decisionCh:
		if dec.Outcome != "selected" || dec.OptionID != "allow_1" {
			t.Fatalf("unexpected decision: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for permission decision")
	}

	if len(sup.ListPendingPermissions("team_1", "", "", "")) != 0 {
		t.Fatalf("expected pending permissions list to be empty after resolution")
	}
	if len(recorded) != 2 || recorded[0].Kind != domain.RunLogKindPermission || recorded[1].Kind != domain.RunLogKindPermission {
		t.Fatalf("expected pending + resolved permission log chunks, got %+v", recorded)
	}
}

func TestSupervisorACPModePersistence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open("sqlite", filepath.Join(dir, "mode.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	br := broker.New("", 30*time.Second)
	defer br.Close()

	hub, err := service.NewHub(st, br, filepath.Join(dir, "files"), 30*time.Second)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}
	human := domain.Actor{Type: domain.ActorHuman, ID: "human_commander", Name: "Commander", Role: "commander"}
	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "ACP Mode Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:        "claude-acp",
		Role:        domain.RoleDeveloper,
		RuntimeType: domain.RuntimeACP,
		BinaryPath:  "claude-code-acp",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	sess, err := hub.CreateDMSession(ctx, human, team.ID, agent.ID, service.CreateDMSessionInput{
		Title: "Mode Session",
	})
	if err != nil {
		t.Fatalf("create dm session: %v", err)
	}

	sup := NewSupervisor(hub, runtime.NewRegistry(), filepath.Join(dir, "logs"), 30*time.Second)

	// Cold-start query returns Claude Code ACP default modes.
	st0, err := sup.GetACPSessionState(ctx, human, team.ID, agent.ID, sess.ID)
	if err != nil {
		t.Fatalf("GetACPSessionState failed: %v", err)
	}
	if st0.CurrentModeID != "default" || len(st0.AvailableModes) < 4 {
		t.Fatalf("expected default mode and modes list on cold start, got %+v", st0)
	}

	// Switch mode before any ACP process is spawned -> persists on DM session.
	st1, err := sup.SetACPSessionMode(ctx, human, team.ID, agent.ID, sess.ID, "plan")
	if err != nil {
		t.Fatalf("SetACPSessionMode failed: %v", err)
	}
	if st1.CurrentModeID != "plan" {
		t.Fatalf("expected CurrentModeID=plan, got %+v", st1)
	}

	// Re-querying (simulating restart/reload) restores persisted mode.
	st2, err := sup.GetACPSessionState(ctx, human, team.ID, agent.ID, sess.ID)
	if err != nil {
		t.Fatalf("GetACPSessionState after set failed: %v", err)
	}
	if st2.CurrentModeID != "plan" {
		t.Fatalf("expected persisted mode=plan, got %+v", st2)
	}
}

