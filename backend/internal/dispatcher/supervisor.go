package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/songsong/arbor/backend/internal/broker"
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/runtime"
	"github.com/songsong/arbor/backend/internal/service"
)

type dispatchJob struct {
	TeamID  string
	AgentID string
	Manual  bool
}

type pendingACPPermission struct {
	req      domain.ACPPermissionRequest
	respCh   chan runtime.ACPPermissionDecision
	resolved bool
}

type Supervisor struct {
	hub        *service.Hub
	registry   *runtime.Registry
	logsDir    string
	runTimeout time.Duration

	mu             sync.RWMutex
	serverURL      string
	mcpServerURL   string
	retentionDays  int
	maxRunsPerTeam int
	started        bool
	sub            *broker.Subscriber
	cancelAll      context.CancelFunc
	queues         map[string]chan dispatchJob
	activeRuns     map[string]context.CancelFunc
	activeRunLogs  map[string]*runLogBuffer
	pendingPerms   map[string]*pendingACPPermission
	wg             sync.WaitGroup
}

func NewSupervisor(hub *service.Hub, registry *runtime.Registry, logsDir string, runTimeout time.Duration) *Supervisor {
	if strings.TrimSpace(logsDir) == "" {
		logsDir = "./data/logs"
	}
	if runTimeout <= 0 {
		runTimeout = 10 * time.Minute
	}
	_ = os.MkdirAll(logsDir, 0o755)
	return &Supervisor{
		hub:            hub,
		registry:       registry,
		logsDir:        logsDir,
		runTimeout:     runTimeout,
		retentionDays:  14,
		maxRunsPerTeam: 200,
		queues:         make(map[string]chan dispatchJob),
		activeRuns:     make(map[string]context.CancelFunc),
		activeRunLogs:  make(map[string]*runLogBuffer),
		pendingPerms:   make(map[string]*pendingACPPermission),
	}
}

func (s *Supervisor) SetRetentionPolicy(days, maxPerTeam int) {
	s.mu.Lock()
	if days >= 0 {
		s.retentionDays = days
	}
	if maxPerTeam >= 0 {
		s.maxRunsPerTeam = maxPerTeam
	}
	s.mu.Unlock()
}

func (s *Supervisor) Registry() *runtime.Registry {
	return s.registry
}

func (s *Supervisor) SetServerURL(baseURL string) {
	s.mu.Lock()
	s.serverURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	s.mu.Unlock()
}

func (s *Supervisor) ServerURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serverURL
}

func (s *Supervisor) SetMCPServerURL(mcpURL string) {
	s.mu.Lock()
	s.mcpServerURL = strings.TrimRight(strings.TrimSpace(mcpURL), "/")
	s.mu.Unlock()
}

func (s *Supervisor) MCPServerURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.mcpServerURL != "" {
		return s.mcpServerURL
	}
	if s.serverURL != "" {
		return s.serverURL + "/mcp"
	}
	return ""
}

func (s *Supervisor) Start(parentCtx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parentCtx)
	s.cancelAll = cancel
	s.sub = s.hub.Broker().Subscribe("")
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-s.sub.Ch:
				if !ok {
					return
				}
				s.handleEvent(ctx, ev)
			}
		}
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.pruneRuns(ctx)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.pruneRuns(ctx)
			}
		}
	}()
}

func (s *Supervisor) pruneRuns(ctx context.Context) {
	s.mu.RLock()
	days := s.retentionDays
	maxPerTeam := s.maxRunsPerTeam
	s.mu.RUnlock()
	if days <= 0 && maxPerTeam <= 0 {
		return
	}
	var olderThan time.Time
	if days > 0 {
		olderThan = time.Now().UTC().AddDate(0, 0, -days)
	}
	deleted, err := s.hub.PruneAgentRuns(ctx, olderThan, maxPerTeam)
	if err != nil {
		log.Printf("[dispatcher] prune agent runs failed: %v", err)
		return
	}
	if deleted > 0 {
		log.Printf("[dispatcher] pruned %d expired agent runs", deleted)
	}
}

func (s *Supervisor) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	s.started = false
	cancel := s.cancelAll
	sub := s.sub
	for _, runCancel := range s.activeRuns {
		runCancel()
	}
	queues := make([]chan dispatchJob, 0, len(s.queues))
	for _, ch := range s.queues {
		queues = append(queues, ch)
	}
	s.queues = make(map[string]chan dispatchJob)
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sub != nil {
		s.hub.Broker().Unsubscribe(sub)
	}
	for _, ch := range queues {
		close(ch)
	}
	s.wg.Wait()
	if s.registry != nil {
		s.registry.Close()
	}
}

func (s *Supervisor) handleEvent(ctx context.Context, ev domain.Event) {
	switch ev.Type {
	case "message.created":
		msg, ok := decodeMessage(ev.Payload)
		if !ok {
			return
		}
		for _, d := range msg.Deliveries {
			if d.Status == domain.DeliveryPending && d.RecipientAgentID != "" {
				s.enqueue(ctx, ev.TeamID, d.RecipientAgentID, false)
			}
		}
	case "approval.updated":
		ap, ok := decodeApproval(ev.Payload)
		if !ok {
			return
		}
		if (ap.Status == domain.ApprovalApproved || ap.Status == domain.ApprovalRejected) && ap.TargetAgentID != "" {
			s.enqueue(ctx, ev.TeamID, ap.TargetAgentID, false)
		}
	case "delivery.acked", "delivery.requeued":
		var d domain.Delivery
		if b, err := json.Marshal(ev.Payload); err == nil {
			if json.Unmarshal(b, &d) == nil && d.RecipientAgentID != "" {
				s.enqueue(ctx, ev.TeamID, d.RecipientAgentID, false)
			}
		}
	}
}

func (s *Supervisor) TriggerAgent(ctx context.Context, actor domain.Actor, teamID, agentID string) error {
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if !actor.HasPermission(domain.PermAgentWake) {
		return fmt.Errorf("%w: missing permission %s", service.ErrForbidden, domain.PermAgentWake)
	}
	agent, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
	if err != nil {
		return err
	}
	if agent.RuntimeType == "" || agent.RuntimeType == domain.RuntimeExternal {
		return fmt.Errorf("%w: agent %s is configured as external runtime", service.ErrBadRequest, agent.Name)
	}
	s.mu.RLock()
	started := s.started
	s.mu.RUnlock()
	if !started {
		return fmt.Errorf("%w: local dispatcher is not running", service.ErrBadRequest)
	}
	s.enqueue(context.Background(), teamID, agent.ID, true)
	return nil
}

func (s *Supervisor) CancelRun(ctx context.Context, actor domain.Actor, teamID, runID string) error {
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		return err
	}
	if _, err := s.hub.Store().GetAgentRun(ctx, teamID, runID); err != nil {
		return err
	}
	s.mu.RLock()
	cancel, ok := s.activeRuns[runID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("%w: run %s is not currently active", service.ErrConflict, runID)
	}
	cancel()
	return nil
}

func (s *Supervisor) ReadRunLogs(ctx context.Context, actor domain.Actor, teamID, runID string) (string, error) {
	logs, _, err := s.ReadRunLogBundle(ctx, actor, teamID, runID)
	return logs, err
}

// ReadRunLogBundle returns both the human-readable raw log file and structured
// entries used by the timeline view. Legacy log files are parsed on the fly.
func (s *Supervisor) ReadRunLogBundle(ctx context.Context, actor domain.Actor, teamID, runID string) (string, []domain.RunLogChunk, error) {
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		return "", nil, err
	}
	run, err := s.hub.Store().GetAgentRun(ctx, teamID, runID)
	if err != nil {
		return "", nil, err
	}
	s.mu.RLock()
	activeBuf := s.activeRunLogs[runID]
	s.mu.RUnlock()
	if activeBuf != nil {
		entries := activeBuf.Snapshot()
		return formatRunLogEntries(entries), entries, nil
	}
	if run.LogPath == "" {
		return "", nil, nil
	}
	rawText, entries, err := readRunLogFile(run.LogPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, nil
		}
		return "", nil, err
	}
	for i := range entries {
		if entries[i].RunID == "" {
			entries[i].RunID = run.ID
		}
		if entries[i].AgentID == "" {
			entries[i].AgentID = run.AgentID
		}
		if entries[i].AgentName == "" {
			entries[i].AgentName = run.AgentName
		}
		// Legacy ACP logs did not mark streamed message chunks as deltas.
		// Mark them here so historical runs render as coherent replies.
		if run.RuntimeType == domain.RuntimeACP &&
			entries[i].Kind == domain.RunLogKindMessage &&
			entries[i].Stream == "stdout" &&
			!runLogMetaBool(entries[i].Meta, "delta") {
			if entries[i].Meta == nil {
				entries[i].Meta = map[string]any{}
			}
			entries[i].Meta["delta"] = true
		}
	}
	if run.Status == domain.RunStatusRunning {
		return rawText, entries, nil
	}
	compacted := compactRunLogEntries(entries)
	if strings.HasSuffix(run.LogPath, ".jsonl") || strings.HasSuffix(run.LogPath, ".jsonl.gz") {
		rawText = formatRunLogEntries(compacted)
	}
	return rawText, compacted, nil
}

func readRunLogEntries(logPath string, raw []byte) []domain.RunLogChunk {
	if entriesPath := runLogEntriesPath(logPath); entriesPath != "" {
		if data, err := os.ReadFile(entriesPath); err == nil && len(strings.TrimSpace(string(data))) > 0 {
			return parseStructuredRunLogEntries(string(data))
		}
	}
	return parseLegacyRunLogEntries(string(raw))
}

func (s *Supervisor) enqueue(parentCtx context.Context, teamID, agentID string, manual bool) {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	ch, exists := s.queues[agentID]
	if !exists {
		ch = make(chan dispatchJob, 16)
		s.queues[agentID] = ch
		s.wg.Add(1)
		go s.agentWorker(parentCtx, agentID, ch)
	}
	s.mu.Unlock()

	select {
	case ch <- dispatchJob{TeamID: teamID, AgentID: agentID, Manual: manual}:
	default:
		// Already queued; the worker will drain all pending inbox items anyway.
	}
}

func (s *Supervisor) agentWorker(ctx context.Context, agentID string, ch <-chan dispatchJob) {
	defer s.wg.Done()
	for job := range ch {
		if ctx.Err() != nil {
			return
		}
		s.drainAgentInbox(ctx, job)
	}
}

func (s *Supervisor) drainAgentInbox(ctx context.Context, job dispatchJob) {
	for {
		if ctx.Err() != nil {
			return
		}
		agent, err := s.hub.Store().GetAgent(ctx, job.TeamID, job.AgentID)
		if err != nil {
			return
		}
		if agent.RuntimeType == "" || agent.RuntimeType == domain.RuntimeExternal {
			return
		}
		if !job.Manual && !agent.AutoDispatch {
			return
		}

		adapter, err := s.registry.Get(agent.RuntimeType)
		if err != nil {
			log.Printf("[dispatcher] unsupported runtime %q for agent %s: %v", agent.RuntimeType, agent.Name, err)
			return
		}

		agentActor := domain.Actor{
			Type:   domain.ActorAgent,
			ID:     agent.ID,
			Name:   agent.Name,
			Role:   agent.Role,
			TeamID: agent.TeamID,
			Agent:  agent,
		}

		items, err := s.hub.PollInbox(ctx, agentActor, job.TeamID, agent.ID, 0, false, false, 1, true)
		if err != nil {
			log.Printf("[dispatcher] poll inbox failed for %s: %v", agent.Name, err)
			return
		}
		if len(items) == 0 {
			return
		}

		item := items[0]
		if !s.executeItem(ctx, agent, agentActor, adapter, item, job.Manual) {
			return
		}
		// Continue draining remaining pending deliveries for this agent.
		job.Manual = false
	}
}

func (s *Supervisor) executeItem(
	parentCtx context.Context,
	agent *domain.Agent,
	agentActor domain.Actor,
	adapter runtime.Adapter,
	item domain.InboxItem,
	manual bool,
) bool {
	channelType, runGroupID, runProject := domain.ResolveRunChannel(
		item.Message.GroupID,
		item.Message.Project,
		item.Message.SenderType,
		item.Message.TargetType,
	)

	runDMSessionID := ""
	runGroupSessionID := ""
	if channelType == domain.RunChannelDM {
		runDMSessionID = strings.TrimSpace(item.Message.DMSessionID)
	}
	if channelType == domain.RunChannelGroup {
		runGroupSessionID = strings.TrimSpace(item.Message.GroupSessionID)
	}

	// Loop guard: check hop_count against agent.MaxHops (manual wake explicitly overrides).
	maxHops := agent.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	if !manual {
		if hopCount := extractHopCount(item.Message.Metadata); hopCount >= maxHops {
			now := time.Now().UTC()
			run := &domain.AgentRun{
				ID:             "run_" + shortUUID(),
				TeamID:         agent.TeamID,
				AgentID:        agent.ID,
				AgentName:      agent.Name,
				DeliveryID:     item.Delivery.ID,
				MessageID:      item.Message.ID,
				ChannelType:    channelType,
				GroupID:        runGroupID,
				GroupSessionID: runGroupSessionID,
				DMSessionID:    runDMSessionID,
				Project:        runProject,
				RuntimeType:    agent.RuntimeType,
				Status:         domain.RunStatusFailed,
				WorkspaceDir:   agent.WorkingDir,
				ErrorMessage:   fmt.Sprintf("loop guard triggered: hop_count (%d) reached max_hops (%d); click Wake to override manually", hopCount, maxHops),
				StartedAt:      &now,
				FinishedAt:     &now,
				CreatedAt:      now,
			}
			_ = s.hub.Store().CreateAgentRun(context.Background(), run)
			s.hub.Broker().Publish(domain.Event{Type: "agent.run.finished", TeamID: agent.TeamID, Payload: run})
			return false
		}
	}

	now := time.Now().UTC()
	runID := "run_" + shortUUID()
	logPath := filepath.Join(s.logsDir, runID+".jsonl.gz")

	// DM sessions and group sessions each keep their own per-agent runtime
	// session ID and ACP pool slot; the public chatroom keeps the existing
	// shared agent.SessionID reuse/reset flow.
	effectiveSessionID := agent.SessionID
	sessionKey := ""
	var dmSess *domain.DMSession
	if channelType == domain.RunChannelDM && runDMSessionID != "" {
		sessionKey = "dm:" + runDMSessionID
		effectiveSessionID = ""
		if sess, err := s.hub.Store().GetDMSession(context.Background(), agent.TeamID, runDMSessionID); err == nil && sess != nil {
			dmSess = sess
			effectiveSessionID = sess.RuntimeSessionID
		}
	} else if channelType == domain.RunChannelGroup && runGroupSessionID != "" {
		sessionKey = "group:" + runGroupSessionID
		effectiveSessionID, _ = s.hub.Store().GetGroupSessionAgentRuntimeID(context.Background(), agent.TeamID, runGroupSessionID, agent.ID)
	}

	workspaceDir := agent.WorkingDir
	worktreeEnabled := agent.WorktreeEnabled
	worktreeKey := agent.Name
	if dmSess != nil {
		if strings.TrimSpace(dmSess.WorkingDir) != "" {
			workspaceDir = strings.TrimSpace(dmSess.WorkingDir)
		}
		if dmSess.WorktreeEnabled != nil {
			worktreeEnabled = *dmSess.WorktreeEnabled
		}
		if worktreeEnabled && (strings.TrimSpace(dmSess.WorkingDir) != "" || dmSess.WorktreeEnabled != nil) {
			worktreeKey = agent.Name + "-" + dmSess.ID
		}
	}

	// Optional Git Worktree isolation for parallel local agents or isolated DM sessions sharing a repo.
	var worktreeBranch string
	if worktreeEnabled && strings.TrimSpace(workspaceDir) != "" {
		wtPath, branch, err := runtime.EnsureWorktree(parentCtx, workspaceDir, worktreeKey)
		if err != nil {
			run := &domain.AgentRun{
				ID:             runID,
				TeamID:         agent.TeamID,
				AgentID:        agent.ID,
				AgentName:      agent.Name,
				DeliveryID:     item.Delivery.ID,
				MessageID:      item.Message.ID,
				ChannelType:    channelType,
				GroupID:        runGroupID,
				GroupSessionID: runGroupSessionID,
				DMSessionID:    runDMSessionID,
				Project:        runProject,
				RuntimeType:    agent.RuntimeType,
				Status:         domain.RunStatusFailed,
				WorkspaceDir:   workspaceDir,
				ErrorMessage:   fmt.Sprintf("worktree setup failed: %v", err),
				StartedAt:      &now,
				FinishedAt:     &now,
				CreatedAt:      now,
			}
			_ = s.hub.Store().CreateAgentRun(context.Background(), run)
			s.hub.Broker().Publish(domain.Event{Type: "agent.run.finished", TeamID: agent.TeamID, Payload: run})
			return false
		}
		workspaceDir = wtPath
		worktreeBranch = branch
	}

	run := &domain.AgentRun{
		ID:             runID,
		TeamID:         agent.TeamID,
		AgentID:        agent.ID,
		AgentName:      agent.Name,
		DeliveryID:     item.Delivery.ID,
		MessageID:      item.Message.ID,
		ChannelType:    channelType,
		GroupID:        runGroupID,
		GroupSessionID: runGroupSessionID,
		DMSessionID:    runDMSessionID,
		Project:        runProject,
		RuntimeType:    agent.RuntimeType,
		Status:         domain.RunStatusRunning,
		WorkspaceDir:   workspaceDir,
		LogPath:        logPath,
		SessionID:      effectiveSessionID,
		StartedAt:      &now,
		CreatedAt:      now,
	}
	if err := s.hub.Store().CreateAgentRun(context.Background(), run); err != nil {
		log.Printf("[dispatcher] create agent run failed: %v", err)
		return false
	}
	s.hub.Broker().Publish(domain.Event{
		Type:    "agent.run.started",
		TeamID:  agent.TeamID,
		Payload: run,
	})

	interactiveACP := false
	if channelType == domain.RunChannelDM && agent.RuntimeType == domain.RuntimeACP {
		if mode, _ := item.Message.Metadata["interaction_mode"].(string); mode == "acp_direct" {
			interactiveACP = true
		}
	}

	effectiveTimeout := s.runTimeout
	if interactiveACP && effectiveTimeout < 30*time.Minute {
		effectiveTimeout = 30 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(parentCtx, effectiveTimeout)
	logBuf := newRunLogBuffer()
	logBroadcaster := newRunLogBroadcaster(logBuf, defaultRunLogFlushInterval, func(entry domain.RunLogChunk) {
		s.hub.Broker().Publish(domain.Event{
			Type:    "agent.run.log",
			TeamID:  agent.TeamID,
			Payload: entry,
		})
	})
	s.mu.Lock()
	s.activeRuns[runID] = cancel
	s.activeRunLogs[runID] = logBuf
	s.mu.Unlock()
	defer func() {
		logBroadcaster.Close()
		cancel()
		s.mu.Lock()
		delete(s.activeRuns, runID)
		delete(s.activeRunLogs, runID)
		s.mu.Unlock()
	}()

	// Mark agent online in real-time presence while executing locally.
	s.hub.ConnectAgentStream(context.Background(), agentActor)
	defer s.hub.DisconnectAgentStream(agentActor, "local_run_finished")

	writeLog := func(chunk runtime.LogChunk) {
		kind := domain.NormalizeRunLogKind(chunk.Stream, chunk.Kind)
		entry := domain.RunLogChunk{
			RunID:     runID,
			AgentID:   agent.ID,
			AgentName: agent.Name,
			Stream:    chunk.Stream,
			Kind:      kind,
			Text:      chunk.Text,
			Meta:      chunk.Meta,
			Timestamp: chunk.Timestamp,
		}
		logBroadcaster.Emit(entry)
	}

	serverURL := s.ServerURL()
	mcpURL := s.MCPServerURL()

	var prompt string
	if interactiveACP {
		prompt = s.buildDirectACPPrompt(item)
	} else {
		prompt = s.buildPrompt(parentCtx, agent, agentActor, item)
	}
	dispatchMsg := fmt.Sprintf("Dispatching delivery %s (msg #%d: %s) via %s", item.Delivery.ID, item.Message.Seq, item.Message.Title, agent.RuntimeType)
	if worktreeBranch != "" {
		dispatchMsg += fmt.Sprintf(" [worktree=%s, branch=%s]", workspaceDir, worktreeBranch)
	}
	writeLog(runtime.LogChunk{
		Stream:    "system",
		Text:      dispatchMsg,
		Timestamp: time.Now().UTC(),
	})

	var onPermission runtime.ACPPermissionHandler
	if interactiveACP {
		onPermission = func(permCtx context.Context, p runtime.ACPPermissionPrompt) (runtime.ACPPermissionDecision, error) {
			return s.awaitInteractivePermission(permCtx, agent.TeamID, runID, agent.ID, runDMSessionID, p, writeLog)
		}
	}

	desiredACPMode := ""
	var onStateChange func(domain.ACPSessionState)
	if interactiveACP {
		if dmSess != nil && strings.TrimSpace(dmSess.ACPMode) != "" {
			desiredACPMode = strings.TrimSpace(dmSess.ACPMode)
		} else {
			desiredACPMode = s.preferredACPMode(context.Background(), agent.TeamID, agent.ID, runDMSessionID)
		}
		onStateChange = func(st domain.ACPSessionState) {
			if st.CurrentModeID != "" {
				s.persistACPMode(context.Background(), agent.TeamID, agent.ID, runDMSessionID, st.CurrentModeID)
			}
			s.hub.Broker().Publish(domain.Event{
				Type:   "agent.acp.state",
				TeamID: agent.TeamID,
				Payload: map[string]any{
					"agent_id":      agent.ID,
					"dm_session_id": runDMSessionID,
					"state":         st,
				},
			})
		}
	}

	req := runtime.RunRequest{
		RunID:         runID,
		Agent:         *agent,
		DeliveryID:    item.Delivery.ID,
		MessageID:     item.Message.ID,
		Prompt:        prompt,
		WorkspaceDir:  workspaceDir,
		ServerURL:     serverURL,
		MCPServerURL:  mcpURL,
		AgentToken:    agent.Token,
		SessionID:     effectiveSessionID,
		SessionKey:    sessionKey,
		ExtraArgs:     agent.ExtraArgs,
		EnvOverrides:  agent.EnvOverrides,
		Interactive:   interactiveACP,
		ACPMode:       desiredACPMode,
		OnPermission:  onPermission,
		OnStateChange: onStateChange,
	}

	onStart := func(pid int) {
		run.PID = pid
		_ = s.hub.Store().UpdateAgentRun(context.Background(), run)
	}

	// Chat dispatches always use the agent's configured runtime (ACP or the
	// headless CLI adapter). Interactive PTY terminals are manual-only and are
	// never reused for automatic deliveries.
	var res runtime.RunResult
	var runErr error
	res, runErr = adapter.Run(runCtx, req, onStart, writeLog)

	finishedAt := time.Now().UTC()
	run.PID = res.PID
	run.ExitCode = res.ExitCode
	run.FinishedAt = &finishedAt
	if res.SessionID != "" {
		run.SessionID = res.SessionID
		if channelType == domain.RunChannelDM && runDMSessionID != "" {
			if res.SessionID != effectiveSessionID {
				_ = s.hub.Store().UpdateDMSessionRuntimeSessionID(context.Background(), agent.TeamID, runDMSessionID, res.SessionID)
			}
		} else if channelType == domain.RunChannelGroup && runGroupSessionID != "" {
			if res.SessionID != effectiveSessionID {
				_ = s.hub.Store().UpsertGroupSessionAgentRuntimeID(context.Background(), agent.TeamID, runGroupID, runGroupSessionID, agent.ID, res.SessionID)
			}
		} else if res.SessionID != agent.SessionID {
			_ = s.hub.Store().UpdateAgentSessionID(context.Background(), agent.TeamID, agent.ID, res.SessionID)
		}
	}
	if res.FinalOutput != "" {
		run.Summary = truncateString(res.FinalOutput, 600)
	}

	switch {
	case runErr == nil:
		run.Status = domain.RunStatusSucceeded
		writeLog(runtime.LogChunk{
			Stream:    "system",
			Text:      fmt.Sprintf("Process exited cleanly (code=%d)", res.ExitCode),
			Timestamp: finishedAt,
		})
	case errors.Is(runErr, context.Canceled):
		run.Status = domain.RunStatusCanceled
		run.ErrorMessage = "run canceled"
		writeLog(runtime.LogChunk{
			Stream:    "system",
			Text:      "Run canceled by user or shutdown",
			Timestamp: finishedAt,
		})
	case errors.Is(runErr, context.DeadlineExceeded):
		run.Status = domain.RunStatusFailed
		run.ErrorMessage = fmt.Sprintf("run timed out after %s", effectiveTimeout)
		writeLog(runtime.LogChunk{
			Stream:    "system",
			Text:      run.ErrorMessage,
			Timestamp: finishedAt,
		})
	default:
		run.Status = domain.RunStatusFailed
		run.ErrorMessage = runErr.Error()
		writeLog(runtime.LogChunk{
			Stream:    "stderr",
			Text:      "Execution error: " + runErr.Error(),
			Timestamp: finishedAt,
		})
	}

	// In direct interactive ACP chat mode, the user reads the live ACP event
	// stream directly instead of waiting for MCP ack_message/send_message calls.
	// Auto-ack the delivery (bypassing strictFIFO) so it never stalls or stays pending.
	if interactiveACP && item.Delivery.ID != "" {
		if _, ackErr := s.hub.ForceAckDelivery(context.Background(), agentActor, agent.TeamID, item.Delivery.ID, "completed via interactive ACP chat"); ackErr != nil {
			log.Printf("[dispatcher] auto-ack interactive ACP delivery %s failed: %v", item.Delivery.ID, ackErr)
		}
	}

	logBroadcaster.Close()
	if gzPath, err := writeCompactedRunLogFile(logPath, logBuf.Snapshot()); err == nil && gzPath != "" {
		run.LogPath = gzPath
	} else if err != nil {
		log.Printf("[dispatcher] write run log failed for %s: %v", runID, err)
	}

	_ = s.hub.Store().UpdateAgentRun(context.Background(), run)
	s.hub.Broker().Publish(domain.Event{
		Type:    "agent.run.finished",
		TeamID:  agent.TeamID,
		Payload: run,
	})

	return run.Status == domain.RunStatusSucceeded
}

func (s *Supervisor) awaitInteractivePermission(
	ctx context.Context,
	teamID, runID, agentID, dmSessionID string,
	prompt runtime.ACPPermissionPrompt,
	writeLog func(runtime.LogChunk),
) (runtime.ACPPermissionDecision, error) {
	permID := "perm_" + shortUUID()
	now := time.Now().UTC()
	req := domain.ACPPermissionRequest{
		ID:          permID,
		TeamID:      teamID,
		RunID:       runID,
		AgentID:     agentID,
		DMSessionID: dmSessionID,
		ToolCallID:  prompt.ToolCallID,
		Title:       prompt.Title,
		ToolKind:    prompt.ToolKind,
		Command:     prompt.Command,
		Locations:   prompt.Locations,
		Diffs:       prompt.Diffs,
		RawInput:    prompt.RawInput,
		Options:     prompt.Options,
		Status:      domain.ACPPermissionStatusPending,
		CreatedAt:   now,
	}

	pending := &pendingACPPermission{
		req:    req,
		respCh: make(chan runtime.ACPPermissionDecision, 1),
	}
	s.mu.Lock()
	s.pendingPerms[permID] = pending
	s.mu.Unlock()

	emitPermissionChunk := func(cur domain.ACPPermissionRequest) {
		meta := map[string]any{
			"permission_id":      cur.ID,
			"tool_call_id":       cur.ToolCallID,
			"title":              cur.Title,
			"tool_kind":          cur.ToolKind,
			"command":            cur.Command,
			"locations":          cur.Locations,
			"diffs":              cur.Diffs,
			"raw_input":          cur.RawInput,
			"options":            cur.Options,
			"status":             cur.Status,
			"outcome":            cur.Outcome,
			"selected_option_id": cur.SelectedOptionID,
			"selected_label":     cur.SelectedLabel,
		}
		writeLog(runtime.LogChunk{
			Stream:    "stdout",
			Kind:      domain.RunLogKindPermission,
			Text:      cur.Title,
			Meta:      meta,
			Timestamp: time.Now().UTC(),
		})
	}

	emitPermissionChunk(req)
	s.hub.Broker().Publish(domain.Event{
		Type:    "agent.permission.requested",
		TeamID:  teamID,
		Payload: req,
	})

	defer func() {
		s.mu.Lock()
		delete(s.pendingPerms, permID)
		s.mu.Unlock()
	}()

	select {
	case decision := <-pending.respCh:
		s.mu.RLock()
		resolvedReq := pending.req
		s.mu.RUnlock()
		emitPermissionChunk(resolvedReq)
		s.hub.Broker().Publish(domain.Event{
			Type:    "agent.permission.resolved",
			TeamID:  teamID,
			Payload: resolvedReq,
		})
		return decision, nil
	case <-ctx.Done():
		s.mu.Lock()
		pending.resolved = true
		pending.req.Status = domain.ACPPermissionStatusCanceled
		pending.req.Outcome = "cancelled"
		canceledReq := pending.req
		s.mu.Unlock()
		emitPermissionChunk(canceledReq)
		s.hub.Broker().Publish(domain.Event{
			Type:    "agent.permission.resolved",
			TeamID:  teamID,
			Payload: canceledReq,
		})
		return runtime.ACPPermissionDecision{Outcome: "cancelled"}, ctx.Err()
	}
}

func (s *Supervisor) ListPendingPermissions(teamID, agentID, dmSessionID, runID string) []domain.ACPPermissionRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.ACPPermissionRequest, 0, len(s.pendingPerms))
	for _, p := range s.pendingPerms {
		if p.resolved || p.req.TeamID != teamID {
			continue
		}
		if agentID != "" && p.req.AgentID != agentID {
			continue
		}
		if dmSessionID != "" && p.req.DMSessionID != dmSessionID {
			continue
		}
		if runID != "" && p.req.RunID != runID {
			continue
		}
		out = append(out, p.req)
	}
	return out
}

func (s *Supervisor) RespondPermission(teamID, permissionID, outcome, optionID string) (*domain.ACPPermissionRequest, error) {
	outcome = strings.TrimSpace(outcome)
	optionID = strings.TrimSpace(optionID)
	if outcome == "" {
		if optionID != "" {
			outcome = "selected"
		} else {
			outcome = "cancelled"
		}
	}
	if outcome != "selected" && outcome != "cancelled" {
		return nil, fmt.Errorf("%w: outcome must be selected or cancelled", service.ErrBadRequest)
	}

	s.mu.Lock()
	pending, ok := s.pendingPerms[permissionID]
	if !ok || pending.req.TeamID != teamID {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: pending permission %q not found", service.ErrNotFound, permissionID)
	}
	if pending.resolved {
		reqCopy := pending.req
		s.mu.Unlock()
		return &reqCopy, nil
	}

	selectedLabel := ""
	if outcome == "selected" {
		if optionID == "" {
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: option_id is required when outcome=selected", service.ErrBadRequest)
		}
		found := false
		for _, opt := range pending.req.Options {
			if opt.OptionID == optionID {
				found = true
				selectedLabel = opt.Name
				break
			}
		}
		if !found && len(pending.req.Options) > 0 {
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: unknown option_id %q", service.ErrBadRequest, optionID)
		}
	}

	pending.resolved = true
	if outcome == "selected" {
		pending.req.Status = domain.ACPPermissionStatusResolved
	} else {
		pending.req.Status = domain.ACPPermissionStatusCanceled
	}
	pending.req.Outcome = outcome
	pending.req.SelectedOptionID = optionID
	pending.req.SelectedLabel = selectedLabel
	reqCopy := pending.req
	s.mu.Unlock()

	select {
	case pending.respCh <- runtime.ACPPermissionDecision{Outcome: outcome, OptionID: optionID}:
	default:
	}
	return &reqCopy, nil
}

func (s *Supervisor) acpModeSettingKey(teamID, agentID string) string {
	return "acp_mode:" + strings.TrimSpace(teamID) + ":" + strings.TrimSpace(agentID)
}

func (s *Supervisor) preferredACPMode(ctx context.Context, teamID, agentID, dmSessionID string) string {
	if dmSessionID = strings.TrimSpace(dmSessionID); dmSessionID != "" {
		if sess, err := s.hub.Store().GetDMSession(ctx, teamID, dmSessionID); err == nil && sess != nil {
			if m := strings.TrimSpace(sess.ACPMode); m != "" {
				return m
			}
		}
	}
	if val, err := s.hub.Store().GetSetting(ctx, s.acpModeSettingKey(teamID, agentID)); err == nil {
		return strings.TrimSpace(val)
	}
	return ""
}

func (s *Supervisor) persistACPMode(ctx context.Context, teamID, agentID, dmSessionID, modeID string) {
	modeID = strings.TrimSpace(modeID)
	if dmSessionID = strings.TrimSpace(dmSessionID); dmSessionID != "" {
		_ = s.hub.Store().UpdateDMSessionACPMode(ctx, teamID, dmSessionID, modeID)
		return
	}
	_ = s.hub.Store().SetSetting(ctx, s.acpModeSettingKey(teamID, agentID), modeID)
}

func (s *Supervisor) GetACPSessionState(ctx context.Context, actor domain.Actor, teamID, agentID, dmSessionID string) (domain.ACPSessionState, error) {
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		return domain.ACPSessionState{}, err
	}
	agent, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
	if err != nil {
		return domain.ACPSessionState{}, err
	}
	sessionKey := ""
	if strings.TrimSpace(dmSessionID) != "" {
		sessionKey = "dm:" + strings.TrimSpace(dmSessionID)
	}
	preferred := s.preferredACPMode(ctx, teamID, agentID, dmSessionID)
	if adapter, err := s.registry.Get(domain.RuntimeACP); err == nil {
		if acpAdapter, ok := adapter.(*runtime.ACPAdapter); ok {
			return acpAdapter.GetSessionState(*agent, sessionKey, preferred), nil
		}
	}
	return runtime.DefaultACPSessionState(*agent, preferred), nil
}

func (s *Supervisor) SetACPSessionMode(ctx context.Context, actor domain.Actor, teamID, agentID, dmSessionID, modeID string) (domain.ACPSessionState, error) {
	if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
		return domain.ACPSessionState{}, err
	}
	if !actor.IsHuman() {
		return domain.ACPSessionState{}, fmt.Errorf("%w: only human commander can change ACP mode", service.ErrForbidden)
	}
	modeID = strings.TrimSpace(modeID)
	if modeID == "" {
		return domain.ACPSessionState{}, fmt.Errorf("%w: mode_id is required", service.ErrBadRequest)
	}
	agent, err := s.hub.Store().GetAgent(ctx, teamID, agentID)
	if err != nil {
		return domain.ACPSessionState{}, err
	}
	sessionKey := ""
	if strings.TrimSpace(dmSessionID) != "" {
		sessionKey = "dm:" + strings.TrimSpace(dmSessionID)
	}
	adapter, err := s.registry.Get(domain.RuntimeACP)
	if err != nil {
		return domain.ACPSessionState{}, fmt.Errorf("%w: ACP runtime is not available", service.ErrBadRequest)
	}
	acpAdapter, ok := adapter.(*runtime.ACPAdapter)
	if !ok {
		return domain.ACPSessionState{}, fmt.Errorf("%w: ACP runtime adapter mismatch", service.ErrBadRequest)
	}
	_, state, err := acpAdapter.SetSessionMode(ctx, *agent, sessionKey, modeID)
	if err != nil {
		return domain.ACPSessionState{}, fmt.Errorf("%w: %v", service.ErrBadRequest, err)
	}
	s.persistACPMode(ctx, teamID, agentID, dmSessionID, modeID)
	s.hub.Broker().Publish(domain.Event{
		Type:   "agent.acp.state",
		TeamID: teamID,
		Payload: map[string]any{
			"agent_id":      agent.ID,
			"dm_session_id": strings.TrimSpace(dmSessionID),
			"state":         state,
		},
	})
	return state, nil
}

func (s *Supervisor) buildDirectACPPrompt(item domain.InboxItem) string {
	var b strings.Builder
	if strings.TrimSpace(item.Message.Title) != "" {
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(item.Message.Title))
	}
	b.WriteString(strings.TrimSpace(item.Message.Body))
	if len(item.Message.Files) > 0 {
		b.WriteString("\n\nAttached files:\n")
		for _, f := range item.Message.Files {
			fmt.Fprintf(&b, "- %s (id: `%s`, %d bytes)\n", f.Name, f.ID, f.SizeBytes)
		}
	}
	return b.String()
}

func (s *Supervisor) buildPrompt(ctx context.Context, agent *domain.Agent, agentActor domain.Actor, item domain.InboxItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are **%s** (role: %s) in an Arbor multi-agent workspace.\n", agent.Name, agent.Role)
	fmt.Fprintf(&b, "You have received a new collaboration delivery:\n\n")
	fmt.Fprintf(&b, "- Delivery ID: `%s`\n", item.Delivery.ID)
	fmt.Fprintf(&b, "- Message ID: `%s` (seq #%d)\n", item.Message.ID, item.Message.Seq)
	fmt.Fprintf(&b, "- From: %s (%s)\n", item.Message.SenderName, item.Message.SenderType)
	fmt.Fprintf(&b, "- Kind: %s\n", item.Message.Kind)
	if item.Message.Project != "" {
		projectLabel := item.Message.Project
		if project, err := s.hub.Store().GetProjectByKey(context.Background(), item.Message.TeamID, item.Message.Project); err == nil && project != nil {
			projectLabel = fmt.Sprintf("%s (key: `%s`)", project.Name, project.Key)
		}
		fmt.Fprintf(&b, "- Project: %s\n", projectLabel)
	}
	if item.Message.GroupID != "" {
		groupLabel := item.Message.GroupID
		if group, err := s.hub.Store().GetChatGroup(context.Background(), item.Message.TeamID, item.Message.GroupID); err == nil && group != nil {
			groupLabel = fmt.Sprintf("%s (id: `%s`)", group.Name, group.ID)
		}
		fmt.Fprintf(&b, "- Chat Group: %s\n", groupLabel)
	}
	if item.Message.Title != "" {
		fmt.Fprintf(&b, "- Title: %s\n", item.Message.Title)
	}

	referenced := s.referencedPromptMessages(ctx, agentActor, item.Message)
	recent := s.recentPromptMessages(ctx, agentActor, item.Message, referenced)
	writePromptContext(&b, "Recent Conversation Context", recent, promptRecentContextMaxRunes,
		"Background from the same conversation, oldest first. Do not treat these as separate tasks or acknowledge them.")
	writePromptContext(&b, "Referenced Message Context", referenced, promptReferencedContextMaxRunes,
		"Quoted message ancestry, oldest first. This is background for the current delivery only.")

	fmt.Fprintf(&b, "\n### Message Body\n%s\n", item.Message.Body)

	if len(item.Message.Files) > 0 {
		b.WriteString("\n### Attached Files\n")
		for _, f := range item.Message.Files {
			fmt.Fprintf(&b, "- %s (id: `%s`, %d bytes)\n", f.Name, f.ID, f.SizeBytes)
		}
	}

	b.WriteString("\n### Collaboration Instructions\n")
	b.WriteString("1. Complete the requested work in your workspace.\n")
	fmt.Fprintf(&b, "2. Use your Arbor MCP tools to collaborate (e.g. `send_message`, `upload_file`, `submit_feedback`) and call `ack_message` with `delivery_id: %q` once done.\n", item.Delivery.ID)
	b.WriteString("3. Replies inherit the message's project automatically. To collaborate in a different project, pass its key to `send_message`; this requires the `project.cross` permission.\n")
	b.WriteString("4. For team/group replies, use `delivery_policy: \"mentioned\"` with `mention_agent_ids` for agents who must act, `delivery_policy: \"none\"` for status updates that need no agent action, and `delivery_policy: \"all\"` only when every member must act.\n")
	if item.Message.GroupID != "" {
		if item.Message.GroupSessionID != "" {
			fmt.Fprintf(&b, "5. To reply inside this group session, call `send_message` with `group_id: %q`, `group_session_id: %q`, and `parent_id: %q`.\n", item.Message.GroupID, item.Message.GroupSessionID, item.Message.ID)
		} else {
			fmt.Fprintf(&b, "5. To reply inside this group conversation, call `send_message` with `group_id: %q` and `parent_id: %q`.\n", item.Message.GroupID, item.Message.ID)
		}
	} else if item.Message.SenderType == domain.ActorHuman && item.Message.TargetType == domain.TargetAgent {
		if item.Message.DMSessionID != "" {
			fmt.Fprintf(&b, "5. To reply privately inside this direct message session, call `send_message` with `target_type: \"human\"`, `parent_id: %q`, and `dm_session_id: %q`.\n", item.Message.ID, item.Message.DMSessionID)
		} else {
			fmt.Fprintf(&b, "5. To reply privately to the Human Commander, call `send_message` with `target_type: \"human\"` and `parent_id: %q`.\n", item.Message.ID)
		}
	} else if item.Message.TargetType == domain.TargetTeam || item.Message.TargetType == domain.TargetRole {
		fmt.Fprintf(&b, "5. This delivery came from the public chatroom. To post your result back there, call `send_message` with `target_type: \"team\"`, `parent_id: %q`, and `delivery_policy: \"none\"` when only the human needs the result. Use `target_type=human` only for an intentionally private reply.\n", item.Message.ID)
	}
	return b.String()
}

const (
	promptRecentMessageLimit        = 6
	promptReferenceDepthLimit       = 4
	promptHistoryFetchLimit         = 30
	promptRecentContextMaxRunes     = 4500
	promptReferencedContextMaxRunes = 2500
)

func (s *Supervisor) referencedPromptMessages(ctx context.Context, actor domain.Actor, current domain.Message) []domain.Message {
	seen := map[string]struct{}{current.ID: {}}
	out := make([]domain.Message, 0, promptReferenceDepthLimit)
	parentID := strings.TrimSpace(current.ParentID)
	for parentID != "" && len(out) < promptReferenceDepthLimit {
		if _, ok := seen[parentID]; ok {
			break
		}
		parent, err := s.hub.GetMessage(ctx, actor, current.TeamID, parentID)
		if err != nil || parent == nil {
			break
		}
		if !samePromptConversation(*parent, current, actor.ID) {
			// Quoted ancestry must stay in the delivery's own chat source.
			break
		}
		seen[parent.ID] = struct{}{}
		out = append(out, *parent)
		parentID = strings.TrimSpace(parent.ParentID)
	}
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out
}

func (s *Supervisor) recentPromptMessages(ctx context.Context, actor domain.Actor, current domain.Message, referenced []domain.Message) []domain.Message {
	messages, err := s.hub.ListMessages(ctx, actor, current.TeamID, service.ListMessagesInput{
		GroupID:        current.GroupID,
		GroupSessionID: current.GroupSessionID,
		DMSessionID:    current.DMSessionID,
		GeneralOnly:    current.GroupID == "",
		Project:        current.Project,
		BeforeSeq:      current.Seq,
		Limit:          promptHistoryFetchLimit,
	})
	if err != nil {
		return nil
	}
	excluded := make(map[string]struct{}, len(referenced)+1)
	excluded[current.ID] = struct{}{}
	for _, message := range referenced {
		excluded[message.ID] = struct{}{}
	}
	// ListMessages with before_seq returns newest first. Select the latest few
	// eligible messages, then restore chronological order for the model.
	out := make([]domain.Message, 0, promptRecentMessageLimit)
	for _, message := range messages {
		if _, ok := excluded[message.ID]; ok {
			continue
		}
		if !samePromptConversation(message, current, actor.ID) {
			continue
		}
		out = append(out, message)
		if len(out) == promptRecentMessageLimit {
			break
		}
	}
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out
}

func samePromptConversation(candidate, current domain.Message, agentID string) bool {
	if candidate.GroupID != "" || current.GroupID != "" {
		if candidate.GroupID == "" || candidate.GroupID != current.GroupID || candidate.Project != current.Project {
			return false
		}
		if current.GroupSessionID != "" || candidate.GroupSessionID != "" {
			return candidate.GroupSessionID == current.GroupSessionID
		}
		return true
	}
	if candidate.Project != current.Project {
		return false
	}
	if current.TargetType == domain.TargetAgent {
		if current.DMSessionID != "" || candidate.DMSessionID != "" {
			if candidate.DMSessionID != current.DMSessionID {
				return false
			}
		}
		return directPromptMessageBetween(candidate, current.SenderType, current.SenderID, agentID)
	}
	// Chatroom history contains public project messages only. Even when an
	// agent can see one of its own DMs, it must not leak into a public task.
	if candidate.TargetType == domain.TargetAgent || candidate.TargetType == domain.TargetHuman {
		return false
	}
	return candidate.TargetType == domain.TargetTeam ||
		candidate.TargetType == domain.TargetRole ||
		candidate.SenderType == domain.ActorSystem
}

func directPromptMessageBetween(candidate domain.Message, otherType, otherID, agentID string) bool {
	if candidate.SenderType == otherType && candidate.SenderID == otherID &&
		candidate.TargetType == domain.TargetAgent && messageTargetsAgent(candidate, agentID) {
		return true
	}
	if candidate.SenderType != domain.ActorAgent || candidate.SenderID != agentID {
		return false
	}
	if otherType == domain.ActorHuman {
		return candidate.TargetType == domain.TargetHuman
	}
	return otherType == domain.ActorAgent && candidate.TargetType == domain.TargetAgent && messageTargetsAgent(candidate, otherID)
}

func messageTargetsAgent(message domain.Message, agentID string) bool {
	for _, targetID := range message.TargetAgentIDs {
		if targetID == agentID {
			return true
		}
	}
	return false
}

func writePromptContext(b *strings.Builder, heading string, messages []domain.Message, maxRunes int, instruction string) {
	if len(messages) == 0 {
		return
	}
	var content strings.Builder
	for i, message := range messages {
		if i > 0 {
			content.WriteString("\n\n")
		}
		fmt.Fprintf(&content, "[seq #%d] %s (%s)", message.Seq, message.SenderName, message.SenderType)
		if title := strings.TrimSpace(message.Title); title != "" {
			fmt.Fprintf(&content, " | %s", title)
		}
		if body := strings.TrimSpace(message.Body); body != "" {
			content.WriteString("\n")
			content.WriteString(body)
		}
		if len(message.Files) > 0 {
			names := make([]string, 0, len(message.Files))
			for _, file := range message.Files {
				names = append(names, file.Name)
			}
			fmt.Fprintf(&content, "\nAttachments: %s", strings.Join(names, ", "))
		}
	}
	fmt.Fprintf(b, "\n### %s\n%s\n%s\n", heading, instruction, clipPromptText(content.String(), maxRunes))
}

func clipPromptText(value string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	const marker = "\n…[truncated]…\n"
	markerRunes := []rune(marker)
	if maxRunes <= len(markerRunes)+2 {
		return string(runes[:maxRunes])
	}
	head := (maxRunes - len(markerRunes)) / 2
	tail := maxRunes - len(markerRunes) - head
	return string(runes[:head]) + marker + string(runes[len(runes)-tail:])
}

func extractHopCount(meta map[string]any) int {
	if meta == nil {
		return 0
	}
	v, ok := meta["hop_count"]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func decodeMessage(payload any) (*domain.Message, bool) {
	switch m := payload.(type) {
	case *domain.Message:
		return m, m != nil
	case domain.Message:
		return &m, true
	default:
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, false
		}
		var out domain.Message
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, false
		}
		return &out, true
	}
}

func decodeApproval(payload any) (*domain.Approval, bool) {
	switch a := payload.(type) {
	case *domain.Approval:
		return a, a != nil
	case domain.Approval:
		return &a, true
	default:
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, false
		}
		var out domain.Approval
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, false
		}
		return &out, true
	}
}

func truncateString(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func shortUUID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}
