package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/songsong/ateam/backend/internal/broker"
	"github.com/songsong/ateam/backend/internal/domain"
	"github.com/songsong/ateam/backend/internal/runtime"
	"github.com/songsong/ateam/backend/internal/service"
	"github.com/songsong/ateam/backend/internal/store"
)

func setupTestSupervisor(t *testing.T) (*service.Hub, *Supervisor, domain.Actor) {
	t.Helper()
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

	reg := runtime.NewRegistry()
	sup := NewSupervisor(hub, reg, t.TempDir(), 15*time.Second)
	sup.SetServerURL("http://127.0.0.1:18080")
	sup.Start(context.Background())
	t.Cleanup(func() { sup.Stop() })

	human := domain.Actor{
		Type: domain.ActorHuman,
		ID:   "human_commander",
		Name: "Commander",
		Role: "commander",
	}
	return hub, sup, human
}

func newPromptAgent(t *testing.T, hub *service.Hub, human domain.Actor, teamID, name string) *domain.Agent {
	t.Helper()
	agent, err := hub.CreateAgent(context.Background(), human, teamID, service.CreateAgentInput{
		Name:         name,
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
		RuntimeType:  domain.RuntimeExternal,
	})
	if err != nil {
		t.Fatalf("create prompt agent %s: %v", name, err)
	}
	return agent
}

func renderPromptForTest(agent *domain.Agent, message *domain.Message, sup *Supervisor) string {
	actor := domain.Actor{
		Type:   domain.ActorAgent,
		ID:     agent.ID,
		Name:   agent.Name,
		Role:   agent.Role,
		TeamID: agent.TeamID,
		Agent:  agent,
	}
	return sup.buildPrompt(context.Background(), agent, actor, domain.InboxItem{
		Delivery: domain.Delivery{ID: "dlv_prompt_test"},
		Message:  *message,
	})
}

func TestBuildPromptIncludesPublicAndReferencedContext(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)
	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Prompt Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice := newPromptAgent(t, hub, human, team.ID, "alice")
	bob := newPromptAgent(t, hub, human, team.ID, "bob")

	root, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "ROOT-REFERENCE",
		Metadata:   map[string]any{"delivery_policy": "none"},
	})
	if err != nil {
		t.Fatalf("send root context: %v", err)
	}
	parent, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "PARENT-REFERENCE",
		ParentID:   root.ID,
		Metadata:   map[string]any{"delivery_policy": "none"},
	})
	if err != nil {
		t.Fatalf("send parent context: %v", err)
	}
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "PUBLIC-RECENT-CONTEXT",
		Metadata:   map[string]any{"delivery_policy": "none"},
	}); err != nil {
		t.Fatalf("send recent context: %v", err)
	}
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{bob.ID},
		Body:           "BOB-PRIVATE-SECRET",
	}); err != nil {
		t.Fatalf("send bob private message: %v", err)
	}
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{alice.ID},
		Body:           "ALICE-DM-NOT-CHATROOM-CONTEXT",
	}); err != nil {
		t.Fatalf("send alice private message: %v", err)
	}
	task, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "@alice CURRENT-TASK",
		ParentID:   parent.ID,
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{alice.ID},
		},
	})
	if err != nil {
		t.Fatalf("send current task: %v", err)
	}

	prompt := renderPromptForTest(alice, task, sup)
	for _, expected := range []string{"ROOT-REFERENCE", "PARENT-REFERENCE", "PUBLIC-RECENT-CONTEXT", "CURRENT-TASK", "Referenced Message Context", "Recent Conversation Context"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("expected prompt to contain %q, got:\n%s", expected, prompt)
		}
	}
	for _, unexpected := range []string{"BOB-PRIVATE-SECRET", "ALICE-DM-NOT-CHATROOM-CONTEXT"} {
		if strings.Contains(prompt, unexpected) {
			t.Fatalf("prompt leaked unrelated private context %q:\n%s", unexpected, prompt)
		}
	}
	if strings.Count(prompt, "ROOT-REFERENCE") != 1 || strings.Count(prompt, "PARENT-REFERENCE") != 1 {
		t.Fatalf("referenced messages should not be duplicated in recent context:\n%s", prompt)
	}
	if !strings.Contains(prompt, `target_type: "team"`) || !strings.Contains(prompt, fmt.Sprintf("parent_id: %q", task.ID)) {
		t.Fatalf("expected explicit public-chatroom reply routing with the current parent ID:\n%s", prompt)
	}
	if !strings.Contains(prompt, "target_type=human` only for an intentionally private reply") {
		t.Fatalf("expected private human replies to be explicitly discouraged for public results:\n%s", prompt)
	}
}

func TestBuildPromptUsesGroupAndDirectConversationBoundaries(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)
	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Prompt Boundaries"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice := newPromptAgent(t, hub, human, team.ID, "alice")
	bob := newPromptAgent(t, hub, human, team.ID, "bob")

	t.Run("group", func(t *testing.T) {
		group, err := hub.CreateChatGroup(ctx, human, team.ID, service.CreateChatGroupInput{
			Name:           "Prompt Group",
			MemberAgentIDs: []string{alice.ID, bob.ID},
		})
		if err != nil {
			t.Fatalf("create group: %v", err)
		}
		if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			GroupID:  group.ID,
			Body:     "GROUP-SHARED-CONTEXT",
			Metadata: map[string]any{"delivery_policy": "none"},
		}); err != nil {
			t.Fatalf("send group context: %v", err)
		}
		chatroomParent, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			TargetType: domain.TargetTeam,
			Body:       "CHATROOM-PARENT-NOT-IN-GROUP",
			Metadata:   map[string]any{"delivery_policy": "none"},
		})
		if err != nil {
			t.Fatalf("send cross-source parent: %v", err)
		}
		task, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			GroupID:  group.ID,
			ParentID: chatroomParent.ID,
			Body:     "GROUP-CURRENT-TASK",
			Metadata: map[string]any{
				"delivery_policy":   "mentioned",
				"mention_agent_ids": []string{alice.ID},
			},
		})
		if err != nil {
			t.Fatalf("send group task: %v", err)
		}
		prompt := renderPromptForTest(alice, task, sup)
		if !strings.Contains(prompt, "GROUP-SHARED-CONTEXT") {
			t.Fatalf("expected shared group context in prompt:\n%s", prompt)
		}
		if strings.Contains(prompt, "CHATROOM-PARENT-NOT-IN-GROUP") {
			t.Fatalf("group prompt included referenced context from another conversation:\n%s", prompt)
		}
		if !strings.Contains(prompt, fmt.Sprintf("parent_id: %q", task.ID)) {
			t.Fatalf("expected group reply instructions to retain the current thread:\n%s", prompt)
		}
	})

	t.Run("group project", func(t *testing.T) {
		group, err := hub.CreateChatGroup(ctx, human, team.ID, service.CreateChatGroupInput{
			Name:           "Prompt Project Group",
			MemberAgentIDs: []string{alice.ID, bob.ID},
		})
		if err != nil {
			t.Fatalf("create group: %v", err)
		}
		if _, err := hub.CreateProject(ctx, human, team.ID, service.CreateProjectInput{
			Name: "Other Project",
			Key:  "other",
		}); err != nil {
			t.Fatalf("create other project: %v", err)
		}
		parent, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			GroupID:  group.ID,
			Project:  "other",
			Body:     "GROUP-OTHER-PROJECT-PARENT",
			Metadata: map[string]any{"delivery_policy": "none"},
		})
		if err != nil {
			t.Fatalf("send other-project group context: %v", err)
		}
		task, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			GroupID:  group.ID,
			Project:  "default",
			ParentID: parent.ID,
			Body:     "GROUP-DEFAULT-PROJECT-TASK",
			Metadata: map[string]any{
				"delivery_policy":   "mentioned",
				"mention_agent_ids": []string{alice.ID},
			},
		})
		if err != nil {
			t.Fatalf("send group task: %v", err)
		}
		prompt := renderPromptForTest(alice, task, sup)
		if strings.Contains(prompt, "GROUP-OTHER-PROJECT-PARENT") {
			t.Fatalf("group prompt included context from another project:\n%s", prompt)
		}
	})

	t.Run("direct", func(t *testing.T) {
		if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			TargetType: domain.TargetTeam,
			Body:       "PUBLIC-NOT-DM-CONTEXT",
			Metadata:   map[string]any{"delivery_policy": "none"},
		}); err != nil {
			t.Fatalf("send public message: %v", err)
		}
		previous, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			TargetType:     domain.TargetAgent,
			TargetAgentIDs: []string{alice.ID},
			Body:           "PREVIOUS-HUMAN-DM-CONTEXT",
		})
		if err != nil {
			t.Fatalf("send previous DM: %v", err)
		}
		if _, err := hub.SendMessage(ctx, domain.Actor{Type: domain.ActorAgent, ID: alice.ID, Name: alice.Name, Role: alice.Role, TeamID: alice.TeamID, Agent: alice}, team.ID, service.SendMessageInput{
			TargetType: domain.TargetHuman,
			Body:       "PREVIOUS-AGENT-DM-CONTEXT",
			ParentID:   previous.ID,
		}); err != nil {
			t.Fatalf("send agent DM reply: %v", err)
		}
		task, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			TargetType:     domain.TargetAgent,
			TargetAgentIDs: []string{alice.ID},
			Body:           "CURRENT-DM-TASK",
		})
		if err != nil {
			t.Fatalf("send current DM: %v", err)
		}
		prompt := renderPromptForTest(alice, task, sup)
		for _, expected := range []string{"PREVIOUS-HUMAN-DM-CONTEXT", "PREVIOUS-AGENT-DM-CONTEXT", "CURRENT-DM-TASK"} {
			if !strings.Contains(prompt, expected) {
				t.Fatalf("expected DM prompt to contain %q:\n%s", expected, prompt)
			}
		}
		if strings.Contains(prompt, "PUBLIC-NOT-DM-CONTEXT") || strings.Contains(prompt, "GROUP-SHARED-CONTEXT") {
			t.Fatalf("DM prompt included another conversation:\n%s", prompt)
		}
		if strings.Contains(prompt, "This delivery came from the public chatroom") {
			t.Fatalf("DM prompt should not contain public-chatroom reply instructions:\n%s", prompt)
		}
	})
}

func TestBuildPromptRecentContextLimitAndRuneSafeClipping(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)
	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Prompt Limits"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice := newPromptAgent(t, hub, human, team.ID, "alice")
	for i := 1; i <= 8; i++ {
		if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
			TargetType: domain.TargetTeam,
			Body:       fmt.Sprintf("CONTEXT-%02d", i),
			Metadata:   map[string]any{"delivery_policy": "none"},
		}); err != nil {
			t.Fatalf("send context %d: %v", i, err)
		}
	}
	task, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "CURRENT-LIMIT-TASK",
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{alice.ID},
		},
	})
	if err != nil {
		t.Fatalf("send limit task: %v", err)
	}
	prompt := renderPromptForTest(alice, task, sup)
	for i := 1; i <= 8; i++ {
		marker := fmt.Sprintf("CONTEXT-%02d", i)
		contains := strings.Contains(prompt, marker)
		if i <= 2 && contains {
			t.Fatalf("expected %s to fall outside the recent-six window:\n%s", marker, prompt)
		}
		if i >= 3 && !contains {
			t.Fatalf("expected %s in the recent-six window:\n%s", marker, prompt)
		}
	}

	clipped := clipPromptText(strings.Repeat("界", 300), 101)
	if got := len([]rune(clipped)); got != 101 {
		t.Fatalf("expected clipped string to contain 101 runes, got %d", got)
	}
	if !strings.Contains(clipped, "[truncated]") || !strings.HasPrefix(clipped, "界") || !strings.HasSuffix(clipped, "界") {
		t.Fatalf("expected rune-safe clipping with head, tail, and marker, got %q", clipped)
	}
}

func TestSupervisorAutoDispatchAndRunHistory(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Local Team", Slug: "local-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}

	agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:          "local-worker",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeAnyMember,
		RuntimeType:   domain.RuntimeCustomCmd,
		BinaryPath:    "/bin/sh",
		ExtraArgs:     []string{"-c", `echo "handled:$ATEAM_AGENT_NAME:$ATEAM_DELIVERY_ID"`},
		AutoDispatch:  true,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	_, err = hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{agent.ID},
		Kind:           domain.MessageKindTask,
		Title:          "Run local task",
		Body:           "Please process this locally",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var finished *domain.AgentRun
	for time.Now().Before(deadline) {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, agent.ID, "", 10, 0)
		if err == nil && len(runs) > 0 && runs[0].Status == domain.RunStatusSucceeded {
			r := runs[0]
			finished = &r
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if finished == nil {
		runs, _ := hub.ListAgentRuns(ctx, human, team.ID, agent.ID, "", 10, 0)
		t.Fatalf("expected auto-dispatched run to succeed within timeout; got runs=%+v", runs)
	}
	if !strings.Contains(finished.Summary, "handled:local-worker:") {
		t.Fatalf("unexpected run summary: %q", finished.Summary)
	}

	logs, err := sup.ReadRunLogs(ctx, human, team.ID, finished.ID)
	if err != nil {
		t.Fatalf("ReadRunLogs failed: %v", err)
	}
	if !strings.Contains(logs, "handled:local-worker:") {
		t.Fatalf("expected output in persisted run logs, got: %s", logs)
	}
	_, entries, err := sup.ReadRunLogBundle(ctx, human, team.ID, finished.ID)
	if err != nil {
		t.Fatalf("ReadRunLogBundle failed: %v", err)
	}
	messageSeen := false
	for _, entry := range entries {
		if entry.Kind == domain.RunLogKindMessage && strings.Contains(entry.Text, "handled:local-worker:") {
			messageSeen = true
		}
	}
	if !messageSeen {
		t.Fatalf("expected structured message entry in persisted logs, got: %+v", entries)
	}
}

func TestSupervisorDispatchesOnlyMentionedAgents(t *testing.T) {
	ctx := context.Background()
	hub, _, human := setupTestSupervisor(t)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Mention Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	newLocalAgent := func(name string) *domain.Agent {
		t.Helper()
		agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
			Name:         name,
			Role:         domain.RoleDeveloper,
			ApprovalMode: domain.ApprovalModeAuto,
			RuntimeType:  domain.RuntimeCustomCmd,
			BinaryPath:   "/bin/sh",
			ExtraArgs:    []string{"-c", "echo handled:$ATEAM_AGENT_NAME"},
			AutoDispatch: true,
		})
		if err != nil {
			t.Fatalf("create agent %s: %v", name, err)
		}
		return agent
	}
	alice := newLocalAgent("alice")
	bob := newLocalAgent("bob")

	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "share without waking anyone",
		Metadata:   map[string]any{"delivery_policy": "none"},
	}); err != nil {
		t.Fatalf("send share-only message: %v", err)
	}
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType: domain.TargetTeam,
		Body:       "@alice please handle this",
		Metadata: map[string]any{
			"delivery_policy":   "mentioned",
			"mention_agent_ids": []string{alice.ID},
		},
	}); err != nil {
		t.Fatalf("send mentioned message: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	aliceFinished := false
	for time.Now().Before(deadline) {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, alice.ID, "", 10, 0)
		if err == nil && len(runs) == 1 && runs[0].Status == domain.RunStatusSucceeded {
			aliceFinished = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !aliceFinished {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, alice.ID, "", 10, 0)
		t.Fatalf("expected alice's mentioned delivery to run, got %+v, err=%v", runs, err)
	}
	// Give any incorrectly enqueued work for bob a chance to surface before
	// asserting that neither the share-only nor the mentioned message ran him.
	time.Sleep(100 * time.Millisecond)
	runs, err := hub.ListAgentRuns(ctx, human, team.ID, bob.ID, "", 10, 0)
	if err != nil {
		t.Fatalf("list bob runs: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("bob was not mentioned and should not have run, got %+v", runs)
	}
}

func TestSupervisorLoopGuard(t *testing.T) {
	ctx := context.Background()
	hub, _, human := setupTestSupervisor(t)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Guard Team", Slug: "guard-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}

	agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:          "loop-agent",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeAnyMember,
		RuntimeType:   domain.RuntimeCustomCmd,
		BinaryPath:    "/bin/sh",
		ExtraArgs:     []string{"-c", "echo should-not-run"},
		AutoDispatch:  true,
		MaxHops:       3,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	_, err = hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{agent.ID},
		Kind:           domain.MessageKindTask,
		Title:          "Looping message",
		Body:           "hop limit test",
		Metadata:       map[string]any{"hop_count": 3},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var failedRun *domain.AgentRun
	for time.Now().Before(deadline) {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, agent.ID, "", 10, 0)
		if err == nil && len(runs) > 0 && runs[0].Status == domain.RunStatusFailed {
			r := runs[0]
			failedRun = &r
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if failedRun == nil {
		t.Fatalf("expected loop guard to fail the run")
	}
	if !strings.Contains(failedRun.ErrorMessage, "loop guard triggered") {
		t.Fatalf("expected loop guard error message, got: %q", failedRun.ErrorMessage)
	}
}

func TestSupervisorWakeRequiresPermission(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Wake Team", Slug: "wake-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	target, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:          "target-agent",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeAnyMember,
		RuntimeType:   domain.RuntimeCustomCmd,
		BinaryPath:    "/bin/true",
	})
	if err != nil {
		t.Fatalf("create target agent: %v", err)
	}
	waker, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:          "waker-agent",
		Role:          domain.RoleDeveloper,
		ApprovalMode:  domain.ApprovalModeAuto,
		ApproverScope: domain.ApproverScopeAnyMember,
		RuntimeType:   domain.RuntimeExternal,
	})
	if err != nil {
		t.Fatalf("create waker agent: %v", err)
	}

	noWake := []string{domain.PermMessageSend, domain.PermFileRead}
	stripped, err := hub.UpdateAgent(ctx, human, team.ID, waker.ID, service.UpdateAgentInput{Permissions: noWake})
	if err != nil {
		t.Fatalf("remove wake permission: %v", err)
	}
	wakerActor := domain.Actor{
		Type:   domain.ActorAgent,
		ID:     waker.ID,
		Name:   waker.Name,
		Role:   waker.Role,
		TeamID: team.ID,
		Agent:  stripped,
	}
	if err := sup.TriggerAgent(ctx, wakerActor, team.ID, target.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected forbidden without agent.wake, got %v", err)
	}

	withWake := append(append([]string{}, noWake...), domain.PermAgentWake)
	updated, err := hub.UpdateAgent(ctx, human, team.ID, waker.ID, service.UpdateAgentInput{Permissions: withWake})
	if err != nil {
		t.Fatalf("grant wake permission: %v", err)
	}
	wakerActor.Agent = updated
	if err := sup.TriggerAgent(ctx, wakerActor, team.ID, target.ID); err != nil {
		t.Fatalf("expected wake to succeed with agent.wake, got %v", err)
	}
}

func TestSupervisorActiveRunLogsServedFromMemoryUntilPersisted(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Live Log Team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}

	agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:         "slow-worker",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
		RuntimeType:  domain.RuntimeCustomCmd,
		BinaryPath:   "/bin/sh",
		ExtraArgs:    []string{"-c", `echo "live-line-1"; sleep 0.35; echo "live-line-2"`},
		AutoDispatch: true,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{agent.ID},
		Kind:           domain.MessageKindTask,
		Title:          "Live log test",
		Body:           "Produce output in two steps",
	}); err != nil {
		t.Fatalf("send message: %v", err)
	}

	// Wait until the run is active and live-line-1 is readable from memory.
	deadline := time.Now().Add(5 * time.Second)
	var runningRun *domain.AgentRun
	var sawLiveLine bool
	for time.Now().Before(deadline) {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, agent.ID, "", 10, 0)
		if err == nil && len(runs) > 0 {
			r := runs[0]
			if r.Status == domain.RunStatusRunning {
				runningRun = &r
				raw, _, readErr := sup.ReadRunLogBundle(ctx, human, team.ID, r.ID)
				if readErr == nil && strings.Contains(raw, "live-line-1") {
					sawLiveLine = true
					break
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawLiveLine || runningRun == nil {
		t.Fatalf("expected to read live-line-1 from active run memory buffer before completion")
	}

	// While running, neither uncompressed .jsonl nor final .jsonl.gz should be on disk.
	if _, err := os.Stat(runningRun.LogPath); !os.IsNotExist(err) {
		t.Fatalf("expected no .jsonl.gz on disk while run is active, got err=%v", err)
	}
	if _, err := os.Stat(strings.TrimSuffix(runningRun.LogPath, ".gz")); !os.IsNotExist(err) {
		t.Fatalf("expected no intermediate .jsonl on disk while run is active, got err=%v", err)
	}

	// Wait for completion and verify persisted .jsonl.gz and memory cleanup.
	var finished *domain.AgentRun
	for time.Now().Before(deadline) {
		runs, err := hub.ListAgentRuns(ctx, human, team.ID, agent.ID, "", 10, 0)
		if err == nil && len(runs) > 0 && runs[0].Status == domain.RunStatusSucceeded {
			r := runs[0]
			finished = &r
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finished == nil {
		t.Fatalf("expected run to finish within timeout")
	}
	if !strings.HasSuffix(finished.LogPath, ".jsonl.gz") {
		t.Fatalf("expected persisted log path to end with .jsonl.gz, got %q", finished.LogPath)
	}
	if _, err := os.Stat(finished.LogPath); err != nil {
		t.Fatalf("expected persisted .jsonl.gz file to exist: %v", err)
	}
	if _, err := os.Stat(strings.TrimSuffix(finished.LogPath, ".gz")); !os.IsNotExist(err) {
		t.Fatalf("expected no leftover uncompressed .jsonl file, got err=%v", err)
	}

	sup.mu.RLock()
	_, stillInMemory := sup.activeRunLogs[finished.ID]
	sup.mu.RUnlock()
	if stillInMemory {
		t.Fatalf("expected activeRunLogs entry to be cleaned up after completion")
	}

	raw, _, err := sup.ReadRunLogBundle(ctx, human, team.ID, finished.ID)
	if err != nil {
		t.Fatalf("ReadRunLogBundle after completion failed: %v", err)
	}
	if !strings.Contains(raw, "live-line-1") || !strings.Contains(raw, "live-line-2") {
		t.Fatalf("expected both lines in persisted gzip log, got:\n%s", raw)
	}
}

type recordingSessionAdapter struct {
	mu          sync.Mutex
	reqs        []runtime.RunRequest
	nextSession int
}

func (a *recordingSessionAdapter) Type() string        { return domain.RuntimeCustomCmd }
func (a *recordingSessionAdapter) Label() string       { return "Recording" }
func (a *recordingSessionAdapter) Description() string { return "Test adapter" }
func (a *recordingSessionAdapter) Detect(_ context.Context, _ string) domain.DetectedRuntime {
	return domain.DetectedRuntime{Type: domain.RuntimeCustomCmd, Available: true}
}
func (a *recordingSessionAdapter) Run(_ context.Context, req runtime.RunRequest, _ func(int), _ func(runtime.LogChunk)) (runtime.RunResult, error) {
	a.mu.Lock()
	a.reqs = append(a.reqs, req)
	sid := req.SessionID
	if sid == "" {
		a.nextSession++
		sid = fmt.Sprintf("rt_sess_%d", a.nextSession)
	}
	a.mu.Unlock()
	return runtime.RunResult{ExitCode: 0, SessionID: sid, FinalOutput: "ok"}, nil
}

func TestSupervisorDMSessionIsolationPreservesSharedSession(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)

	adapter := &recordingSessionAdapter{}
	sup.Registry().Register(adapter)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Iso Team", Slug: "iso-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	agent, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:         "worker",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
		RuntimeType:  domain.RuntimeCustomCmd,
		AutoDispatch: true,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := hub.Store().UpdateAgentSessionID(ctx, team.ID, agent.ID, "shared_room_1"); err != nil {
		t.Fatalf("seed shared session: %v", err)
	}

	// Create 2 DM sessions.
	dm2, err := hub.CreateDMSession(ctx, human, team.ID, agent.ID, service.CreateDMSessionInput{Title: "Second"})
	if err != nil {
		t.Fatalf("create dm2: %v", err)
	}

	// 1) Send a DM in dm2 -> should run with empty SessionID and SessionKey "dm:<dm2.ID>",
	//    saving the returned runtime session ID to dm2 without touching agent.SessionID.
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetAgent,
		TargetAgentIDs: []string{agent.ID},
		DMSessionID:    dm2.ID,
		Body:           "Turn 1 in DM 2",
	}); err != nil {
		t.Fatalf("send dm2 msg: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		adapter.mu.Lock()
		n := len(adapter.reqs)
		adapter.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Wait briefly for post-run persistence to complete.
	var updatedDM2 *domain.DMSession
	for time.Now().Before(deadline) {
		if s, err := hub.Store().GetDMSession(ctx, team.ID, dm2.ID); err == nil && s.RuntimeSessionID != "" {
			updatedDM2 = s
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if updatedDM2 == nil || updatedDM2.RuntimeSessionID != "rt_sess_1" {
		t.Fatalf("expected dm2 runtime_session_id=rt_sess_1, got %+v", updatedDM2)
	}

	// Verify agent.SessionID (shared group/room session) was NOT overwritten!
	reloadedAgent, err := hub.Store().GetAgent(ctx, team.ID, agent.ID)
	if err != nil {
		t.Fatalf("get agent: %v", err)
	}
	if reloadedAgent.SessionID != "shared_room_1" {
		t.Fatalf("expected shared agent.SessionID to remain shared_room_1, got %q", reloadedAgent.SessionID)
	}

	adapter.mu.Lock()
	req0 := adapter.reqs[0]
	adapter.mu.Unlock()
	if req0.SessionID != "" || req0.SessionKey != "dm:"+dm2.ID {
		t.Fatalf("unexpected first DM request: SessionID=%q SessionKey=%q", req0.SessionID, req0.SessionKey)
	}
}

func TestSupervisorGroupSessionPerAgentBinding(t *testing.T) {
	ctx := context.Background()
	hub, sup, human := setupTestSupervisor(t)

	adapter := &recordingSessionAdapter{}
	sup.Registry().Register(adapter)

	team, err := hub.CreateTeam(ctx, human, service.CreateTeamInput{Name: "Grp Iso Team", Slug: "grp-iso-team"})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	alice, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:         "alice",
		Role:         domain.RoleDeveloper,
		ApprovalMode: domain.ApprovalModeAuto,
		RuntimeType:  domain.RuntimeCustomCmd,
		AutoDispatch: true,
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := hub.CreateAgent(ctx, human, team.ID, service.CreateAgentInput{
		Name:         "bob",
		Role:         domain.RoleReviewer,
		ApprovalMode: domain.ApprovalModeAuto,
		RuntimeType:  domain.RuntimeCustomCmd,
		AutoDispatch: true,
	})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	_ = hub.Store().UpdateAgentSessionID(ctx, team.ID, alice.ID, "alice_room")
	_ = hub.Store().UpdateAgentSessionID(ctx, team.ID, bob.ID, "bob_room")

	group, err := hub.CreateChatGroup(ctx, human, team.ID, service.CreateChatGroupInput{
		Name:           "Squad",
		MemberAgentIDs: []string{alice.ID, bob.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	gs2, err := hub.CreateGroupSession(ctx, human, team.ID, group.ID, service.CreateGroupSessionInput{Title: "Session 2"})
	if err != nil {
		t.Fatalf("create gs2: %v", err)
	}

	// Send a message into gs2 targeting both members -> each gets its own runtime
	// session ID bound to (gs2.ID, agent.ID) without overwriting agent.SessionID.
	if _, err := hub.SendMessage(ctx, human, team.ID, service.SendMessageInput{
		TargetType:     domain.TargetGroup,
		GroupID:        group.ID,
		GroupSessionID: gs2.ID,
		Body:           "Coordinate in gs2",
	}); err != nil {
		t.Fatalf("send group msg: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var aliceRT, bobRT string
	for time.Now().Before(deadline) {
		aliceRT, _ = hub.Store().GetGroupSessionAgentRuntimeID(ctx, team.ID, gs2.ID, alice.ID)
		bobRT, _ = hub.Store().GetGroupSessionAgentRuntimeID(ctx, team.ID, gs2.ID, bob.ID)
		if aliceRT != "" && bobRT != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if aliceRT == "" || bobRT == "" || aliceRT == bobRT {
		t.Fatalf("expected distinct per-agent runtime session IDs in gs2, got alice=%q bob=%q", aliceRT, bobRT)
	}

	reloadedAlice, _ := hub.Store().GetAgent(ctx, team.ID, alice.ID)
	reloadedBob, _ := hub.Store().GetAgent(ctx, team.ID, bob.ID)
	if reloadedAlice.SessionID != "alice_room" || reloadedBob.SessionID != "bob_room" {
		t.Fatalf("expected chatroom SessionIDs preserved, got alice=%q bob=%q", reloadedAlice.SessionID, reloadedBob.SessionID)
	}
}


