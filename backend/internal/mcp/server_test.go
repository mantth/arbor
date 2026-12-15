package mcp

import (
	"context"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/arbor/backend/internal/broker"
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/service"
	"github.com/songsong/arbor/backend/internal/store"
)

type recordingWaker struct {
	called  bool
	actorID string
	teamID  string
	agentID string
}

func (w *recordingWaker) TriggerAgent(_ context.Context, actor domain.Actor, teamID, agentID string) error {
	w.called = true
	w.actorID = actor.ID
	w.teamID = teamID
	w.agentID = agentID
	return nil
}

func TestWakeMemberToolUsesWaker(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	br := broker.New("", 30*time.Second)
	t.Cleanup(func() { br.Close() })
	hub, err := service.NewHub(st, br, t.TempDir(), 60*time.Second)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	agent := &domain.Agent{
		ID:          "agt_waker",
		TeamID:      "team_wake",
		Name:        "waker-agent",
		Role:        domain.RoleDeveloper,
		Permissions: []string{domain.PermAgentWake},
	}
	actor := domain.Actor{
		Type:   domain.ActorAgent,
		ID:     agent.ID,
		Name:   agent.Name,
		Role:   agent.Role,
		TeamID: agent.TeamID,
		Agent:  agent,
	}
	waker := &recordingWaker{}
	srv := NewServerWithWaker(hub, actor, waker)
	clientTransport, serverTransport := sdkmcp.NewInMemoryTransports()
	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "wake-test", Version: "1.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	found := false
	listProjectsFound := false
	for _, tool := range tools.Tools {
		if tool.Name == "wake_member" {
			found = true
		}
		if tool.Name == "list_projects" {
			listProjectsFound = true
		}
	}
	if !found {
		t.Fatal("wake_member tool is not registered")
	}
	if !listProjectsFound {
		t.Fatal("list_projects tool is not registered")
	}

	if _, err := clientSession.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "wake_member",
		Arguments: map[string]any{
			"agent_id": "target-agent",
		},
	}); err != nil {
		t.Fatalf("wake_member call failed: %v", err)
	}
	if !waker.called {
		t.Fatal("waker was not called")
	}
	if waker.actorID != actor.ID || waker.teamID != actor.TeamID || waker.agentID != "target-agent" {
		t.Fatalf("unexpected wake call: %+v", waker)
	}
}
