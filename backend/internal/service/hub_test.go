package service_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/arbor/backend/internal/broker"
	"github.com/songsong/arbor/backend/internal/domain"
	arbormcp "github.com/songsong/arbor/backend/internal/mcp"
	"github.com/songsong/arbor/backend/internal/service"
	"github.com/songsong/arbor/backend/internal/store"
)

func setupTestHub(t *testing.T, dbPath string) (*service.Hub, func()) {
	t.Helper()
	st, err := store.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	br := broker.New("", 30*time.Second)
	storageDir := filepath.Join(filepath.Dir(dbPath), "files")
	hub, err := service.NewHub(st, br, storageDir, 5*time.Minute)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}
	return hub, func() {
		br.Close()
		_ = st.Close()
	}
}

func humanActor() domain.Actor {
	return domain.Actor{Type: domain.ActorHuman, ID: "human_1", Name: "Commander", Role: "commander"}
}

func agentActor(a *domain.Agent) domain.Actor {
	return domain.Actor{Type: domain.ActorAgent, ID: a.ID, Name: a.Name, Role: a.Role, TeamID: a.TeamID, Agent: a}
}

func TestTeamIsolationAndRBAC(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "arbor.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	teamA, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "Team Alpha"})
	if err != nil {
		t.Fatalf("create team A: %v", err)
	}
	teamB, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "Team Beta"})
	if err != nil {
		t.Fatalf("create team B: %v", err)
	}

	devA, err := hub.CreateAgent(ctx, humanActor(), teamA.ID, service.CreateAgentInput{
		Name:         "dev-alpha",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create devA: %v", err)
	}
	obsA, err := hub.CreateAgent(ctx, humanActor(), teamA.ID, service.CreateAgentInput{
		Name:         "obs-alpha",
		Role:         domain.RoleObserver,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create obsA: %v", err)
	}
	devB, err := hub.CreateAgent(ctx, humanActor(), teamB.ID, service.CreateAgentInput{
		Name:         "dev-beta",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create devB: %v", err)
	}

	// Cross-team isolation: devA cannot list Team B's agents or send messages to Team B.
	if _, err := hub.ListAgents(ctx, agentActor(devA), teamB.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for cross-team ListAgents, got %v", err)
	}
	if _, err := hub.SendMessage(ctx, agentActor(devA), teamB.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{devB.ID},
		Body:           "intrusion",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for cross-team SendMessage, got %v", err)
	}

	// RBAC: Observer cannot send messages or upload files, but CAN submit feedback.
	if _, err := hub.SendMessage(ctx, agentActor(obsA), teamA.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{devA.ID},
		Body:           "should fail",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for observer SendMessage, got %v", err)
	}
	if _, err := hub.UploadFile(ctx, agentActor(obsA), teamA.ID, "a.txt", "text/plain", "", strings.NewReader("hi")); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for observer UploadFile, got %v", err)
	}
}

func TestUpdateTeam(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "arbor.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{
		Name:        "Original Team",
		Description: "original description",
	})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	agent, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "member",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	newName := "Renamed Team"
	newDescription := "updated description"
	updated, err := hub.UpdateTeam(ctx, humanActor(), team.ID, service.UpdateTeamInput{
		Name:        &newName,
		Description: &newDescription,
	})
	if err != nil {
		t.Fatalf("update team: %v", err)
	}
	if updated.Name != newName || updated.Description != newDescription {
		t.Fatalf("unexpected updated team: %+v", updated)
	}
	reloaded, err := hub.GetTeam(ctx, humanActor(), team.ID)
	if err != nil {
		t.Fatalf("get team after update: %v", err)
	}
	if reloaded.Name != newName || reloaded.Description != newDescription {
		t.Fatalf("team was not persisted: %+v", reloaded)
	}

	if _, err := hub.UpdateTeam(ctx, agentActor(agent), team.ID, service.UpdateTeamInput{Name: &newName}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for agent update, got %v", err)
	}
	empty := "  "
	if _, err := hub.UpdateTeam(ctx, humanActor(), team.ID, service.UpdateTeamInput{Name: &empty}); !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for empty name, got %v", err)
	}
}

func TestApprovalFlowAndBidirectionalFeedback(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "arbor.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "Core"})
	fe, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "frontend-agent",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	be, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "backend-agent",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})
	reviewer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "reviewer-agent",
		Role:         domain.RoleReviewer,
		ApprovalMode: domain.ApprovalModeAuto,
	})

	// Frontend uploads a spec file and sends a handoff to Backend (require_approval).
	file, err := hub.UploadFile(ctx, agentActor(fe), team.ID, "spec.md", "text/markdown", "API spec", strings.NewReader("# Spec v1"))
	if err != nil {
		t.Fatalf("upload file: %v", err)
	}
	msg, err := hub.SendMessage(ctx, agentActor(fe), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{be.Name},
		Kind:           domain.MessageKindHandoff,
		Title:          "Implement Spec v1",
		Body:           "Please implement endpoints in spec.md",
		FileIDs:        []string{file.ID},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}

	// Backend should NOT see the message yet because it awaits approval.
	inboxBefore, err := hub.PollInbox(ctx, agentActor(be), team.ID, "", 0, false, true, 10, true)
	if err != nil {
		t.Fatalf("poll inbox before approval: %v", err)
	}
	if len(inboxBefore) != 0 {
		t.Fatalf("expected 0 inbox items before approval, got %d", len(inboxBefore))
	}

	// Developer cannot approve; Reviewer agent CAN approve (human_or_agent).
	apps, err := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if err != nil || len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d (err=%v)", len(apps), err)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(fe), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for developer reviewing approval, got %v", err)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(reviewer), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
		Note:     "Looks solid, go ahead!",
	}); err != nil {
		t.Fatalf("reviewer approve failed: %v", err)
	}

	// Now Backend sees the message + attachment in inbox!
	inboxAfter, err := hub.PollInbox(ctx, agentActor(be), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(inboxAfter) != 1 {
		t.Fatalf("expected 1 inbox item after approval, got %d (err=%v)", len(inboxAfter), err)
	}
	if len(inboxAfter[0].Message.Files) != 1 || inboxAfter[0].Message.Files[0].ID != file.ID {
		t.Fatalf("expected attached file %s on delivered message", file.ID)
	}

	// Bidirectional feedback: Human leaves a suggestion on the message -> Frontend receives durable notice.
	if _, err := hub.CreateFeedback(ctx, humanActor(), team.ID, service.CreateFeedbackInput{
		MessageID: msg.ID,
		Kind:      domain.FeedbackSuggestion,
		Content:   "Also add pagination cursor to GET /items",
	}); err != nil {
		t.Fatalf("create feedback: %v", err)
	}

	feInbox1, err := hub.PollInbox(ctx, agentActor(fe), team.ID, "", 0, false, true, 10, true)
	if err != nil {
		t.Fatalf("poll fe inbox (1st): %v", err)
	}
	if len(feInbox1) != 1 {
		t.Fatalf("expected 1 head-of-line notice under strict FIFO, got %d", len(feInbox1))
	}
	if _, err := hub.AckDelivery(ctx, agentActor(fe), team.ID, feInbox1[0].Delivery.ID, "noted"); err != nil {
		t.Fatalf("ack 1st notice: %v", err)
	}
	feInbox2, err := hub.PollInbox(ctx, agentActor(fe), team.ID, "", 0, false, true, 10, true)
	if err != nil {
		t.Fatalf("poll fe inbox (2nd): %v", err)
	}
	if len(feInbox2) != 1 {
		t.Fatalf("expected 2nd durable notice (feedback) after acking 1st, got %d", len(feInbox2))
	}
}

func TestPersistenceAndOfflineRedelivery(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "persist.db")

	// Phase 1: Send message while recipient is offline, then simulate full server restart!
	hub1, cleanup1 := setupTestHub(t, dbPath)
	team, _ := hub1.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "PersistTeam"})
	sender, _ := hub1.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "sender", Role: domain.RoleLead, ApprovalMode: domain.ApprovalModeAuto})
	worker, _ := hub1.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "worker", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})

	_, err := hub1.SendMessage(ctx, agentActor(sender), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{worker.ID},
		Kind:           domain.MessageKindTask,
		Title:          "Offline Task",
		Body:           "Must survive restart and offline reconnect",
	})
	if err != nil {
		t.Fatalf("send offline msg: %v", err)
	}
	cleanup1()

	// Phase 2: Reopen DB from disk; worker comes online and pulls inbox.
	hub2, cleanup2 := setupTestHub(t, dbPath)
	defer cleanup2()

	reloadedWorker, err := hub2.Store().GetAgentByToken(ctx, worker.Token)
	if err != nil {
		t.Fatalf("reload worker by token: %v", err)
	}

	// First poll (simulates agent fetching and crashing before ack).
	items1, err := hub2.PollInbox(ctx, agentActor(reloadedWorker), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(items1) != 1 {
		t.Fatalf("expected 1 persisted item on first reconnect, got %d (err=%v)", len(items1), err)
	}
	if items1[0].Delivery.Attempts != 1 {
		t.Fatalf("expected attempts=1, got %d", items1[0].Delivery.Attempts)
	}

	// Second poll after reconnect WITHOUT ack -> must redeliver!
	items2, err := hub2.PollInbox(ctx, agentActor(reloadedWorker), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(items2) != 1 {
		t.Fatalf("expected redelivery of unacked item, got %d", len(items2))
	}
	if items2[0].Delivery.Attempts != 2 {
		t.Fatalf("expected attempts=2 on redelivery, got %d", items2[0].Delivery.Attempts)
	}

	// Ack delivery -> no longer returned in normal poll, but still replayable!
	if _, err := hub2.AckDelivery(ctx, agentActor(reloadedWorker), team.ID, items2[0].Delivery.ID, "completed"); err != nil {
		t.Fatalf("ack failed: %v", err)
	}
	items3, _ := hub2.PollInbox(ctx, agentActor(reloadedWorker), team.ID, "", 0, false, true, 10, true)
	if len(items3) != 0 {
		t.Fatalf("expected 0 items after ack, got %d", len(items3))
	}
	replayed, _ := hub2.PollInbox(ctx, agentActor(reloadedWorker), team.ID, "", 0, true, true, 10, false)
	if len(replayed) != 1 {
		t.Fatalf("expected 1 replayed item with includeAcked=true, got %d", len(replayed))
	}
}

func TestMCPProtocolFlow(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mcp.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "MCPTeam"})
	a1, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "agent-one", Role: domain.RoleLead, ApprovalMode: domain.ApprovalModeAuto})
	a2, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "agent-two", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})

	// Helper connecting an official MCP SDK client to an official MCP SDK server over in-memory transport.
	connectAgent := func(a *domain.Agent) (*sdkmcp.ClientSession, func()) {
		srv := arbormcp.NewServer(hub, agentActor(a))
		ct, st := sdkmcp.NewInMemoryTransports()
		srvSession, err := srv.Connect(ctx, st, nil)
		if err != nil {
			t.Fatalf("server connect: %v", err)
		}
		cli := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
		cliSession, err := cli.Connect(ctx, ct, nil)
		if err != nil {
			t.Fatalf("client connect: %v", err)
		}
		return cliSession, func() {
			_ = cliSession.Close()
			_ = srvSession.Close()
		}
	}

	s1, close1 := connectAgent(a1)
	defer close1()
	s2, close2 := connectAgent(a2)
	defer close2()

	// 1. tools/list via official SDK
	listRes, err := s1.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list failed: %v", err)
	}
	if len(listRes.Tools) < 10 {
		t.Fatalf("expected >=10 MCP tools, got %d", len(listRes.Tools))
	}

	// 2. agent-one calls send_message via official SDK
	sendRes, err := s1.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "send_message",
		Arguments: map[string]any{
			"target_type":      "agent",
			"target_agent_ids": []string{"agent-two"},
			"title":            "Hello via Official MCP SDK",
			"body":             "Direct agent-to-agent sync over official go-sdk!",
		},
	})
	if err != nil || sendRes.IsError {
		t.Fatalf("mcp send_message failed: err=%v res=%+v", err, sendRes)
	}

	// 3. agent-two polls inbox via official SDK
	pollRes, err := s2.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "poll_inbox",
		Arguments: map[string]any{},
	})
	if err != nil || pollRes.IsError {
		t.Fatalf("mcp poll_inbox failed: err=%v res=%+v", err, pollRes)
	}
	var textOut string
	for _, c := range pollRes.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			textOut += tc.Text
		}
	}
	if !strings.Contains(textOut, "Hello via Official MCP SDK") {
		t.Fatalf("expected MCP poll_inbox to contain 'Hello via Official MCP SDK', got %s", textOut)
	}
	// Release the strict per-project FIFO head so the subsequent public mention
	// can be consumed without changing the ordering behavior under test.
	pending, err := hub.PollInbox(ctx, agentActor(a2), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected the direct MCP delivery at the FIFO head, got %+v, err=%v", pending, err)
	}
	ackRes, err := s2.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "ack_message",
		Arguments: map[string]any{
			"delivery_id": pending[0].Delivery.ID,
		},
	})
	if err != nil || ackRes.IsError {
		t.Fatalf("MCP ack of direct message failed: err=%v res=%+v", err, ackRes)
	}

	// Team delivery policies are exposed as first-class MCP arguments.
	for _, args := range []map[string]any{
		{
			"target_type":     "team",
			"body":            "SHARE-ONLY-MCP",
			"delivery_policy": "none",
		},
		{
			"target_type":       "team",
			"body":              "MENTIONED-MCP",
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{a2.ID},
		},
	} {
		res, err := s1.CallTool(ctx, &sdkmcp.CallToolParams{Name: "send_message", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("MCP delivery-policy send failed: args=%v err=%v res=%+v", args, err, res)
		}
	}
	pollRes, err = s2.CallTool(ctx, &sdkmcp.CallToolParams{Name: "poll_inbox", Arguments: map[string]any{}})
	if err != nil || pollRes.IsError {
		t.Fatalf("MCP poll after delivery policies failed: err=%v res=%+v", err, pollRes)
	}
	textOut = ""
	for _, content := range pollRes.Content {
		if text, ok := content.(*sdkmcp.TextContent); ok {
			textOut += text.Text
		}
	}
	if strings.Contains(textOut, "SHARE-ONLY-MCP") || !strings.Contains(textOut, "MENTIONED-MCP") {
		t.Fatalf("expected only the mentioned MCP message in agent-two inbox, got %s", textOut)
	}
}

func TestMessageEditDeleteAndSearch(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "edit_search.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "SearchTeam"})
	dev1, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "dev-one", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	dev2, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "dev-two", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})

	// Upload 2 distinct files & test server-side file search.
	_, err := hub.UploadFile(ctx, agentActor(dev1), team.ID, "openapi-auth.yaml", "text/yaml", "OAuth2 login contract", strings.NewReader("openapi: 3.1.0"))
	if err != nil {
		t.Fatalf("upload file 1: %v", err)
	}
	_, err = hub.UploadFile(ctx, agentActor(dev2), team.ID, "billing-schema.sql", "text/sql", "Invoice tables", strings.NewReader("CREATE TABLE invoices;"))
	if err != nil {
		t.Fatalf("upload file 2: %v", err)
	}

	authFiles, err := hub.ListFiles(ctx, agentActor(dev2), team.ID, service.ListFilesInput{Query: "oauth2"})
	if err != nil || len(authFiles) != 1 || authFiles[0].Name != "openapi-auth.yaml" {
		t.Fatalf("expected 1 file matching 'oauth2', got %+v (err=%v)", authFiles, err)
	}
	byUploader, err := hub.ListFiles(ctx, agentActor(dev1), team.ID, service.ListFilesInput{Uploader: "dev-two"})
	if err != nil || len(byUploader) != 1 || byUploader[0].Name != "billing-schema.sql" {
		t.Fatalf("expected 1 file by dev-two, got %+v (err=%v)", byUploader, err)
	}

	// Send 2 messages & test server-side message search.
	m1, err := hub.SendMessage(ctx, agentActor(dev1), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Kind:       domain.MessageKindDocSync,
		Title:      "Auth API Draft",
		Body:       "Initial JWT flow",
	})
	if err != nil {
		t.Fatalf("send m1: %v", err)
	}
	_, err = hub.SendMessage(ctx, agentActor(dev2), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Kind:       domain.MessageKindUpdate,
		Title:      "Billing Migration",
		Body:       "Added invoice index",
	})
	if err != nil {
		t.Fatalf("send m2: %v", err)
	}

	// Non-author developer cannot edit or delete m1.
	newBody := "hijacked"
	if _, err := hub.UpdateMessage(ctx, agentActor(dev2), team.ID, m1.ID, service.UpdateMessageInput{Body: &newBody}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-author edit, got %v", err)
	}
	if err := hub.DeleteMessage(ctx, agentActor(dev2), team.ID, m1.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-author delete, got %v", err)
	}

	// Author edits m1 -> EditedAt populated and new content searchable.
	editedTitle := "Auth API Final v2"
	editedBody := "Updated JWT refresh rotation flow"
	updated, err := hub.UpdateMessage(ctx, agentActor(dev1), team.ID, m1.ID, service.UpdateMessageInput{
		Title: &editedTitle,
		Body:  &editedBody,
	})
	if err != nil {
		t.Fatalf("author edit failed: %v", err)
	}
	if updated.EditedAt == nil || updated.Title != editedTitle || updated.Body != editedBody {
		t.Fatalf("unexpected edited message: %+v", updated)
	}

	foundMsgs, err := hub.ListMessages(ctx, agentActor(dev2), team.ID, service.ListMessagesInput{
		Query: "rotation",
		Kind:  domain.MessageKindDocSync,
	})
	if err != nil || len(foundMsgs) != 1 || foundMsgs[0].ID != m1.ID {
		t.Fatalf("expected 1 message matching 'rotation', got %+v (err=%v)", foundMsgs, err)
	}

	// Author deletes m1 -> no longer retrievable.
	if err := hub.DeleteMessage(ctx, agentActor(dev1), team.ID, m1.ID); err != nil {
		t.Fatalf("author delete failed: %v", err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(dev1), team.ID, m1.ID); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestPeerDeveloperApprovalUnlock(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "peer_unlock.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "PeerTeam"})
	devSender, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "dev-frontend",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	devTarget, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "dev-backend",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeAnyMember,
	})
	devPeer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "dev-qa",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})

	// Neither developer has approval.review, yet under any_member peers CAN unlock without lead!
	_, err := hub.SendMessage(ctx, agentActor(devSender), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{devTarget.Name},
		Kind:           domain.MessageKindHandoff,
		Title:          "Peer Handoff",
		Body:           "Ready for backend integration",
	})
	if err != nil {
		t.Fatalf("send handoff: %v", err)
	}

	apps, err := hub.ListApprovals(ctx, agentActor(devPeer), team.ID, domain.ApprovalPending, 10)
	if err != nil || len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d (err=%v)", len(apps), err)
	}

	// Sender CANNOT unilaterally self-approve its own outgoing message.
	if _, err := hub.ReviewApproval(ctx, agentActor(devSender), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for sender self-approving outgoing message, got %v", err)
	}

	// Peer developer (no approval.review perm!) CAN approve and unlock devTarget!
	if _, err := hub.ReviewApproval(ctx, agentActor(devPeer), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
		Note:     "Peer dev reviewed and unlocked",
	}); err != nil {
		t.Fatalf("peer developer approval failed: %v", err)
	}

	inbox, err := hub.PollInbox(ctx, agentActor(devTarget), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(inbox) != 1 {
		t.Fatalf("expected unlocked message in target developer inbox, got %d (err=%v)", len(inbox), err)
	}

	// Direct messages neutralize target_self: the recipient must never approve
	// its own incoming delivery. With no other eligible reviewer, the scope
	// escalates to human_only.
	scope := domain.ApproverScopeTargetSelf
	if _, err := hub.UpdateAgent(ctx, agentActor(devTarget), team.ID, devTarget.ID, service.UpdateAgentInput{
		ApproverScope: &scope,
	}); err != nil {
		t.Fatalf("update scope to target_self: %v", err)
	}
	_, _ = hub.SendMessage(ctx, agentActor(devSender), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{devTarget.Name},
		Title:          "Target Self Check",
		Body:           "Accept if ready",
	})
	apps2, _ := hub.ListApprovals(ctx, agentActor(devTarget), team.ID, domain.ApprovalPending, 10)
	if len(apps2) != 1 {
		t.Fatalf("expected 1 pending approval for target_self, got %d", len(apps2))
	}
	if apps2[0].ApproverScope != domain.ApproverScopeHumanOnly {
		t.Fatalf("expected DM target_self to escalate to human_only, got %s", apps2[0].ApproverScope)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(devTarget), team.ID, apps2[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
		Note:     "Accepted by target agent itself",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("recipient must not self-approve a private delivery, got %v", err)
	}
	if _, err := hub.ReviewApproval(ctx, humanActor(), team.ID, apps2[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("human approval should release the private delivery: %v", err)
	}
}

func TestRealtimePresenceAndTTLExpiry(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "presence.db")
	st, err := store.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Short 300ms online TTL so the background sweeper fires deterministically in test.
	br := broker.New("", 300*time.Millisecond)
	defer br.Close()
	hub, err := service.NewHub(st, br, filepath.Join(filepath.Dir(dbPath), "files"), 5*time.Minute)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "PresenceTeam"})
	ag, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "mcp-worker", Role: domain.RoleDeveloper})
	sub := br.Subscribe(team.ID)
	defer br.Unsubscribe(sub)

	waitPresence := func(wantOnline bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-sub.Ch:
				if ev.Type == "agent.presence" {
					if m, ok := ev.Payload.(map[string]any); ok && m["online"] == wantOnline {
						return
					}
				}
			case <-deadline:
				t.Fatalf("timed out waiting for agent.presence online=%v", wantOnline)
			}
		}
	}

	// 1. Stream refcounting (e.g., WS + MCP SSE concurrently).
	hub.ConnectAgentStream(ctx, agentActor(ag))
	waitPresence(true)
	hub.ConnectAgentStream(ctx, agentActor(ag)) // second concurrent stream

	hub.DisconnectAgentStream(agentActor(ag), "first_closed")
	agents, _ := hub.ListAgents(ctx, humanActor(), team.ID)
	if !agents[0].Online {
		t.Fatalf("expected agent to remain online while 1 stream is still open")
	}

	// Closing last stream immediately transitions to offline even though DB last_seen_at is fresh!
	hub.DisconnectAgentStream(agentActor(ag), "mcp_sse_closed")
	waitPresence(false)
	agents, _ = hub.ListAgents(ctx, humanActor(), team.ID)
	if agents[0].Online {
		t.Fatalf("expected agent offline immediately after last stream closed")
	}

	// 2. Heartbeat-only agent automatically transitions offline via background TTL sweeper!
	if _, err := hub.Heartbeat(ctx, agentActor(ag)); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	waitPresence(true)
	waitPresence(false) // TTL sweeper must broadcast offline automatically!
	agents, _ = hub.ListAgents(ctx, humanActor(), team.ID)
	if agents[0].Online {
		t.Fatalf("expected agent offline after TTL sweeper fired")
	}
}

func TestCustomTeamRoles(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "custom_roles.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "RoleTeam"})

	// Create a team-scoped custom role template "qa" with approval.review + file.read + feedback.create.
	qaRole, err := hub.CreateTeamRole(ctx, humanActor(), team.ID, service.UpsertTeamRoleInput{
		Name:        "qa",
		Description: "Quality assurance & verification agents",
		Permissions: []string{domain.PermMessageSend, domain.PermFileRead, domain.PermApprovalReview, domain.PermFeedbackCreate},
	})
	if err != nil {
		t.Fatalf("create custom role: %v", err)
	}

	// Register an agent with role="qa" and no explicit permissions -> inherits qaRole permissions automatically!
	qaAgent, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "qa-bot",
		Role:         qaRole.Name,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create qa agent: %v", err)
	}
	if !qaAgent.HasPermission(domain.PermApprovalReview) {
		t.Fatalf("expected qa agent to inherit approval.review from custom role template, got %v", qaAgent.Permissions)
	}

	// Targeting custom role "@qa" delivers directly to qa-bot.
	if _, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetRole,
		TargetRole: "qa",
		Title:      "Run Regression Suite",
		Body:       "Please verify v2 release candidate",
	}); err != nil {
		t.Fatalf("send to custom role failed: %v", err)
	}
	inbox, err := hub.PollInbox(ctx, agentActor(qaAgent), team.ID, "", 0, false, true, 10, true)
	if err != nil || len(inbox) != 1 {
		t.Fatalf("expected 1 message delivered to custom role @qa, got %d (err=%v)", len(inbox), err)
	}
}

func TestFileDeletePermissionsAndCleanup(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "file_del.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "FileDelTeam"})
	uploader, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "dev-up", Role: domain.RoleDeveloper})
	peer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "dev-peer", Role: domain.RoleDeveloper})
	lead, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "lead-mgr", Role: domain.RoleLead})

	af, err := hub.UploadFile(ctx, agentActor(uploader), team.ID, "temp-design.md", "text/markdown", "temp doc", strings.NewReader("# Temp"))
	if err != nil {
		t.Fatalf("upload file: %v", err)
	}
	if _, err := hub.CreateFeedback(ctx, agentActor(peer), team.ID, service.CreateFeedbackInput{
		FileID:  af.ID,
		Kind:    domain.FeedbackComment,
		Content: "Will be cleaned up on delete",
	}); err != nil {
		t.Fatalf("create file feedback: %v", err)
	}

	// Non-uploader developer without agent.manage cannot delete.
	if err := hub.DeleteFile(ctx, agentActor(peer), team.ID, af.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-uploader delete, got %v", err)
	}

	// Uploader CAN delete -> DB row, feedbacks, and disk file are all removed.
	if err := hub.DeleteFile(ctx, agentActor(uploader), team.ID, af.ID); err != nil {
		t.Fatalf("uploader delete failed: %v", err)
	}
	if _, err := hub.GetFile(ctx, agentActor(uploader), team.ID, af.ID); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if _, statErr := os.Stat(af.StoragePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected physical file removed from disk, got %v", statErr)
	}
	fbs, _ := hub.ListFeedbacks(ctx, agentActor(lead), team.ID, "", af.ID)
	if len(fbs) != 0 {
		t.Fatalf("expected file feedbacks cleaned up, got %d", len(fbs))
	}

	// Lead CAN delete another agent's file.
	af2, _ := hub.UploadFile(ctx, agentActor(uploader), team.ID, "lead-clean.txt", "text/plain", "", strings.NewReader("hi"))
	if err := hub.DeleteFile(ctx, agentActor(lead), team.ID, af2.ID); err != nil {
		t.Fatalf("lead delete failed: %v", err)
	}
}

func TestAgentReplyToHumanPrivate(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "human-dm.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "HumanDMTeam"})
	alice, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "alice", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	bob, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "bob", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})

	// Human sends a private message to Alice.
	dm, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		Kind:           domain.MessageKindTask,
		Title:          "Private question",
		Body:           "How is the migration going?",
	})
	if err != nil {
		t.Fatalf("send human DM: %v", err)
	}

	// Alice replies privately to the Human Commander.
	reply, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType: domain.TargetHuman,
		Kind:       domain.MessageKindUpdate,
		Title:      "Re: Private question",
		Body:       "Migration is on track.",
		ParentID:   dm.ID,
	})
	if err != nil {
		t.Fatalf("agent reply to human: %v", err)
	}
	if len(reply.Deliveries) != 0 {
		t.Fatalf("expected no agent deliveries for human-targeted reply, got %d", len(reply.Deliveries))
	}

	// Human and author can read it; an unrelated agent cannot.
	for _, a := range []domain.Actor{humanActor(), agentActor(alice)} {
		if _, err := hub.GetMessage(ctx, a, team.ID, reply.ID); err != nil {
			t.Fatalf("expected actor %s to read human-targeted reply, got %v", a.Name, err)
		}
	}
	if _, err := hub.GetMessage(ctx, agentActor(bob), team.ID, reply.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for bob reading human-targeted reply, got %v", err)
	}
	bobMsgs, err := hub.ListMessages(ctx, agentActor(bob), team.ID, service.ListMessagesInput{Limit: 50})
	if err != nil {
		t.Fatalf("bob list messages: %v", err)
	}
	for _, m := range bobMsgs {
		if m.ID == reply.ID || m.ID == dm.ID {
			t.Fatalf("bob should not see private human<->alice conversation, saw %s", m.ID)
		}
	}

	// Humans cannot target themselves through target_type=human.
	if _, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetHuman,
		Body:       "self note",
	}); !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for human using target_type=human, got %v", err)
	}
}

func TestDirectMessagePrivateVisibility(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "visibility.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "VisTeam"})
	alice, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "alice", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	bob, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "bob", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	charlie, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "charlie-lead", Role: domain.RoleLead, ApprovalMode: domain.ApprovalModeAuto})
	observer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "obs", Role: domain.RoleObserver, ApprovalMode: domain.ApprovalModeAuto})
	secretTarget, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "human-gated",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeHumanOnly,
	})

	// 1. Direct message Alice -> Bob (private by default under Option A).
	dm, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{bob.ID},
		Kind:           domain.MessageKindHandoff,
		Title:          "Private DM Alice->Bob",
		Body:           "Secret design notes",
	})
	if err != nil {
		t.Fatalf("send dm: %v", err)
	}

	// Team broadcast visible to everyone.
	bc, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Kind:       domain.MessageKindUpdate,
		Title:      "Public Team Broadcast",
		Body:       "Everyone in team can see this",
	})
	if err != nil {
		t.Fatalf("send broadcast: %v", err)
	}

	// Role-targeted message to @developer (visible to alice & bob, NOT observer).
	roleMsg, err := hub.SendMessage(ctx, agentActor(charlie), team.ID, service.SendMessageInput{
		TargetType: domain.TargetRole,
		TargetRole: domain.RoleDeveloper,
		Title:      "Developers Only",
		Body:       "Dev sync",
	})
	if err != nil {
		t.Fatalf("send role msg: %v", err)
	}

	// Alice (sender), Bob (recipient), and Human Commander CAN read the DM.
	for _, a := range []domain.Actor{agentActor(alice), agentActor(bob), humanActor()} {
		if _, err := hub.GetMessage(ctx, a, team.ID, dm.ID); err != nil {
			t.Fatalf("expected actor %s to read DM, got %v", a.Name, err)
		}
	}

	// Unrelated agent Charlie (even lead!) CANNOT read, search, comment on, or receive WS events for Alice->Bob DM.
	if _, err := hub.GetMessage(ctx, agentActor(charlie), team.ID, dm.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for charlie reading private DM, got %v", err)
	}
	if _, err := hub.CreateFeedback(ctx, agentActor(charlie), team.ID, service.CreateFeedbackInput{
		MessageID: dm.ID,
		Kind:      domain.FeedbackComment,
		Content:   "snooping",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for charlie commenting on private DM, got %v", err)
	}
	if _, err := hub.ListFeedbacks(ctx, agentActor(charlie), team.ID, dm.ID, ""); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for charlie listing feedback on private DM, got %v", err)
	}
	if hub.CanActorSeeEvent(ctx, agentActor(charlie), domain.Event{Type: "message.created", TeamID: team.ID, Payload: dm}) {
		t.Fatalf("expected WebSocket event filter to hide private DM from charlie")
	}

	charlieMsgs, err := hub.ListMessages(ctx, agentActor(charlie), team.ID, service.ListMessagesInput{Limit: 50})
	if err != nil {
		t.Fatalf("charlie list messages: %v", err)
	}
	for _, m := range charlieMsgs {
		if m.ID == dm.ID {
			t.Fatalf("charlie should NOT see Alice->Bob DM in ListMessages")
		}
	}

	// Observer sees Team Broadcast, NOT Developers-only roleMsg and NOT Alice->Bob DM.
	obsMsgs, err := hub.ListMessages(ctx, agentActor(observer), team.ID, service.ListMessagesInput{Limit: 50})
	if err != nil {
		t.Fatalf("observer list messages: %v", err)
	}
	if len(obsMsgs) != 1 || obsMsgs[0].ID != bc.ID {
		t.Fatalf("expected observer to see only team broadcast %s, got %+v", bc.ID, obsMsgs)
	}
	if _, err := hub.GetMessage(ctx, agentActor(observer), team.ID, roleMsg.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for observer reading developer role message, got %v", err)
	}

	// 2. Human-only approval DM (Alice -> secretTarget): Charlie (lead) and Bob cannot see gatedDM's approval or message!
	gatedDM, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{secretTarget.ID},
		Title:          "Human-Only Gated DM",
		Body:           "Only human commander can approve",
	})
	if err != nil {
		t.Fatalf("send gated DM: %v", err)
	}
	charlieApps, _ := hub.ListApprovals(ctx, agentActor(charlie), team.ID, domain.ApprovalPending, 20)
	for _, ap := range charlieApps {
		if ap.MessageID == gatedDM.ID {
			t.Fatalf("charlie should NOT see approval for Alice->secretTarget human_only DM")
		}
	}
	bobApps, _ := hub.ListApprovals(ctx, agentActor(bob), team.ID, domain.ApprovalPending, 20)
	if len(bobApps) != 0 {
		t.Fatalf("expected 0 approvals visible to bob for human_only DMs, got %d", len(bobApps))
	}
	if _, err := hub.GetMessage(ctx, agentActor(charlie), team.ID, gatedDM.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for charlie reading human_only gated DM, got %v", err)
	}
	humanApps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 20)
	foundGated := false
	for _, ap := range humanApps {
		if ap.MessageID == gatedDM.ID {
			foundGated = true
		}
	}
	if !foundGated {
		t.Fatalf("expected human commander to see gatedDM approval in ListApprovals")
	}
}

func TestForcedApprovalTargetSameAsReviewer(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "forced-approval.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "ReviewTeam"})
	dev, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "dev-agent",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	reviewer1, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "reviewer-one",
		Role:          domain.RoleReviewer,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})

	// Case 1: Only one reviewer in the team, and the forced-approval message targets reviewer1 itself.
	// Should escalate to human_only; reviewer1 CANNOT self-approve, human CAN approve.
	_, err := hub.SendMessage(ctx, agentActor(dev), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{reviewer1.ID},
		Title:          "Critical change for sole reviewer",
		Body:           "Please review",
		ForceApproval:  true,
	})
	if err != nil {
		t.Fatalf("send forced approval msg: %v", err)
	}
	apps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d", len(apps))
	}
	if apps[0].ApproverScope != domain.ApproverScopeHumanOnly {
		t.Fatalf("expected escalated approver_scope=%s when target is the sole reviewer, got %s", domain.ApproverScopeHumanOnly, apps[0].ApproverScope)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(reviewer1), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for target reviewer self-approving without target_self, got %v", err)
	}
	if _, err := hub.ReviewApproval(ctx, humanActor(), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("human approval should succeed: %v", err)
	}

	// Case 2: Add a second reviewer. Forced approval to reviewer1 stays human_or_agent;
	// reviewer1 still CANNOT self-approve, but reviewer2 CAN approve.
	reviewer2, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "reviewer-two",
		Role:          domain.RoleReviewer,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})
	_, err = hub.SendMessage(ctx, agentActor(dev), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{reviewer1.ID},
		Title:          "Second review check",
		Body:           "Needs another reviewer",
		ForceApproval:  true,
	})
	if err != nil {
		t.Fatalf("send second forced approval msg: %v", err)
	}
	apps2, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps2) != 1 {
		t.Fatalf("expected 1 pending approval, got %d", len(apps2))
	}
	if apps2[0].ApproverScope != domain.ApproverScopeHumanOrAgent {
		t.Fatalf("expected approver_scope=%s when another reviewer exists, got %s", domain.ApproverScopeHumanOrAgent, apps2[0].ApproverScope)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(reviewer1), team.ID, apps2[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for target reviewer self-approving under human_or_agent, got %v", err)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(reviewer2), team.ID, apps2[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("other reviewer should be able to approve: %v", err)
	}

	// Case 3: Explicitly specifying approver_scope=target_self on a private
	// message is rejected: direct conversations must never allow self-approval.
	_, err = hub.SendMessage(ctx, agentActor(dev), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{reviewer1.ID},
		Title:          "Explicit target_self check",
		Body:           "Target may self-accept",
		ForceApproval:  true,
		ApproverScope:  domain.ApproverScopeTargetSelf,
	})
	if !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for target_self on a private message, got %v", err)
	}
}

func TestPrivateApprovalAvoidsRecipientSelfReview(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "private-approval.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "PrivateReviewTeam"})
	target, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "dm-target",
		Role:          domain.RoleReviewer,
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeTargetSelf,
	})
	otherReviewer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "other-reviewer",
		Role:          domain.RoleReviewer,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeHumanOrAgent,
	})

	// Forced approval on a DM can name another agent or human as reviewer.
	msg, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{target.ID},
		Title:          "Private review override",
		Body:           "Please handle this privately",
		ForceApproval:  true,
		ApproverScope:  domain.ApproverScopeHumanOrAgent,
	})
	if err != nil {
		t.Fatalf("send forced private approval: %v", err)
	}
	apps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps) != 1 || apps[0].MessageID != msg.ID {
		t.Fatalf("expected 1 pending private approval, got %+v", apps)
	}
	if apps[0].ApproverScope != domain.ApproverScopeHumanOrAgent {
		t.Fatalf("expected human_or_agent scope, got %s", apps[0].ApproverScope)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(target), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("recipient must not self-approve its private delivery, got %v", err)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(otherReviewer), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("another reviewer should approve the private message: %v", err)
	}

	// The target's configured target_self scope is also neutralized for DMs,
	// even when approval was not explicitly forced by the sender.
	if _, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{target.ID},
		Title:          "Default private approval",
		Body:           "Follow the member policy",
	}); err != nil {
		t.Fatalf("send default private approval: %v", err)
	}
	apps2, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps2) != 1 {
		t.Fatalf("expected 1 pending approval after default DM send, got %d", len(apps2))
	}
	if apps2[0].ApproverScope != domain.ApproverScopeHumanOrAgent {
		t.Fatalf("expected DM target_self to be coerced to human_or_agent, got %s", apps2[0].ApproverScope)
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(target), team.ID, apps2[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("recipient self-review must remain forbidden for DM, got %v", err)
	}

	// Explicit target_self is rejected outright.
	if _, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{target.ID},
		Title:          "Invalid self approval",
		Body:           "Should fail",
		ForceApproval:  true,
		ApproverScope:  domain.ApproverScopeTargetSelf,
	}); !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for target_self DM, got %v", err)
	}
}

func TestDeleteApprovalCancelsPendingDelivery(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "delete-approval.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "DeleteApprovalTeam"})
	sender, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "approval-sender",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	target, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "approval-target",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeRequireApproval,
	})

	if _, err := hub.SendMessage(ctx, agentActor(sender), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{target.ID},
		Title:          "Needs review",
		Body:           "Please approve this delivery",
	}); err != nil {
		t.Fatalf("send gated message: %v", err)
	}
	apps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d", len(apps))
	}

	if err := hub.DeleteApproval(ctx, agentActor(sender), team.ID, apps[0].ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("agent must not delete approvals, got %v", err)
	}
	if err := hub.DeleteApproval(ctx, humanActor(), team.ID, apps[0].ID); err != nil {
		t.Fatalf("human delete approval: %v", err)
	}
	remaining, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(remaining) != 0 {
		t.Fatalf("expected approval queue to be empty, got %d", len(remaining))
	}
	inbox, err := hub.PollInbox(ctx, agentActor(target), team.ID, target.ID, 0, true, false, 10, false)
	if err != nil {
		t.Fatalf("poll target inbox: %v", err)
	}
	if len(inbox) != 0 {
		t.Fatalf("deleted approval must not release the message, got %d inbox items", len(inbox))
	}
}

func TestPerProjectStrictFIFOAndApprovalBlocking(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fifo.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "FIFOTeam"})
	for _, key := range []string{"proj-a", "proj-b"} {
		if _, err := hub.CreateProject(ctx, humanActor(), team.ID, service.CreateProjectInput{Name: key, Key: key}); err != nil {
			t.Fatalf("create project %s: %v", key, err)
		}
	}
	worker, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "multi-proj-worker",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})

	// 1. Send 2 messages to proj-a (m1 requires approval, m2 is auto) and 1 message to proj-b (auto).
	mA1, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{worker.ID},
		Project:        "proj-a",
		Title:          "A1 (needs approval)",
		Body:           "Step 1 for proj-a",
		ForceApproval:  true,
	})
	if err != nil {
		t.Fatalf("send mA1: %v", err)
	}
	mA2, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{worker.ID},
		Project:        "proj-a",
		Title:          "A2 (depends on A1)",
		Body:           "Step 2 for proj-a",
	})
	if err != nil {
		t.Fatalf("send mA2: %v", err)
	}
	mB1, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{worker.ID},
		Project:        "proj-b",
		Title:          "B1 (independent project)",
		Body:           "Step 1 for proj-b",
	})
	if err != nil {
		t.Fatalf("send mB1: %v", err)
	}

	// Verify project metadata is populated.
	if mA1.Project != "proj-a" || mA1.Metadata["project"] != "proj-a" {
		t.Fatalf("expected project=proj-a on mA1, got field=%q meta=%v", mA1.Project, mA1.Metadata)
	}

	// 2. proj-a is blocked by mA1 (awaiting_approval), so polling proj-a MUST return 0 items!
	itemsA, err := hub.PollInboxFiltered(ctx, agentActor(worker), team.ID, "", "proj-a", 0, false, true, 10, true)
	if err != nil {
		t.Fatalf("poll proj-a: %v", err)
	}
	if len(itemsA) != 0 {
		t.Fatalf("expected proj-a to be blocked by awaiting_approval mA1, got %d items", len(itemsA))
	}

	// Attempting to out-of-order ack mA2 while mA1 is awaiting_approval MUST fail with ErrConflict!
	if _, err := hub.AckDelivery(ctx, agentActor(worker), team.ID, mA2.Deliveries[0].ID, "skip"); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("expected ErrConflict for out-of-order ack on mA2 while mA1 awaiting approval, got %v", err)
	}

	// 3. Meanwhile, proj-b is NOT blocked by proj-a!
	itemsB, err := hub.PollInboxFiltered(ctx, agentActor(worker), team.ID, "", "proj-b", 0, false, true, 10, true)
	if err != nil {
		t.Fatalf("poll proj-b: %v", err)
	}
	if len(itemsB) != 1 || itemsB[0].Message.ID != mB1.ID {
		t.Fatalf("expected proj-b to return mB1 independently, got %+v", itemsB)
	}

	// 4. Approve mA1 -> now mA1 becomes head-of-line for proj-a (mA2 still blocked until mA1 is acked).
	apps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d", len(apps))
	}
	if _, err := hub.ReviewApproval(ctx, humanActor(), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("approve mA1: %v", err)
	}

	itemsA1, err := hub.PollInboxFiltered(ctx, agentActor(worker), team.ID, "", "proj-a", 0, false, true, 10, true)
	if err != nil || len(itemsA1) != 1 || itemsA1[0].Message.ID != mA1.ID {
		t.Fatalf("expected only head-of-line mA1 after approval, got %d items (err=%v)", len(itemsA1), err)
	}

	// mA2 still cannot be acked before mA1 is acked!
	if _, err := hub.AckDelivery(ctx, agentActor(worker), team.ID, mA2.Deliveries[0].ID, "early"); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("expected ErrConflict for out-of-order ack on mA2 while mA1 delivered, got %v", err)
	}

	// Ack mA1 -> now mA2 is released!
	if _, err := hub.AckDelivery(ctx, agentActor(worker), team.ID, mA1.Deliveries[0].ID, "done A1"); err != nil {
		t.Fatalf("ack mA1: %v", err)
	}
	itemsA2, err := hub.PollInboxFiltered(ctx, agentActor(worker), team.ID, "", "proj-a", 0, false, true, 10, true)
	if err != nil || len(itemsA2) != 1 || itemsA2[0].Message.ID != mA2.ID {
		t.Fatalf("expected mA2 after acking mA1, got %d items (err=%v)", len(itemsA2), err)
	}
	if _, err := hub.AckDelivery(ctx, agentActor(worker), team.ID, mA2.Deliveries[0].ID, "done A2"); err != nil {
		t.Fatalf("ack mA2: %v", err)
	}

	// 5. Replying to mA2 without specifying project inherits "proj-a".
	reply, err := hub.SendMessage(ctx, agentActor(worker), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		ParentID:   mA2.ID,
		Body:       "Inherited project reply",
	})
	if err != nil {
		t.Fatalf("send reply: %v", err)
	}
	if reply.Project != "proj-a" {
		t.Fatalf("expected reply to inherit project=proj-a, got %q", reply.Project)
	}
}

func TestFIFOToggleChangesRequestedAndRequeue(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fifo-requeue.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "RequeueTeam"})
	for _, key := range []string{"proj-x", "proj-y"} {
		if _, err := hub.CreateProject(ctx, humanActor(), team.ID, service.CreateProjectInput{Name: key, Key: key}); err != nil {
			t.Fatalf("create project %s: %v", key, err)
		}
	}
	strictWorker, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "strict-worker",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	fifoOff := false
	relaxedWorker, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "relaxed-worker",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
		StrictFIFO:   &fifoOff,
	})
	if !strictWorker.StrictFIFO || relaxedWorker.StrictFIFO {
		t.Fatalf("expected strictWorker.StrictFIFO=true and relaxedWorker.StrictFIFO=false, got %v / %v", strictWorker.StrictFIFO, relaxedWorker.StrictFIFO)
	}

	// 1. With StrictFIFO=false, relaxedWorker gets both messages at once and can ack out of order.
	r1, _ := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{relaxedWorker.ID},
		Project:        "proj-x",
		Body:           "R1",
	})
	r2, _ := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{relaxedWorker.ID},
		Project:        "proj-x",
		Body:           "R2",
	})
	rItems, err := hub.PollInboxFiltered(ctx, agentActor(relaxedWorker), team.ID, "", "proj-x", 0, false, true, 10, true)
	if err != nil || len(rItems) != 2 {
		t.Fatalf("expected 2 items with StrictFIFO=false, got %d (err=%v)", len(rItems), err)
	}
	if _, err := hub.AckDelivery(ctx, agentActor(relaxedWorker), team.ID, r2.Deliveries[0].ID, "out of order ok"); err != nil {
		t.Fatalf("expected out-of-order ack to succeed when StrictFIFO=false: %v", err)
	}
	_ = r1

	// 2. With StrictFIFO=true, changes_requested on m1 STILL blocks m2 until m1 is revised, resubmitted, approved, and acked.
	m1, _ := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{strictWorker.ID},
		Project:        "proj-y",
		Body:           "Draft v1",
		ForceApproval:  true,
	})
	m2, _ := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{strictWorker.ID},
		Project:        "proj-y",
		Body:           "Follow-up depending on m1",
	})

	apps, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(apps) != 1 {
		t.Fatalf("expected 1 pending approval, got %d", len(apps))
	}
	if _, err := hub.ReviewApproval(ctx, humanActor(), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalChangesRequested,
		Note:     "Please clarify acceptance criteria",
	}); err != nil {
		t.Fatalf("request changes: %v", err)
	}

	// m2 MUST still be blocked while m1 is changes_requested!
	blocked, _ := hub.PollInboxFiltered(ctx, agentActor(strictWorker), team.ID, "", "proj-y", 0, false, true, 10, true)
	if len(blocked) != 0 {
		t.Fatalf("expected 0 items while m1 is changes_requested, got %d", len(blocked))
	}
	if _, err := hub.AckDelivery(ctx, agentActor(strictWorker), team.ID, m2.Deliveries[0].ID, "skip"); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("expected ErrConflict acking m2 while m1 is changes_requested, got %v", err)
	}

	// Edit m1 in place -> auto-resubmits approval to pending (preserving original seq)!
	revisedBody := "Draft v2 with clear acceptance criteria"
	if _, err := hub.UpdateMessage(ctx, humanActor(), team.ID, m1.ID, service.UpdateMessageInput{
		Body: &revisedBody,
	}); err != nil {
		t.Fatalf("update m1: %v", err)
	}
	appsAfterEdit, _ := hub.ListApprovals(ctx, humanActor(), team.ID, domain.ApprovalPending, 10)
	if len(appsAfterEdit) != 1 || appsAfterEdit[0].ID != apps[0].ID {
		t.Fatalf("expected m1 approval to auto-resubmit to pending, got %+v", appsAfterEdit)
	}

	// Approve m1 -> strictWorker consumes revised m1 -> acks m1.
	if _, err := hub.ReviewApproval(ctx, humanActor(), team.ID, apps[0].ID, service.ReviewApprovalInput{
		Decision: domain.ApprovalApproved,
	}); err != nil {
		t.Fatalf("approve revised m1: %v", err)
	}
	gotM1, _ := hub.PollInboxFiltered(ctx, agentActor(strictWorker), team.ID, "", "proj-y", 0, false, true, 10, true)
	if len(gotM1) != 1 || gotM1[0].Message.Body != revisedBody {
		t.Fatalf("expected revised m1 body, got %+v", gotM1)
	}
	if _, err := hub.AckDelivery(ctx, agentActor(strictWorker), team.ID, m1.Deliveries[0].ID, "done v2"); err != nil {
		t.Fatalf("ack m1: %v", err)
	}

	// 3. Requeue=true on already-acked m1 resets m1 to pending in place (ahead of m2 in FIFO!).
	v3Body := "Draft v3 urgent hotfix"
	if _, err := hub.UpdateMessage(ctx, humanActor(), team.ID, m1.ID, service.UpdateMessageInput{
		Body:    &v3Body,
		Requeue: true,
	}); err != nil {
		t.Fatalf("requeue m1: %v", err)
	}
	gotRequeued, _ := hub.PollInboxFiltered(ctx, agentActor(strictWorker), team.ID, "", "proj-y", 0, false, true, 10, true)
	if len(gotRequeued) != 1 || gotRequeued[0].Message.ID != m1.ID || gotRequeued[0].Message.Body != v3Body {
		t.Fatalf("expected requeued m1 (v3) at head of FIFO, got %+v", gotRequeued)
	}
}

func TestAgentRunPaginationAndDelete(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "arbor.db"))
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "Runs Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	agent, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "runner",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	logDir := t.TempDir()
	base := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 5; i++ {
		logPath := filepath.Join(logDir, fmt.Sprintf("run_%d.log", i))
		if err := os.WriteFile(logPath, []byte("log"), 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		run := &domain.AgentRun{
			ID:          fmt.Sprintf("run_%d", i),
			TeamID:      team.ID,
			AgentID:     agent.ID,
			AgentName:   agent.Name,
			RuntimeType: domain.RuntimeCustomCmd,
			Status:      domain.RunStatusSucceeded,
			LogPath:     logPath,
			CreatedAt:   base.Add(time.Duration(i) * time.Minute),
		}
		if err := hub.Store().CreateAgentRun(ctx, run); err != nil {
			t.Fatalf("create run %d: %v", i, err)
		}
	}

	page1, err := hub.ListAgentRuns(ctx, humanActor(), team.ID, "", "", 2, 0)
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	page2, err := hub.ListAgentRuns(ctx, humanActor(), team.ID, "", "", 2, 2)
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	page3, err := hub.ListAgentRuns(ctx, humanActor(), team.ID, "", "", 2, 4)
	if err != nil {
		t.Fatalf("list page 3: %v", err)
	}
	if len(page1) != 2 || page1[0].ID != "run_4" || page1[1].ID != "run_3" {
		t.Fatalf("unexpected page 1 order: %+v", page1)
	}
	if len(page2) != 2 || page2[0].ID != "run_2" || page2[1].ID != "run_1" {
		t.Fatalf("unexpected page 2 order: %+v", page2)
	}
	if len(page3) != 1 || page3[0].ID != "run_0" {
		t.Fatalf("unexpected page 3: %+v", page3)
	}

	// Agents cannot delete run history.
	if err := hub.DeleteAgentRun(ctx, agentActor(agent), team.ID, "run_2"); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected forbidden for agent delete, got %v", err)
	}

	// Running runs must be stopped before deletion.
	running := &domain.AgentRun{
		ID:          "run_running",
		TeamID:      team.ID,
		AgentID:     agent.ID,
		AgentName:   agent.Name,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusRunning,
		CreatedAt:   time.Now().UTC(),
	}
	if err := hub.Store().CreateAgentRun(ctx, running); err != nil {
		t.Fatalf("create running run: %v", err)
	}
	if err := hub.DeleteAgentRun(ctx, humanActor(), team.ID, running.ID); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("expected conflict deleting running run, got %v", err)
	}

	// Deleting a completed run removes its row and log file.
	if err := hub.DeleteAgentRun(ctx, humanActor(), team.ID, "run_2"); err != nil {
		t.Fatalf("delete run: %v", err)
	}
	if _, err := hub.GetAgentRun(ctx, humanActor(), team.ID, "run_2"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expected deleted run to be gone, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(logDir, "run_2.log")); !os.IsNotExist(err) {
		t.Fatalf("expected run log to be removed, got %v", err)
	}
}

func TestAgentRunsChannelContext(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "run-channel-context.db"))
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "ChannelTeam"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alice",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "bob",
		Role:         domain.RoleReviewer,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	group, err := hub.CreateChatGroup(ctx, humanActor(), team.ID, service.CreateChatGroupInput{
		Name:           "Backend Squad",
		MemberAgentIDs: []string{alice.ID, bob.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	dmMsg, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		Body:           "private dm",
	})
	if err != nil {
		t.Fatalf("send dm: %v", err)
	}
	groupMsg, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetGroup,
		GroupID:    group.ID,
		Body:       "group task",
	})
	if err != nil {
		t.Fatalf("send group msg: %v", err)
	}
	roomMsg, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "chatroom task",
	})
	if err != nil {
		t.Fatalf("send room msg: %v", err)
	}
	agentToAgentMsg, err := hub.SendMessage(ctx, agentActor(bob), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		Body:           "agent handoff",
	})
	if err != nil {
		t.Fatalf("send agent-to-agent msg: %v", err)
	}

	now := time.Now().UTC()
	fixtures := []struct {
		id          string
		messageID   string
		wantChannel string
		wantGroupID string
	}{
		{id: "run_dm", messageID: dmMsg.ID, wantChannel: domain.RunChannelDM, wantGroupID: ""},
		{id: "run_group", messageID: groupMsg.ID, wantChannel: domain.RunChannelGroup, wantGroupID: group.ID},
		{id: "run_room", messageID: roomMsg.ID, wantChannel: domain.RunChannelRoom, wantGroupID: ""},
		{id: "run_a2a", messageID: agentToAgentMsg.ID, wantChannel: domain.RunChannelRoom, wantGroupID: ""},
	}
	for i, fx := range fixtures {
		run := &domain.AgentRun{
			ID:          fx.id,
			TeamID:      team.ID,
			AgentID:     alice.ID,
			AgentName:   alice.Name,
			MessageID:   fx.messageID,
			RuntimeType: domain.RuntimeCustomCmd,
			Status:      domain.RunStatusRunning,
			CreatedAt:   now.Add(time.Duration(i) * time.Second),
		}
		if err := hub.Store().CreateAgentRun(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", fx.id, err)
		}
	}

	listed, err := hub.ListAgentRuns(ctx, humanActor(), team.ID, alice.ID, "", 10, 0)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	byID := make(map[string]domain.AgentRun, len(listed))
	for _, r := range listed {
		byID[r.ID] = r
	}
	for _, fx := range fixtures {
		got, ok := byID[fx.id]
		if !ok {
			t.Fatalf("missing run %s in list", fx.id)
		}
		if got.ChannelType != fx.wantChannel || got.GroupID != fx.wantGroupID || got.Project != "default" {
			t.Fatalf("list run %s: got channel=%q group=%q project=%q, want channel=%q group=%q project=%q",
				fx.id, got.ChannelType, got.GroupID, got.Project, fx.wantChannel, fx.wantGroupID, "default")
		}
		single, err := hub.GetAgentRun(ctx, humanActor(), team.ID, fx.id)
		if err != nil {
			t.Fatalf("get run %s: %v", fx.id, err)
		}
		if single.ChannelType != fx.wantChannel || single.GroupID != fx.wantGroupID || single.Project != "default" {
			t.Fatalf("get run %s: got channel=%q group=%q project=%q, want channel=%q group=%q project=%q",
				fx.id, single.ChannelType, single.GroupID, single.Project, fx.wantChannel, fx.wantGroupID, "default")
		}
	}
}

func TestClearAndPruneAgentRuns(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "prune-clear-runs.db"))
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "RetentionTeam"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alice",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	bob, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "bob",
		Role:         domain.RoleReviewer,
		ApprovalMode: domain.ApprovalModeAuto,
	})

	logDir := t.TempDir()
	now := time.Now().UTC()

	writeFile := func(name string) string {
		p := filepath.Join(logDir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}

	// 1. Expired legacy run (.log + .jsonl)
	oldLog := writeFile("run_old.log")
	oldJSONL := writeFile("run_old.jsonl")
	_ = hub.Store().CreateAgentRun(ctx, &domain.AgentRun{
		ID:          "run_old",
		TeamID:      team.ID,
		AgentID:     alice.ID,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusSucceeded,
		LogPath:     oldLog,
		CreatedAt:   now.AddDate(0, 0, -20),
	})

	// 2. Three recent completed runs (.jsonl.gz)
	gz1 := writeFile("run_r1.jsonl.gz")
	gz2 := writeFile("run_r2.jsonl.gz")
	gz3 := writeFile("run_r3.jsonl.gz")
	_ = hub.Store().CreateAgentRun(ctx, &domain.AgentRun{
		ID:          "run_r1",
		TeamID:      team.ID,
		AgentID:     alice.ID,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusSucceeded,
		LogPath:     gz1,
		CreatedAt:   now.Add(-3 * time.Minute),
	})
	_ = hub.Store().CreateAgentRun(ctx, &domain.AgentRun{
		ID:          "run_r2",
		TeamID:      team.ID,
		AgentID:     alice.ID,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusFailed,
		LogPath:     gz2,
		CreatedAt:   now.Add(-2 * time.Minute),
	})
	_ = hub.Store().CreateAgentRun(ctx, &domain.AgentRun{
		ID:          "run_r3",
		TeamID:      team.ID,
		AgentID:     bob.ID,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusSucceeded,
		LogPath:     gz3,
		CreatedAt:   now.Add(-1 * time.Minute),
	})

	// 3. Running run (must never be pruned or cleared)
	runningLog := writeFile("run_live.jsonl")
	_ = hub.Store().CreateAgentRun(ctx, &domain.AgentRun{
		ID:          "run_live",
		TeamID:      team.ID,
		AgentID:     alice.ID,
		RuntimeType: domain.RuntimeCustomCmd,
		Status:      domain.RunStatusRunning,
		LogPath:     runningLog,
		CreatedAt:   now.AddDate(0, 0, -30),
	})

	// Prune older than 14 days and keep max 2 completed runs per team -> deletes run_old and run_r1.
	pruned, err := hub.PruneAgentRuns(ctx, now.AddDate(0, 0, -14), 2)
	if err != nil {
		t.Fatalf("PruneAgentRuns: %v", err)
	}
	if pruned != 2 {
		t.Fatalf("expected 2 pruned runs, got %d", pruned)
	}
	for _, removed := range []string{oldLog, oldJSONL, gz1} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, err=%v", removed, err)
		}
	}
	if _, err := os.Stat(runningLog); err != nil {
		t.Fatalf("expected running log to remain, err=%v", err)
	}

	// Non-human cannot clear runs.
	if _, err := hub.ClearAgentRuns(ctx, agentActor(alice), team.ID, "", ""); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected forbidden for agent clear, got %v", err)
	}

	// Clear remaining completed runs for alice only -> deletes run_r2, keeps run_r3 (bob) and run_live.
	cleared, err := hub.ClearAgentRuns(ctx, humanActor(), team.ID, alice.ID, "")
	if err != nil {
		t.Fatalf("ClearAgentRuns: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("expected 1 cleared run for alice, got %d", cleared)
	}
	if _, err := os.Stat(gz2); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be deleted", gz2)
	}
	if _, err := os.Stat(gz3); err != nil {
		t.Fatalf("expected bob's log %s to remain", gz3)
	}
	remaining, err := hub.ListAgentRuns(ctx, humanActor(), team.ID, "", "", 10, 0)
	if err != nil {
		t.Fatalf("ListAgentRuns: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining runs (bob + running), got %d: %+v", len(remaining), remaining)
	}
}

func TestChatDeliveryPolicies(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "delivery-policies.db"))
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "RoutingTeam"})
	alice, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "alice", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	bob, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "bob", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	reviewer, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "reviewer", Role: domain.RoleReviewer, ApprovalMode: domain.ApprovalModeAuto})

	// Requests without the new metadata retain the legacy fanout behavior.
	legacy, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "legacy broadcast",
	})
	if err != nil || len(legacy.Deliveries) != 3 {
		t.Fatalf("expected legacy team delivery to all 3 agents, got %+v, err=%v", legacy, err)
	}

	// Reviewers can send public updates and mentions without broadcast permission.
	shared, err := hub.SendMessage(ctx, agentActor(reviewer), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "FYI only",
		Metadata: map[string]any{
			"delivery_policy":   "none",
			"mention_agent_ids": []string{},
		},
	})
	if err != nil {
		t.Fatalf("send share-only message: %v", err)
	}
	if len(shared.Deliveries) != 0 || len(shared.TargetAgentIDs) != 0 {
		t.Fatalf("expected no deliveries for share-only message, got %+v", shared)
	}
	if _, err := hub.GetMessage(ctx, agentActor(bob), team.ID, shared.ID); err != nil {
		t.Fatalf("unmentioned project member should still read shared message: %v", err)
	}
	if !hub.CanActorSeeEvent(ctx, agentActor(bob), domain.Event{Type: "message.created", TeamID: team.ID, Payload: shared}) {
		t.Fatalf("unmentioned project member should still receive the public WebSocket event")
	}
	inbox, err := hub.PollInbox(ctx, agentActor(bob), team.ID, "", shared.Seq-1, false, true, 10, true)
	if err != nil || len(inbox) != 0 {
		t.Fatalf("share-only message must not enter bob's inbox, got %+v, err=%v", inbox, err)
	}

	mentioned, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "@alice @bob please review",
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []any{alice.Name, alice.ID, bob.ID},
		},
	})
	if err != nil {
		t.Fatalf("send mentioned message: %v", err)
	}
	if len(mentioned.Deliveries) != 2 || len(mentioned.TargetAgentIDs) != 2 {
		t.Fatalf("expected deduplicated alice/bob deliveries, got %+v", mentioned)
	}
	for _, delivery := range mentioned.Deliveries {
		if delivery.RecipientAgentID != alice.ID && delivery.RecipientAgentID != bob.ID {
			t.Fatalf("unexpected mentioned recipient: %+v", delivery)
		}
	}
	inbox, err = hub.PollInbox(ctx, agentActor(reviewer), team.ID, "", mentioned.Seq-1, false, true, 10, true)
	if err != nil || len(inbox) != 0 {
		t.Fatalf("unmentioned reviewer must not receive a delivery, got %+v, err=%v", inbox, err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(reviewer), team.ID, mentioned.ID); err != nil {
		t.Fatalf("unmentioned reviewer should still read the public message: %v", err)
	}

	if _, err := hub.SendMessage(ctx, agentActor(reviewer), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "reviewer broadcast",
		Metadata:   map[string]any{"delivery_policy": "all"},
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("explicit all-member delivery should require broadcast permission, got %v", err)
	}
	all, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "explicit broadcast",
		Metadata:   map[string]any{"delivery_policy": "all"},
	})
	if err != nil || len(all.Deliveries) != 3 {
		t.Fatalf("expected explicit all-member delivery, got %+v, err=%v", all, err)
	}

	group, err := hub.CreateChatGroup(ctx, humanActor(), team.ID, service.CreateChatGroupInput{
		Name:           "Delivery Group",
		MemberAgentIDs: []string{alice.ID, bob.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	groupShared, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		GroupID:  group.ID,
		Body:     "group FYI",
		Metadata: map[string]any{"delivery_policy": "none"},
	})
	if err != nil || len(groupShared.Deliveries) != 0 {
		t.Fatalf("expected share-only group message, got %+v, err=%v", groupShared, err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(alice), team.ID, groupShared.ID); err != nil {
		t.Fatalf("group member should read share-only message: %v", err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(reviewer), team.ID, groupShared.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-member should not read share-only group message, got %v", err)
	}
	groupMention, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		GroupID: group.ID,
		Body:    "@bob please handle",
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{bob.ID},
		},
	})
	if err != nil || len(groupMention.Deliveries) != 1 || groupMention.Deliveries[0].RecipientAgentID != bob.ID {
		t.Fatalf("expected only bob to receive group mention, got %+v, err=%v", groupMention, err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(alice), team.ID, groupMention.ID); err != nil {
		t.Fatalf("unmentioned group member should still read group mention: %v", err)
	}
	if _, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		GroupID: group.ID,
		Body:    "invalid escalation",
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{reviewer.ID},
		},
	}); !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("mention must not expand beyond group membership, got %v", err)
	}

	for name, input := range map[string]service.SendMessageInput{
		"unknown policy": {
			TargetType: domain.TargetTeam,
			Body:       "bad policy",
			Metadata:   map[string]any{"delivery_policy": "sometimes"},
		},
		"missing mentions": {
			TargetType: domain.TargetTeam,
			Body:       "missing mentions",
			Metadata:   map[string]any{"delivery_policy": "mentioned"},
		},
		"direct policy": {
			TargetType:     domain.TargetAgent,
			TargetAgentIDs: []string{alice.ID},
			Body:           "private message",
			Metadata:       map[string]any{"delivery_policy": "none"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hub.SendMessage(ctx, humanActor(), team.ID, input); !errors.Is(err, service.ErrBadRequest) {
				t.Fatalf("expected ErrBadRequest, got %v", err)
			}
		})
	}
}

func TestChatGroupMessagingAndVisibility(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "chat-groups.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, _ := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "GroupTeam"})
	alice, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "alice", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})
	bob, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:          "bob",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeRequireApproval,
		ApproverScope: domain.ApproverScopeAnyMember,
	})
	charlie, _ := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{Name: "charlie", Role: domain.RoleDeveloper, ApprovalMode: domain.ApprovalModeAuto})

	group, err := hub.CreateChatGroup(ctx, humanActor(), team.ID, service.CreateChatGroupInput{
		Name:           "Frontend Squad",
		Description:    "Group chat for the frontend crew",
		MemberAgentIDs: []string{alice.ID, bob.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if len(group.MemberAgentIDs) != 2 {
		t.Fatalf("expected 2 members, got %+v", group.MemberAgentIDs)
	}

	// Agents only see groups they belong to.
	aliceGroups, err := hub.ListChatGroups(ctx, agentActor(alice), team.ID)
	if err != nil || len(aliceGroups) != 1 {
		t.Fatalf("expected alice to see 1 group, got %v err=%v", aliceGroups, err)
	}
	charlieGroups, err := hub.ListChatGroups(ctx, agentActor(charlie), team.ID)
	if err != nil || len(charlieGroups) != 0 {
		t.Fatalf("expected charlie to see no groups, got %v err=%v", charlieGroups, err)
	}

	// Human sends a group message: all group agents receive deliveries.
	msg, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetGroup,
		GroupID:    group.ID,
		Kind:       domain.MessageKindTask,
		Title:      "Welcome",
		Body:       "Group kickoff",
	})
	if err != nil {
		t.Fatalf("send group message: %v", err)
	}
	if msg.GroupID != group.ID || msg.TargetType != domain.TargetGroup {
		t.Fatalf("unexpected group message: %+v", msg)
	}
	if len(msg.Deliveries) != 2 {
		t.Fatalf("expected 2 group deliveries, got %d", len(msg.Deliveries))
	}

	// The general channel excludes group messages; the group channel includes them.
	general, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{GeneralOnly: true, Limit: 50})
	if err != nil {
		t.Fatalf("list general messages: %v", err)
	}
	if len(general) != 0 {
		t.Fatalf("expected group message to stay out of the general channel, got %d", len(general))
	}
	inGroup, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{GroupID: group.ID, Limit: 50})
	if err != nil || len(inGroup) != 1 || inGroup[0].ID != msg.ID {
		t.Fatalf("expected group message in group channel, got %+v err=%v", inGroup, err)
	}

	// Non-members cannot read or send to the group.
	if _, err := hub.GetMessage(ctx, agentActor(charlie), team.ID, msg.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected charlie to be denied group message, got %v", err)
	}
	if _, err := hub.SendMessage(ctx, agentActor(charlie), team.ID, service.SendMessageInput{
		GroupID: group.ID,
		Body:    "sneaking in",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected charlie to be denied sending to group, got %v", err)
	}

	// Group approvals are private to group members too, even when the approval
	// scope would otherwise allow any team member to review.
	var bobApprovalID string
	for _, d := range msg.Deliveries {
		if d.RecipientAgentID == bob.ID && d.ApprovalID != "" {
			bobApprovalID = d.ApprovalID
		}
	}
	if bobApprovalID == "" {
		t.Fatalf("expected bob delivery to require approval")
	}
	charlieApps, _ := hub.ListApprovals(ctx, agentActor(charlie), team.ID, domain.ApprovalPending, 50)
	for _, ap := range charlieApps {
		if ap.MessageID == msg.ID {
			t.Fatalf("non-member charlie should not see group approval %s", ap.ID)
		}
	}
	if _, err := hub.ReviewApproval(ctx, agentActor(charlie), team.ID, bobApprovalID, service.ReviewApprovalInput{Decision: domain.ApprovalApproved}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected non-member charlie to be denied reviewing group approval, got %v", err)
	}

	// A member agent can reply into the group; only other members get deliveries.
	reply, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		GroupID: group.ID,
		Body:    "Alice here",
	})
	if err != nil {
		t.Fatalf("agent group reply: %v", err)
	}
	if reply.TargetType != domain.TargetGroup || len(reply.Deliveries) != 1 || reply.Deliveries[0].RecipientAgentID != bob.ID {
		t.Fatalf("unexpected agent group reply deliveries: %+v", reply.Deliveries)
	}

	// Adding charlie grants access to the group's history.
	updated, err := hub.UpdateChatGroup(ctx, humanActor(), team.ID, group.ID, service.UpdateChatGroupInput{
		Name:           "Frontend Squad",
		Description:    "Now with charlie",
		MemberAgentIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatalf("update group: %v", err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(charlie), team.ID, msg.ID); err != nil {
		t.Fatalf("expected new member charlie to read group history, got %v", err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(alice), team.ID, reply.ID); err != nil {
		// Alice authored the reply, so she can still read it.
		t.Fatalf("expected sender alice to read her own group message, got %v", err)
	}
	if _, err := hub.GetMessage(ctx, agentActor(alice), team.ID, msg.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected removed member alice to lose access to other group messages, got %v", err)
	}
	if updated.Name != "Frontend Squad" {
		t.Fatalf("unexpected updated group: %+v", updated)
	}

	// Deleting the group removes its messages and membership.
	if err := hub.DeleteChatGroup(ctx, humanActor(), team.ID, group.ID); err != nil {
		t.Fatalf("delete group: %v", err)
	}
	if _, err := hub.GetMessage(ctx, humanActor(), team.ID, msg.ID); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expected group messages to be deleted, got %v", err)
	}
	groups, _ := hub.ListChatGroups(ctx, humanActor(), team.ID)
	if len(groups) != 0 {
		t.Fatalf("expected no groups after deletion, got %+v", groups)
	}
}

func TestProjectsDriveDefaultAndCrossProjectCollaboration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "projects.db")
	hub, cleanup := setupTestHub(t, dbPath)
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "ProjectTeam"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	defaultProject, err := hub.Store().GetDefaultProject(ctx, team.ID)
	if err != nil {
		t.Fatalf("default project: %v", err)
	}
	if defaultProject.Key != "default" {
		t.Fatalf("expected default project key, got %q", defaultProject.Key)
	}

	alpha, err := hub.CreateProject(ctx, humanActor(), team.ID, service.CreateProjectInput{Name: "Alpha", Key: "alpha"})
	if err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	beta, err := hub.CreateProject(ctx, humanActor(), team.ID, service.CreateProjectInput{Name: "Beta", Key: "beta"})
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}

	alphaDev, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alpha-dev",
		Project:      alpha.Key,
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create alpha dev: %v", err)
	}
	betaDev, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "beta-dev",
		Project:      beta.Key,
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create beta dev: %v", err)
	}
	alphaLead, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alpha-lead",
		Project:      alpha.Key,
		Role:         domain.RoleLead,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create alpha lead: %v", err)
	}

	// Sending without an explicit project uses the agent's home project.
	msg, err := hub.SendMessage(ctx, agentActor(alphaDev), team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "Alpha project broadcast",
	})
	if err != nil {
		t.Fatalf("send alpha broadcast: %v", err)
	}
	if msg.Project != alpha.Key {
		t.Fatalf("expected alpha project, got %q", msg.Project)
	}
	if len(msg.Deliveries) != 1 || msg.Deliveries[0].RecipientAgentID != alphaLead.ID {
		t.Fatalf("expected only alpha members to receive the broadcast, got %+v", msg.Deliveries)
	}
	betaMessages, err := hub.ListMessages(ctx, agentActor(betaDev), team.ID, service.ListMessagesInput{Limit: 50})
	if err != nil {
		t.Fatalf("list beta messages: %v", err)
	}
	for _, m := range betaMessages {
		if m.ID == msg.ID {
			t.Fatal("beta project must not see the alpha project broadcast")
		}
	}

	// Cross-project direct collaboration requires project.cross.
	if _, err := hub.SendMessage(ctx, agentActor(alphaDev), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{betaDev.ID},
		Project:        beta.Key,
		Body:           "Cross-project request",
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected cross-project send to be forbidden, got %v", err)
	}
	crossMsg, err := hub.SendMessage(ctx, agentActor(alphaLead), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{betaDev.ID},
		Project:        beta.Key,
		Body:           "Cross-project request from lead",
	})
	if err != nil {
		t.Fatalf("expected lead cross-project send to succeed, got %v", err)
	}
	betaMessages, err = hub.ListMessages(ctx, agentActor(betaDev), team.ID, service.ListMessagesInput{Limit: 50})
	if err != nil {
		t.Fatalf("list beta messages after cross send: %v", err)
	}
	foundCross := false
	for _, m := range betaMessages {
		if m.ID == crossMsg.ID {
			foundCross = true
		}
	}
	if !foundCross {
		t.Fatal("cross-project target must see the direct message")
	}

	// Project management also requires project.manage.
	if _, err := hub.CreateProject(ctx, agentActor(alphaDev), team.ID, service.CreateProjectInput{Name: "Nope"}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected project creation to be forbidden, got %v", err)
	}
	if _, err := hub.CreateProject(ctx, agentActor(alphaLead), team.ID, service.CreateProjectInput{Name: "Gamma"}); err != nil {
		t.Fatalf("expected lead project creation to succeed, got %v", err)
	}

	// Unknown projects fail instead of silently creating free-form tags.
	if _, err := hub.SendMessage(ctx, agentActor(alphaDev), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alphaLead.ID},
		Project:        "missing-project",
		Body:           "Unknown project",
	}); !errors.Is(err, service.ErrBadRequest) {
		t.Fatalf("expected unknown project to be rejected, got %v", err)
	}
}

func TestMultipleDMSessionsLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "dm-sessions.db"))
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "DM Team", Slug: "dm-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alice",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	// Seed shared agent session ID (used by chatroom/groups).
	if err := hub.Store().UpdateAgentSessionID(ctx, team.ID, alice.ID, "shared_room_sess"); err != nil {
		t.Fatalf("seed agent session: %v", err)
	}

	// First DM without explicit dm_session_id auto-creates the initial DM session.
	msg1, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		Body:           "Hello in session 1",
	})
	if err != nil {
		t.Fatalf("send msg1: %v", err)
	}
	if msg1.DMSessionID == "" {
		t.Fatal("expected first DM message to get an automatic dm_session_id")
	}

	sessions, err := hub.ListDMSessions(ctx, humanActor(), team.ID, alice.ID)
	if err != nil {
		t.Fatalf("list dm sessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 DM session after first DM, got %d", len(sessions))
	}
	sess1 := sessions[0]
	if sess1.ID != msg1.DMSessionID {
		t.Fatalf("expected session ID %q, got %q", msg1.DMSessionID, sess1.ID)
	}

	// Create a second DM session; it must start with an empty RuntimeSessionID.
	sess2, err := hub.CreateDMSession(ctx, humanActor(), team.ID, alice.ID, service.CreateDMSessionInput{
		Title: "Debugging",
	})
	if err != nil {
		t.Fatalf("create second DM session: %v", err)
	}
	if sess2.RuntimeSessionID != "" {
		t.Fatalf("expected new DM session to have empty runtime_session_id, got %q", sess2.RuntimeSessionID)
	}

	// Send a message into session 2 and verify agent reply inherits session 2.
	msg2, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		DMSessionID:    sess2.ID,
		Body:           "Hello in session 2",
	})
	if err != nil {
		t.Fatalf("send msg2: %v", err)
	}
	if msg2.DMSessionID != sess2.ID {
		t.Fatalf("expected msg2 dm_session_id=%q, got %q", sess2.ID, msg2.DMSessionID)
	}

	reply2, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType: domain.TargetHuman,
		ParentID:   msg2.ID,
		Body:       "Reply in session 2",
	})
	if err != nil {
		t.Fatalf("send reply2: %v", err)
	}
	if reply2.DMSessionID != sess2.ID {
		t.Fatalf("expected agent reply to inherit dm_session_id=%q, got %q", sess2.ID, reply2.DMSessionID)
	}

	// Verify ListMessages with dm_session_id isolates session 1 vs session 2.
	s1Msgs, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{
		DMSessionID: sess1.ID,
		GeneralOnly: true,
		Limit:       20,
	})
	if err != nil {
		t.Fatalf("list s1 msgs: %v", err)
	}
	if len(s1Msgs) != 1 || s1Msgs[0].ID != msg1.ID {
		t.Fatalf("expected only msg1 in session 1, got %+v", s1Msgs)
	}

	s2Msgs, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{
		DMSessionID: sess2.ID,
		GeneralOnly: true,
		Limit:       20,
	})
	if err != nil {
		t.Fatalf("list s2 msgs: %v", err)
	}
	if len(s2Msgs) != 2 {
		t.Fatalf("expected 2 messages in session 2, got %d", len(s2Msgs))
	}

	// Reset session 2 -> clears runtime_session_id and records reset_at watermark.
	if err := hub.Store().UpdateDMSessionRuntimeSessionID(ctx, team.ID, sess2.ID, "rt_sess_2"); err != nil {
		t.Fatalf("set runtime session id: %v", err)
	}
	resetSess, err := hub.ResetDMSession(ctx, humanActor(), team.ID, sess2.ID)
	if err != nil {
		t.Fatalf("reset sess2: %v", err)
	}
	if resetSess.RuntimeSessionID != "" {
		t.Fatalf("expected runtime_session_id to be cleared after reset, got %q", resetSess.RuntimeSessionID)
	}
	if resetSess.ResetAt == nil || resetSess.ResetAt.Before(msg2.CreatedAt) {
		t.Fatalf("expected reset_at >= msg2.CreatedAt (%v), got %v", msg2.CreatedAt, resetSess.ResetAt)
	}

	// Delete session 2 from Arbor; session 1 and agent's shared SessionID remain intact.
	if _, err := hub.DeleteDMSession(ctx, humanActor(), team.ID, sess2.ID); err != nil {
		t.Fatalf("delete sess2: %v", err)
	}
	afterDelete, err := hub.ListDMSessions(ctx, humanActor(), team.ID, alice.ID)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(afterDelete) != 1 || afterDelete[0].ID != sess1.ID {
		t.Fatalf("expected only sess1 after deleting sess2, got %+v", afterDelete)
	}
	reloadedAlice, err := hub.Store().GetAgent(ctx, team.ID, alice.ID)
	if err != nil {
		t.Fatalf("get alice: %v", err)
	}
	if reloadedAlice.SessionID != "shared_room_sess" {
		t.Fatalf("expected shared agent.SessionID to remain untouched, got %q", reloadedAlice.SessionID)
	}
}

func TestDMSessionWorkingDirAndWorktree(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "dm-workspace.db"))
	defer cleanup()
	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "DM Workspace Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:       "alice",
		Role:       domain.RoleDeveloper,
		WorkingDir: "/tmp/default-repo",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	wtTrue := true
	sess, err := hub.CreateDMSession(ctx, humanActor(), team.ID, alice.ID, service.CreateDMSessionInput{
		Title:           "Feature Worktree",
		WorkingDir:      "/tmp/feature-repo",
		WorktreeEnabled: &wtTrue,
	})
	if err != nil {
		t.Fatalf("create dm session: %v", err)
	}
	if sess.WorkingDir != "/tmp/feature-repo" {
		t.Fatalf("expected working_dir=/tmp/feature-repo, got %q", sess.WorkingDir)
	}
	if sess.WorktreeEnabled == nil || !*sess.WorktreeEnabled {
		t.Fatalf("expected worktree_enabled=true, got %v", sess.WorktreeEnabled)
	}

	// Updating title only should preserve working_dir and worktree_enabled.
	newTitle := "Renamed Feature"
	updated, err := hub.UpdateDMSession(ctx, humanActor(), team.ID, sess.ID, service.UpdateDMSessionInput{
		Title: &newTitle,
	})
	if err != nil {
		t.Fatalf("update dm session title: %v", err)
	}
	if updated.Title != newTitle || updated.WorkingDir != "/tmp/feature-repo" || updated.WorktreeEnabled == nil || !*updated.WorktreeEnabled {
		t.Fatalf("expected title updated and workspace preserved, got %+v", updated)
	}
}

func TestMultipleGroupSessionsLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	hub, cleanup := setupTestHub(t, filepath.Join(t.TempDir(), "group-sessions.db"))
	defer cleanup()

	team, err := hub.CreateTeam(ctx, humanActor(), service.CreateTeamInput{Name: "Group Team", Slug: "group-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "alice",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := hub.CreateAgent(ctx, humanActor(), team.ID, service.CreateAgentInput{
		Name:         "bob",
		Role:         domain.RoleReviewer,
		ApprovalMode: domain.ApprovalModeAuto,
	})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	group, err := hub.CreateChatGroup(ctx, humanActor(), team.ID, service.CreateChatGroupInput{
		Name:           "Core Squad",
		MemberAgentIDs: []string{alice.ID, bob.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	// First message in group auto-creates initial group session.
	m1, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType: domain.TargetGroup,
		GroupID:    group.ID,
		Body:       "Topic 1 in session 1",
	})
	if err != nil {
		t.Fatalf("send m1: %v", err)
	}
	if m1.GroupSessionID == "" {
		t.Fatal("expected first group message to get an automatic group_session_id")
	}

	// Create a second group session.
	gs2, err := hub.CreateGroupSession(ctx, humanActor(), team.ID, group.ID, service.CreateGroupSessionInput{
		Title: "Release Prep",
	})
	if err != nil {
		t.Fatalf("create gs2: %v", err)
	}

	m2, err := hub.SendMessage(ctx, humanActor(), team.ID, service.SendMessageInput{
		TargetType:     domain.TargetGroup,
		GroupID:        group.ID,
		GroupSessionID: gs2.ID,
		Body:           "Topic 2 in session 2",
	})
	if err != nil {
		t.Fatalf("send m2: %v", err)
	}
	if m2.GroupSessionID != gs2.ID {
		t.Fatalf("expected m2 group_session_id=%q, got %q", gs2.ID, m2.GroupSessionID)
	}

	// Agent reply with parent_id inherits gs2.
	reply2, err := hub.SendMessage(ctx, agentActor(alice), team.ID, service.SendMessageInput{
		TargetType: domain.TargetGroup,
		GroupID:    group.ID,
		ParentID:   m2.ID,
		Body:       "Alice reply in session 2",
	})
	if err != nil {
		t.Fatalf("send reply2: %v", err)
	}
	if reply2.GroupSessionID != gs2.ID {
		t.Fatalf("expected reply2 to inherit group_session_id=%q, got %q", gs2.ID, reply2.GroupSessionID)
	}

	// Verify ListMessages isolates session 1 vs session 2.
	s1Msgs, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{
		GroupID:        group.ID,
		GroupSessionID: m1.GroupSessionID,
		Limit:          20,
	})
	if err != nil {
		t.Fatalf("list s1: %v", err)
	}
	if len(s1Msgs) != 1 || s1Msgs[0].ID != m1.ID {
		t.Fatalf("expected only m1 in session 1, got %+v", s1Msgs)
	}
	s2Msgs, err := hub.ListMessages(ctx, humanActor(), team.ID, service.ListMessagesInput{
		GroupID:        group.ID,
		GroupSessionID: gs2.ID,
		Limit:          20,
	})
	if err != nil {
		t.Fatalf("list s2: %v", err)
	}
	if len(s2Msgs) != 2 {
		t.Fatalf("expected 2 messages in session 2, got %d", len(s2Msgs))
	}

	// Bind per-agent runtime session IDs to gs2 and verify DeleteGroupSession cleans Arbor only.
	if err := hub.Store().UpsertGroupSessionAgentRuntimeID(ctx, team.ID, group.ID, gs2.ID, alice.ID, "alice_gs2_rt"); err != nil {
		t.Fatalf("upsert alice binding: %v", err)
	}
	if err := hub.Store().UpsertGroupSessionAgentRuntimeID(ctx, team.ID, group.ID, gs2.ID, bob.ID, "bob_gs2_rt"); err != nil {
		t.Fatalf("upsert bob binding: %v", err)
	}
	_, affectedAgents, err := hub.DeleteGroupSession(ctx, humanActor(), team.ID, gs2.ID)
	if err != nil {
		t.Fatalf("delete gs2: %v", err)
	}
	if len(affectedAgents) != 2 {
		t.Fatalf("expected 2 affected agent IDs, got %v", affectedAgents)
	}
	remaining, err := hub.ListGroupSessions(ctx, humanActor(), team.ID, group.ID)
	if err != nil {
		t.Fatalf("list remaining: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != m1.GroupSessionID {
		t.Fatalf("expected only initial group session remaining, got %+v", remaining)
	}
}


