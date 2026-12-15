package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/arbor/backend/internal/api"
	"github.com/songsong/arbor/backend/internal/broker"
	arbormcp "github.com/songsong/arbor/backend/internal/mcp"
	"github.com/songsong/arbor/backend/internal/service"
	"github.com/songsong/arbor/backend/internal/store"
)

func setupGinTestServer(t *testing.T) (*httptest.Server, func()) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open("sqlite", filepath.Join(dir, "gin_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	br := broker.New("", 30*time.Second)
	hub, err := service.NewHub(st, br, filepath.Join(dir, "files"), 5*time.Minute)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}
	srv := api.NewServer(hub, "test-admin", "")
	ts := httptest.NewServer(srv.Handler())
	return ts, func() {
		ts.Close()
		srv.Close()
		br.Close()
		_ = st.Close()
	}
}

func doReq(t *testing.T, method, url, token string, body any) *http.Response {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func TestGinRoutesAuthAndMCP(t *testing.T) {
	ts, cleanup := setupGinTestServer(t)
	defer cleanup()

	// 1. Public health endpoint
	resp := doReq(t, http.MethodGet, ts.URL+"/api/v1/health", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on health, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 2. Unauthenticated rejected with 401
	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/teams", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 3. Create team & agent via Gin JSON binding
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/teams", "test-admin", map[string]any{"name": "GinTeam"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating team, got %d", resp.StatusCode)
	}
	var team struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&team)
	_ = resp.Body.Close()

	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/agents", "test-admin", map[string]any{
		"name":          "gin-agent",
		"role":          "developer",
		"approval_mode": "auto",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating agent, got %d", resp.StatusCode)
	}
	var agent struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&agent)
	_ = resp.Body.Close()

	// 4. Upload, search, and delete file via Gin
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/files", agent.Token, map[string]any{
		"name":    "gin-spec.md",
		"content": "# Gin Router",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 uploading file, got %d", resp.StatusCode)
	}
	var uploaded struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&uploaded)
	_ = resp.Body.Close()

	resp = doReq(t, http.MethodDelete, ts.URL+"/api/v1/teams/"+team.ID+"/files/"+uploaded.ID, agent.Token, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 deleting file, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 5. Official MCP Streamable HTTP endpoint mounted on Gin /mcp
	mcpPayload := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"gin-test","version":"1.0"}}}`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewBufferString(mcpPayload))
	req.Header.Set("Authorization", "Bearer "+agent.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	mcpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("mcp request: %v", err)
	}
	defer mcpResp.Body.Close()
	if mcpResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /mcp initialize, got %d", mcpResp.StatusCode)
	}
	if mcpResp.Header.Get("Mcp-Session-Id") == "" {
		t.Fatalf("expected Mcp-Session-Id header from Gin-mounted StreamableHTTPHandler")
	}
}

type tokenRT struct {
	token string
	base  http.RoundTripper
}

func (r tokenRT) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+r.token)
	return r.base.RoundTrip(clone)
}

func TestMCPNativeSSEPushAndResourceSubscription(t *testing.T) {
	ts, cleanup := setupGinTestServer(t)
	defer cleanup()

	// Create team + 2 agents: receiver (auto) & gated (require_approval).
	resp := doReq(t, http.MethodPost, ts.URL+"/api/v1/teams", "test-admin", map[string]any{"name": "PushTeam"})
	var team struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&team)
	_ = resp.Body.Close()

	createAgent := func(name, role, mode string) (string, string) {
		r := doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/agents", "test-admin", map[string]any{
			"name":           name,
			"role":           role,
			"approval_mode":  mode,
			"approver_scope": "any_member",
		})
		var a struct {
			ID    string `json:"id"`
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&a)
		_ = r.Body.Close()
		return a.ID, a.Token
	}

	_, senderTok := createAgent("sender-agent", "lead", "auto")
	_, recvTok := createAgent("recv-agent", "developer", "auto")
	_, gatedTok := createAgent("gated-agent", "developer", "require_approval")

	// Connect recv-agent over official StreamableClientTransport (with Standalone SSE enabled!).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	recvNotifs := make(chan string, 16)
	recvClient := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "acode-recv", Version: "1.0"}, &sdkmcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *sdkmcp.ResourceUpdatedNotificationRequest) {
			if req != nil && req.Params != nil {
				recvNotifs <- req.Params.URI
			}
		},
	})
	recvSession, err := recvClient.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: tokenRT{token: recvTok, base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("recv client connect: %v", err)
	}
	defer recvSession.Close()

	// Checklist 1: capabilities.resources.subscribe === true
	initRes := recvSession.InitializeResult()
	if initRes == nil || initRes.Capabilities == nil || initRes.Capabilities.Resources == nil || !initRes.Capabilities.Resources.Subscribe {
		t.Fatalf("expected capabilities.resources.subscribe == true, got %+v", initRes)
	}

	// Checklist 2: resources/list exposes arbor://inbox/pending & arbor://approvals/pending
	resList, err := recvSession.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	foundURIs := map[string]bool{}
	for _, r := range resList.Resources {
		foundURIs[r.URI] = true
	}
	if !foundURIs[arbormcp.ResourceInboxPending] || !foundURIs[arbormcp.ResourceApprovalsPending] {
		t.Fatalf("expected both arbor resources in list, got %+v", foundURIs)
	}

	// Subscribe to BOTH resources over Streamable HTTP SSE!
	if err := recvSession.Subscribe(ctx, &sdkmcp.SubscribeParams{URI: arbormcp.ResourceInboxPending}); err != nil {
		t.Fatalf("subscribe inbox: %v", err)
	}
	if err := recvSession.Subscribe(ctx, &sdkmcp.SubscribeParams{URI: arbormcp.ResourceApprovalsPending}); err != nil {
		t.Fatalf("subscribe approvals: %v", err)
	}

	// Allow standalone SSE GET stream a brief moment to attach.
	time.Sleep(100 * time.Millisecond)

	waitURI := func(want string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case got := <-recvNotifs:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for notifications/resources/updated uri=%s", want)
			}
		}
	}

	// Checklist 3 & 5: send_message to recv-agent -> SSE push arbor://inbox/pending within <1s!
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/messages", senderTok, map[string]any{
		"target_type":      "agent",
		"target_agent_ids": []string{"recv-agent"},
		"kind":             "task",
		"title":            "Realtime SSE Push Test",
		"body":             "Should trigger notifications/resources/updated immediately",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send message failed: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	waitURI(arbormcp.ResourceInboxPending)

	// Checklist 4: resources/read returns matching pending inbox JSON (peek mode, count=1)
	readInbox, err := recvSession.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: arbormcp.ResourceInboxPending})
	if err != nil || len(readInbox.Contents) != 1 {
		t.Fatalf("read inbox resource failed: err=%v res=%+v", err, readInbox)
	}
	if !strings.Contains(readInbox.Contents[0].Text, "Realtime SSE Push Test") {
		t.Fatalf("expected inbox resource text to contain message title, got %s", readInbox.Contents[0].Text)
	}

	// Send message to gated-agent (require_approval) -> SSE push arbor://approvals/pending!
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/messages", senderTok, map[string]any{
		"target_type":      "agent",
		"target_agent_ids": []string{"gated-agent"},
		"kind":             "handoff",
		"title":            "Needs Approval Push Test",
		"body":             "Triggers approval notification",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send gated message failed: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	waitURI(arbormcp.ResourceApprovalsPending)

	readApps, err := recvSession.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: arbormcp.ResourceApprovalsPending})
	if err != nil || len(readApps.Contents) != 1 || !strings.Contains(readApps.Contents[0].Text, "Needs Approval Push Test") {
		t.Fatalf("unexpected approvals resource read: err=%v res=%+v", err, readApps)
	}

	// Checklist 6: Stale / expired Mcp-Session-Id returns HTTP 404 + "session not found" on BOTH POST and GET!
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		var body io.Reader
		if method == http.MethodPost {
			body = bytes.NewBufferString(`{"jsonrpc":"2.0","id":99,"method":"tools/list"}`)
		}
		req, _ := http.NewRequest(method, ts.URL+"/mcp", body)
		req.Header.Set("Authorization", "Bearer "+gatedTok)
		req.Header.Set("Mcp-Session-Id", "EXPIRED_SESSION_AFTER_RESTART_123")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("stale session %s failed: %v", method, err)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected HTTP 404 for stale session on %s /mcp, got %d (%s)", method, r.StatusCode, string(raw))
		}
		if !strings.Contains(strings.ToLower(string(raw)), "session not found") {
			t.Fatalf("expected 'session not found' body on %s /mcp, got %q", method, string(raw))
		}
	}
}

func TestMCPStateless20260728SubscriptionsListenAndPresence(t *testing.T) {
	ts, cleanup := setupGinTestServer(t)
	defer cleanup()

	// Create team + sender + stateless-agent
	resp := doReq(t, http.MethodPost, ts.URL+"/api/v1/teams", "test-admin", map[string]any{
		"name": "mcp-stateless-team",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create team failed: %d", resp.StatusCode)
	}
	var team struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&team)
	_ = resp.Body.Close()

	createAgent := func(name, role string) string {
		r := doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/agents", "test-admin", map[string]any{
			"name":           name,
			"role":           role,
			"approval_mode":  "auto",
			"approver_scope": "any_member",
		})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create agent %s failed: %d", name, r.StatusCode)
		}
		var out struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Token
	}

	senderTok := createAgent("sender-agent", "lead")
	statelessTok := createAgent("stateless-agent", "developer")

	checkOnline := func(agentName string) bool {
		r := doReq(t, http.MethodGet, ts.URL+"/api/v1/teams/"+team.ID+"/agents", "test-admin", nil)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("list agents failed: %d", r.StatusCode)
		}
		var out struct {
			Agents []struct {
				Name   string `json:"name"`
				Online bool   `json:"online"`
			} `json:"agents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		for _, a := range out.Agents {
			if a.Name == agentName {
				return a.Online
			}
		}
		t.Fatalf("agent %s not found", agentName)
		return false
	}

	// 1. GET /mcp/stateless MUST return 405 Method Not Allowed (confirming stateless mode).
	getReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/mcp/stateless", nil)
	getReq.Header.Set("Authorization", "Bearer "+statelessTok)
	getReq.Header.Set("Accept", "text/event-stream")
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatalf("GET /mcp/stateless failed: %v", err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /mcp/stateless, got %d", getResp.StatusCode)
	}

	// 2. Open MCP 2026-07-28 POST /mcp/stateless subscriptions/listen with NO Mcp-Session-Id.
	listenCtx, cancelListen := context.WithCancel(context.Background())
	defer cancelListen()

	metaTriple := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"stateless-client","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}`
	listenBody := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{` + metaTriple + `,"notifications":{"resourceSubscriptions":["arbor://inbox/pending"]}}}`
	listenReq, err := http.NewRequestWithContext(listenCtx, http.MethodPost, ts.URL+"/mcp/stateless", strings.NewReader(listenBody))
	if err != nil {
		t.Fatalf("build listen request: %v", err)
	}
	listenReq.Header.Set("Authorization", "Bearer "+statelessTok)
	listenReq.Header.Set("Content-Type", "application/json")
	listenReq.Header.Set("Accept", "application/json, text/event-stream")
	listenReq.Header.Set("MCP-Protocol-Version", "2026-07-28")
	listenReq.Header.Set("Mcp-Method", "subscriptions/listen")

	listenResp, err := http.DefaultClient.Do(listenReq)
	if err != nil {
		t.Fatalf("POST /mcp/stateless subscriptions/listen failed: %v", err)
	}
	defer listenResp.Body.Close()
	if listenResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(listenResp.Body)
		t.Fatalf("expected 200 on POST /mcp/stateless subscriptions/listen, got %d (%s)", listenResp.StatusCode, string(raw))
	}
	if sid := listenResp.Header.Get("Mcp-Session-Id"); sid != "" {
		t.Fatalf("expected no Mcp-Session-Id header on stateless endpoint, got %q", sid)
	}
	if ct := listenResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream response, got %q", ct)
	}

	sseLines := make(chan string, 32)
	go func() {
		defer close(sseLines)
		scanner := bufio.NewScanner(listenResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if data != "" {
					sseLines <- data
				}
			}
		}
	}()

	waitEvent := func(substr string) string {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case data, ok := <-sseLines:
				if !ok {
					t.Fatalf("SSE stream closed before receiving %q", substr)
				}
				if strings.Contains(data, substr) {
					return data
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE data containing %q", substr)
			}
		}
	}

	// 3. Expect notifications/subscriptions/acknowledged on the POST SSE stream.
	ackData := waitEvent("notifications/subscriptions/acknowledged")
	if !strings.Contains(ackData, arbormcp.ResourceInboxPending) {
		t.Fatalf("expected acknowledged subscription to include %s, got %s", arbormcp.ResourceInboxPending, ackData)
	}

	// 4. Verify stateless-agent is now online via subscription stream presence.
	if !checkOnline("stateless-agent") {
		t.Fatalf("expected stateless-agent to be online while subscriptions/listen is active")
	}

	// 5. Send message to stateless-agent -> expect notifications/resources/updated on SAME POST SSE stream!
	msgResp := doReq(t, http.MethodPost, ts.URL+"/api/v1/teams/"+team.ID+"/messages", senderTok, map[string]any{
		"target_type":      "agent",
		"target_agent_ids": []string{"stateless-agent"},
		"kind":             "task",
		"title":            "Stateless 2026-07-28 Push",
		"body":             "Delivered without Mcp-Session-Id!",
	})
	if msgResp.StatusCode != http.StatusCreated {
		t.Fatalf("send message failed: %d", msgResp.StatusCode)
	}
	_ = msgResp.Body.Close()

	updData := waitEvent("notifications/resources/updated")
	if !strings.Contains(updData, arbormcp.ResourceInboxPending) {
		t.Fatalf("expected resource updated URI %s, got %s", arbormcp.ResourceInboxPending, updData)
	}

	// 6. Read resource statelessly (POST /mcp/stateless with NO Mcp-Session-Id).
	readBody := `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{` + metaTriple + `,"uri":"arbor://inbox/pending"}}`
	readReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp/stateless", strings.NewReader(readBody))
	readReq.Header.Set("Authorization", "Bearer "+statelessTok)
	readReq.Header.Set("Content-Type", "application/json")
	readReq.Header.Set("Accept", "application/json, text/event-stream")
	readReq.Header.Set("MCP-Protocol-Version", "2026-07-28")
	readReq.Header.Set("Mcp-Method", "resources/read")
	readReq.Header.Set("Mcp-Name", arbormcp.ResourceInboxPending)
	readResp, err := http.DefaultClient.Do(readReq)
	if err != nil {
		t.Fatalf("stateless resources/read failed: %v", err)
	}
	rawRead, _ := io.ReadAll(readResp.Body)
	_ = readResp.Body.Close()
	if readResp.StatusCode != http.StatusOK || !strings.Contains(string(rawRead), "Stateless 2026-07-28 Push") {
		t.Fatalf("unexpected stateless resources/read response: status=%d body=%s", readResp.StatusCode, string(rawRead))
	}

	// 7. Cancel subscriptions/listen -> stateless-agent should immediately flip offline!
	cancelListen()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !checkOnline("stateless-agent") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("expected stateless-agent to flip offline immediately after cancelling subscriptions/listen")
}
