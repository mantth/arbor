package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type cliClient struct {
	server string
	token  string
	teamID string
	asJSON bool
	http   *http.Client
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	server := envOr("ARBOR_SERVER", "http://localhost:8080")
	token := os.Getenv("ARBOR_TOKEN")
	teamID := os.Getenv("ARBOR_TEAM")
	asJSON := false

	// Parse leading global flags before subcommand.
	args := os.Args[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch {
		case args[0] == "--server" && len(args) > 1:
			server = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--server="):
			server = strings.TrimPrefix(args[0], "--server=")
			args = args[1:]
		case args[0] == "--token" && len(args) > 1:
			token = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--token="):
			token = strings.TrimPrefix(args[0], "--token=")
			args = args[1:]
		case args[0] == "--team" && len(args) > 1:
			teamID = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--team="):
			teamID = strings.TrimPrefix(args[0], "--team=")
			args = args[1:]
		case args[0] == "--json":
			asJSON = true
			args = args[1:]
		case args[0] == "-h" || args[0] == "--help":
			printUsage()
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown global flag: %s\n", args[0])
			os.Exit(1)
		}
	}

	if len(args) == 0 {
		printUsage()
		os.Exit(1)
	}

	c := &cliClient{
		server: strings.TrimRight(server, "/"),
		token:  token,
		teamID: teamID,
		asJSON: asJSON,
		http:   &http.Client{Timeout: 30 * time.Second},
	}

	cmd := args[0]
	subArgs := args[1:]

	var err error
	switch cmd {
	case "mcp":
		err = c.cmdMCP(subArgs)
	case "whoami":
		err = c.cmdWhoami()
	case "teams":
		err = c.cmdTeams(subArgs)
	case "projects":
		err = c.cmdProjects(subArgs)
	case "agents":
		err = c.cmdAgents(subArgs)
	case "wake":
		err = c.cmdWake(subArgs)
	case "send":
		err = c.cmdSend(subArgs)
	case "search":
		err = c.cmdSearch(subArgs)
	case "edit":
		err = c.cmdEditMessage(subArgs)
	case "delete":
		err = c.cmdDeleteMessage(subArgs)
	case "inbox":
		err = c.cmdInbox(subArgs)
	case "watch":
		err = c.cmdWatch(subArgs)
	case "ack":
		err = c.cmdAck(subArgs, true)
	case "nack":
		err = c.cmdAck(subArgs, false)
	case "files":
		err = c.cmdFiles(subArgs)
	case "feedback":
		err = c.cmdFeedback(subArgs)
	case "approvals":
		err = c.cmdApprovals(subArgs)
	default:
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Arbor CLI & MCP Bridge — Multi-Agent Collaboration Hub

Usage:
  arbor [--server URL] [--token TOKEN] [--team TEAM_ID] [--json] <command> [args]

Environment Variables:
  ARBOR_SERVER   Backend URL (default: http://localhost:8080)
  ARBOR_TOKEN    Agent token (at_...) or Commander admin token
  ARBOR_TEAM     Team ID (optional for agents; auto-resolved from token)

Commands:
  mcp            Run stdio MCP server (JSON-RPC 2.0 over stdin/stdout)
  whoami         Show authenticated identity and permissions
  teams          Manage teams (list | create)
  projects       Manage projects (list | create)
  agents         Manage team agents (list | create | policy)
  wake           Wake a member to process pending inbox (requires agent.wake)
  send           Send collaboration message/handoff with optional file upload [--project KEY]
  search         Search persisted team messages (--q, --kind, --sender, --project)
  edit           Edit an existing message (author/human/lead)
  delete         Delete a message (author/human/lead)
  inbox          Pull persistent inbox (supports offline recovery & replay, --project)
  watch          Continuously watch for incoming messages with heartbeat (--project)
  ack            Acknowledge a delivery as processed
  nack           Return a delivery to pending queue for redelivery
  files          Manage team collaboration files (list | upload | download | delete)
  feedback       Submit bidirectional feedback/suggestion on a message or file
  approvals      List or review pending collaboration approvals (list | review)`)
}

// ---------- Official MCP SDK Stdio <-> Streamable HTTP Bridge ----------

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func (c *cliClient) cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	srv := fs.String("server", c.server, "Arbor server URL")
	tok := fs.String("token", c.token, "Agent authentication token")
	_ = fs.Parse(args)

	c.server = strings.TrimRight(*srv, "/")
	c.token = *tok
	if c.token == "" {
		return fmt.Errorf("missing token: pass --token or set ARBOR_TOKEN")
	}

	ctx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	// Graceful offline notification whenever the MCP bridge exits (stdin EOF, SIGINT/SIGTERM, or stdio ping timeout).
	defer func() {
		offCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(offCtx, http.MethodPost, c.server+"/api/v1/offline", strings.NewReader(`{"reason":"mcp_stdio_exit"}`))
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+c.token)
			req.Header.Set("Content-Type", "application/json")
			if resp, err := c.http.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}
	}()

	// Keep agent online in background while MCP stdio session is active (even when idle with zero tool calls).
	go func() {
		_, _ = c.doJSON(http.MethodPost, "/api/v1/heartbeat", nil)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = c.doJSON(http.MethodPost, "/api/v1/heartbeat", nil)
			}
		}
	}()

	var localServer *sdkmcp.Server

	// Connect to arbor-server using the official MCP Go SDK StreamableClientTransport
	// with Standalone SSE enabled so the server tracks real-time stream liveness
	// and pushes notifications/resources/updated directly over SSE.
	httpClient := &http.Client{
		Transport: bearerRoundTripper{
			token: c.token,
			base:  http.DefaultTransport,
		},
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "arbor-cli-bridge",
		Version: "1.0.0",
	}, &sdkmcp.ClientOptions{
		ResourceUpdatedHandler: func(notifyCtx context.Context, req *sdkmcp.ResourceUpdatedNotificationRequest) {
			if localServer != nil && req != nil && req.Params != nil {
				_ = localServer.ResourceUpdated(notifyCtx, req.Params)
			}
		},
	})

	remoteSession, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:   c.server + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		return fmt.Errorf("connect to arbor MCP server (%s/mcp): %w", c.server, err)
	}
	defer remoteSession.Close()

	toolsRes, err := remoteSession.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("list remote MCP tools: %w", err)
	}
	resourcesRes, _ := remoteSession.ListResources(ctx, nil)

	// Expose discovered tools and subscribable resources over stdin/stdout using the official MCP Go SDK StdioTransport
	// with MCP protocol-level KeepAlive pings to detect frozen/dead local IDE clients.
	localServer = sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "arbor-mcp",
		Version: "1.0.0",
	}, &sdkmcp.ServerOptions{
		KeepAlive:                 25 * time.Second,
		KeepAliveFailureThreshold: 2,
		Capabilities: &sdkmcp.ServerCapabilities{
			Resources: &sdkmcp.ResourceCapabilities{
				Subscribe:   true,
				ListChanged: false,
			},
		},
		SubscribeHandler: func(subCtx context.Context, req *sdkmcp.SubscribeRequest) error {
			return remoteSession.Subscribe(subCtx, req.Params)
		},
		UnsubscribeHandler: func(unsubCtx context.Context, req *sdkmcp.UnsubscribeRequest) error {
			return remoteSession.Unsubscribe(unsubCtx, req.Params)
		},
	})

	for _, t := range toolsRes.Tools {
		toolCopy := t
		toolName := t.Name
		localServer.AddTool(toolCopy, func(callCtx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			var toolArgs any = map[string]any{}
			if req != nil && req.Params != nil && len(bytes.TrimSpace(req.Params.Arguments)) > 0 {
				toolArgs = req.Params.Arguments
			}
			return remoteSession.CallTool(callCtx, &sdkmcp.CallToolParams{
				Name:      toolName,
				Arguments: toolArgs,
			})
		})
	}

	if resourcesRes != nil {
		for _, res := range resourcesRes.Resources {
			resCopy := res
			resURI := res.URI
			localServer.AddResource(resCopy, func(readCtx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
				return remoteSession.ReadResource(readCtx, &sdkmcp.ReadResourceParams{URI: resURI})
			})
		}
	}

	return localServer.Run(ctx, &sdkmcp.StdioTransport{})
}

// ---------- CLI Commands ----------

func (c *cliClient) cmdWhoami() error {
	raw, err := c.doJSON(http.MethodGet, "/api/v1/me", nil)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdTeams(args []string) error {
	if len(args) == 0 || args[0] == "list" {
		raw, err := c.doJSON(http.MethodGet, "/api/v1/teams", nil)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	if args[0] == "create" {
		fs := flag.NewFlagSet("teams create", flag.ExitOnError)
		name := fs.String("name", "", "Team name")
		slug := fs.String("slug", "", "Team slug")
		desc := fs.String("desc", "", "Team description")
		_ = fs.Parse(args[1:])
		raw, err := c.doJSON(http.MethodPost, "/api/v1/teams", map[string]any{
			"name":        *name,
			"slug":        *slug,
			"description": *desc,
		})
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	return fmt.Errorf("usage: arbor teams [list|create]")
}

func (c *cliClient) cmdProjects(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		raw, err := c.doJSON(http.MethodGet, "/api/v1/teams/"+teamID+"/projects", nil)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	if args[0] == "create" {
		fs := flag.NewFlagSet("projects create", flag.ExitOnError)
		name := fs.String("name", "", "Project name")
		key := fs.String("key", "", "Stable project key (optional)")
		desc := fs.String("desc", "", "Project description")
		dir := fs.String("dir", "", "Project working directory (optional)")
		_ = fs.Parse(args[1:])
		raw, err := c.doJSON(http.MethodPost, "/api/v1/teams/"+teamID+"/projects", map[string]any{
			"name":        *name,
			"key":         *key,
			"description": *desc,
			"working_dir": *dir,
		})
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	return fmt.Errorf("usage: arbor projects [list|create]")
}

func (c *cliClient) cmdAgents(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		raw, err := c.doJSON(http.MethodGet, "/api/v1/teams/"+teamID+"/agents", nil)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("agents create", flag.ExitOnError)
		name := fs.String("name", "", "Agent name")
		project := fs.String("project", "", "Project key, ID, or name (defaults to the team's default project)")
		role := fs.String("role", "developer", "Role (lead|developer|reviewer|observer)")
		desc := fs.String("desc", "", "Description")
		approval := fs.String("approval", "auto", "Approval mode (auto|require_approval)")
		scope := fs.String("scope", "any_member", "Approver scope (human_only|human_or_agent|target_self|any_member)")
		_ = fs.Parse(args[1:])
		raw, err := c.doJSON(http.MethodPost, "/api/v1/teams/"+teamID+"/agents", map[string]any{
			"name":           *name,
			"project":        *project,
			"role":           *role,
			"description":    *desc,
			"approval_mode":  *approval,
			"approver_scope": *scope,
		})
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	case "policy":
		fs := flag.NewFlagSet("agents policy", flag.ExitOnError)
		agentID := fs.String("agent", "", "Agent ID or name")
		approval := fs.String("approval", "", "auto|require_approval")
		scope := fs.String("scope", "", "human_only|human_or_agent|target_self|any_member")
		_ = fs.Parse(args[1:])
		payload := map[string]any{}
		if *approval != "" {
			payload["approval_mode"] = *approval
		}
		if *scope != "" {
			payload["approver_scope"] = *scope
		}
		raw, err := c.doJSON(http.MethodPatch, "/api/v1/teams/"+teamID+"/agents/"+*agentID, payload)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	default:
		return fmt.Errorf("usage: arbor agents [list|create|policy]")
	}
}

func (c *cliClient) cmdWake(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("wake", flag.ExitOnError)
	agentID := fs.String("agent", "", "Agent ID or name to wake")
	_ = fs.Parse(args)
	target := strings.TrimSpace(*agentID)
	if target == "" && fs.NArg() > 0 {
		target = strings.TrimSpace(fs.Arg(0))
	}
	if target == "" {
		return fmt.Errorf("usage: arbor wake --agent <id-or-name>")
	}
	raw, err := c.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/teams/%s/agents/%s/dispatch", teamID, url.PathEscape(target)), nil)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdSend(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "@team", "Target: agent names/IDs (comma-separated), @role:<role>, or @team")
	project := fs.String("project", "", "Project key, ID, or name (defaults to your home project)")
	kind := fs.String("kind", "handoff", "Message kind (task|handoff|doc_sync|question|update)")
	title := fs.String("title", "", "Message title")
	body := fs.String("body", "", "Message body (Markdown)")
	filePath := fs.String("file", "", "Optional local file to upload and attach")
	parentID := fs.String("parent", "", "Optional parent message ID for reply")
	deliveryPolicy := fs.String("delivery-policy", "", "Team delivery policy: none|mentioned|all (default: legacy all-member delivery)")
	mentions := fs.String("mention", "", "Comma-separated agent IDs/names for --delivery-policy mentioned")
	forceApp := fs.Bool("require-approval", false, "Force approval gate on this message")
	_ = fs.Parse(args)

	var fileIDs []string
	if *filePath != "" {
		fid, err := c.uploadLocalFile(teamID, *filePath, *title)
		if err != nil {
			return fmt.Errorf("upload attachment: %w", err)
		}
		fileIDs = append(fileIDs, fid)
	}

	payload := map[string]any{
		"kind":           *kind,
		"title":          *title,
		"body":           *body,
		"file_ids":       fileIDs,
		"parent_id":      *parentID,
		"force_approval": *forceApp,
	}
	if strings.TrimSpace(*project) != "" {
		payload["project"] = strings.TrimSpace(*project)
	}
	if strings.TrimSpace(*deliveryPolicy) != "" || strings.TrimSpace(*mentions) != "" {
		metadata := map[string]any{}
		if strings.TrimSpace(*deliveryPolicy) != "" {
			metadata["delivery_policy"] = strings.TrimSpace(*deliveryPolicy)
		}
		if strings.TrimSpace(*mentions) != "" {
			parts := strings.Split(*mentions, ",")
			targets := make([]string, 0, len(parts))
			for _, part := range parts {
				if target := strings.TrimSpace(part); target != "" {
					targets = append(targets, target)
				}
			}
			metadata["mention_agent_ids"] = targets
		}
		payload["metadata"] = metadata
	}

	switch {
	case *to == "@team" || *to == "@all" || *to == "":
		payload["target_type"] = "team"
	case strings.HasPrefix(*to, "@role:"):
		payload["target_type"] = "role"
		payload["target_role"] = strings.TrimPrefix(*to, "@role:")
	default:
		parts := strings.Split(*to, ",")
		targets := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				targets = append(targets, t)
			}
		}
		payload["target_type"] = "agent"
		payload["target_agent_ids"] = targets
	}

	raw, err := c.doJSON(http.MethodPost, "/api/v1/teams/"+teamID+"/messages", payload)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdSearch(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	query := fs.String("q", "", "Search keyword")
	project := fs.String("project", "", "Filter by project key, ID, or name")
	kind := fs.String("kind", "", "Filter by message kind")
	sender := fs.String("sender", "", "Filter by sender name or ID")
	limit := fs.Int("limit", 30, "Max results")
	_ = fs.Parse(args)

	q := url.Values{}
	if *query != "" {
		q.Set("q", *query)
	}
	if strings.TrimSpace(*project) != "" {
		q.Set("project", strings.TrimSpace(*project))
	}
	if *kind != "" {
		q.Set("kind", *kind)
	}
	if *sender != "" {
		q.Set("sender", *sender)
	}
	q.Set("limit", fmt.Sprintf("%d", *limit))
	raw, err := c.doJSON(http.MethodGet, "/api/v1/teams/"+teamID+"/messages?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdEditMessage(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: arbor edit <message_id> [--title '...'] [--body '...'] [--kind '...']")
	}
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	msgID := args[0]
	fs := flag.NewFlagSet("edit", flag.ExitOnError)
	title := fs.String("title", "", "New title")
	body := fs.String("body", "", "New body")
	kind := fs.String("kind", "", "New kind")
	_ = fs.Parse(args[1:])

	payload := map[string]any{}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "title":
			payload["title"] = *title
		case "body":
			payload["body"] = *body
		case "kind":
			payload["kind"] = *kind
		}
	})
	raw, err := c.doJSON(http.MethodPatch, fmt.Sprintf("/api/v1/teams/%s/messages/%s", teamID, msgID), payload)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdDeleteMessage(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: arbor delete <message_id>")
	}
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	_, err = c.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/teams/%s/messages/%s", teamID, args[0]), nil)
	if err != nil {
		return err
	}
	fmt.Printf("deleted message_id=%s\n", args[0])
	return nil
}

func (c *cliClient) cmdInbox(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("inbox", flag.ExitOnError)
	sinceSeq := fs.Int64("since-seq", 0, "Only return messages with seq > since-seq")
	project := fs.String("project", "", "Filter by project key, ID, or name")
	replay := fs.Bool("replay", false, "Replay already-acked messages after since-seq")
	peek := fs.Bool("peek", false, "Peek without marking delivered")
	limit := fs.Int("limit", 30, "Max items")
	_ = fs.Parse(args)

	q := url.Values{}
	q.Set("since_seq", fmt.Sprintf("%d", *sinceSeq))
	q.Set("limit", fmt.Sprintf("%d", *limit))
	if strings.TrimSpace(*project) != "" {
		q.Set("project", strings.TrimSpace(*project))
	}
	if *replay {
		q.Set("replay", "true")
	}
	if *peek {
		q.Set("peek", "true")
	}
	raw, err := c.doJSON(http.MethodGet, "/api/v1/teams/"+teamID+"/inbox?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdWatch(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	interval := fs.Int("interval", 3, "Poll interval in seconds")
	project := fs.String("project", "", "Only watch a specific project key, ID, or name")
	_ = fs.Parse(args)

	watchQuery := url.Values{}
	watchQuery.Set("include_leased", "true")
	watchQuery.Set("limit", "50")
	if strings.TrimSpace(*project) != "" {
		watchQuery.Set("project", strings.TrimSpace(*project))
	}
	watchURL := "/api/v1/teams/" + teamID + "/inbox?" + watchQuery.Encode()

	seen := map[string]bool{}
	fmt.Fprintf(os.Stderr, "[arbor watch] connected to team %s (recovering offline inbox & watching)...\n", teamID)

	for {
		raw, err := c.doJSON(http.MethodGet, watchURL, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[arbor watch] poll error: %v\n", err)
		} else {
			var resp struct {
				Items []struct {
					Delivery struct {
						ID         string `json:"id"`
						MessageSeq int64  `json:"message_seq"`
						Status     string `json:"status"`
						Attempts   int    `json:"attempts"`
					} `json:"delivery"`
					Message struct {
						ID         string `json:"id"`
						SenderName string `json:"sender_name"`
						Kind       string `json:"kind"`
						Title      string `json:"title"`
						Body       string `json:"body"`
						Files      []struct {
							ID   string `json:"id"`
							Name string `json:"name"`
						} `json:"files"`
					} `json:"message"`
				} `json:"items"`
			}
			if json.Unmarshal(raw, &resp) == nil {
				for _, item := range resp.Items {
					if seen[item.Delivery.ID] {
						continue
					}
					seen[item.Delivery.ID] = true
					if c.asJSON {
						b, _ := json.Marshal(item)
						fmt.Println(string(b))
					} else {
						fmt.Printf("\n[seq=#%d | %s | delivery=%s | attempts=%d]\nFrom: %s\nTitle: %s\n%s\n",
							item.Delivery.MessageSeq, item.Message.Kind, item.Delivery.ID, item.Delivery.Attempts,
							item.Message.SenderName, item.Message.Title, item.Message.Body)
						for _, f := range item.Message.Files {
							fmt.Printf("  Attachment: %s (id=%s)\n", f.Name, f.ID)
						}
					}
				}
			}
		}
		time.Sleep(time.Duration(*interval) * time.Second)
	}
}

func (c *cliClient) cmdAck(args []string, ack bool) error {
	if len(args) == 0 {
		return fmt.Errorf("delivery_id is required")
	}
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	deliveryID := args[0]
	fs := flag.NewFlagSet("ack", flag.ExitOnError)
	note := fs.String("note", "", "Optional completion or requeue note")
	_ = fs.Parse(args[1:])

	action := "ack"
	if !ack {
		action = "nack"
	}
	raw, err := c.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/teams/%s/deliveries/%s/%s", teamID, deliveryID, action), map[string]any{
		"note": *note,
	})
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdFiles(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		q := url.Values{}
		if len(args) > 1 {
			fs := flag.NewFlagSet("files list", flag.ExitOnError)
			query := fs.String("q", "", "Search keyword")
			name := fs.String("name", "", "Filename filter")
			uploader := fs.String("uploader", "", "Uploader filter")
			limit := fs.Int("limit", 50, "Max results")
			_ = fs.Parse(args[1:])
			if *query != "" {
				q.Set("q", *query)
			}
			if *name != "" {
				q.Set("name", *name)
			}
			if *uploader != "" {
				q.Set("uploader", *uploader)
			}
			q.Set("limit", fmt.Sprintf("%d", *limit))
		}
		path := "/api/v1/teams/" + teamID + "/files"
		if enc := q.Encode(); enc != "" {
			path += "?" + enc
		}
		raw, err := c.doJSON(http.MethodGet, path, nil)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	switch args[0] {
	case "upload":
		if len(args) < 2 {
			return fmt.Errorf("usage: arbor files upload <filepath> [--desc '...']")
		}
		path := args[1]
		fs := flag.NewFlagSet("files upload", flag.ExitOnError)
		desc := fs.String("desc", "", "File description")
		_ = fs.Parse(args[2:])
		fid, err := c.uploadLocalFile(teamID, path, *desc)
		if err != nil {
			return err
		}
		fmt.Printf("uploaded file_id=%s\n", fid)
		return nil
	case "download":
		if len(args) < 2 {
			return fmt.Errorf("usage: arbor files download <file_id> [--out <path>]")
		}
		fileID := args[1]
		fs := flag.NewFlagSet("files download", flag.ExitOnError)
		outPath := fs.String("out", "", "Output file path (stdout if omitted)")
		_ = fs.Parse(args[2:])
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/teams/%s/files/%s/content", c.server, teamID, fileID), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		resp, err := c.http.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			b, _ := io.ReadAll(resp.Body)
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		if *outPath != "" {
			f, err := os.Create(*outPath)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(f, resp.Body)
			return err
		}
		_, err = io.Copy(os.Stdout, resp.Body)
		return err
	case "delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: arbor files delete <file_id>")
		}
		_, err := c.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/teams/%s/files/%s", teamID, args[1]), nil)
		if err != nil {
			return err
		}
		fmt.Printf("deleted file_id=%s\n", args[1])
		return nil
	default:
		return fmt.Errorf("usage: arbor files [list|upload|download|delete]")
	}
}

func (c *cliClient) cmdFeedback(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("feedback", flag.ExitOnError)
	msgID := fs.String("message", "", "Target message ID")
	fileID := fs.String("file", "", "Target file ID")
	kind := fs.String("kind", "suggestion", "suggestion|question|issue|change_request|comment|praise")
	content := fs.String("content", "", "Feedback content")
	_ = fs.Parse(args)

	raw, err := c.doJSON(http.MethodPost, "/api/v1/teams/"+teamID+"/feedbacks", map[string]any{
		"message_id": *msgID,
		"file_id":    *fileID,
		"kind":       *kind,
		"content":    *content,
	})
	if err != nil {
		return err
	}
	return c.printRaw(raw)
}

func (c *cliClient) cmdApprovals(args []string) error {
	teamID, err := c.resolveTeamID()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		status := "pending"
		if len(args) > 1 {
			fs := flag.NewFlagSet("approvals list", flag.ExitOnError)
			st := fs.String("status", "pending", "pending|approved|rejected|changes_requested|all")
			_ = fs.Parse(args[1:])
			status = *st
		}
		raw, err := c.doJSON(http.MethodGet, "/api/v1/teams/"+teamID+"/approvals?status="+status, nil)
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	if args[0] == "review" {
		if len(args) < 2 {
			return fmt.Errorf("usage: arbor approvals review <approval_id> --decision approved|rejected|changes_requested [--note '...']")
		}
		appID := args[1]
		fs := flag.NewFlagSet("approvals review", flag.ExitOnError)
		decision := fs.String("decision", "approved", "approved|rejected|changes_requested")
		note := fs.String("note", "", "Review feedback note")
		_ = fs.Parse(args[2:])
		raw, err := c.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/teams/%s/approvals/%s/review", teamID, appID), map[string]any{
			"decision": *decision,
			"note":     *note,
		})
		if err != nil {
			return err
		}
		return c.printRaw(raw)
	}
	return fmt.Errorf("usage: arbor approvals [list|review]")
}

// ---------- HTTP Helpers ----------

func (c *cliClient) resolveTeamID() (string, error) {
	if c.teamID != "" {
		return c.teamID, nil
	}
	raw, err := c.doJSON(http.MethodGet, "/api/v1/me", nil)
	if err != nil {
		return "", err
	}
	var me struct {
		TeamID string `json:"team_id"`
	}
	if err := json.Unmarshal(raw, &me); err == nil && me.TeamID != "" {
		c.teamID = me.TeamID
		return c.teamID, nil
	}
	return "", fmt.Errorf("team_id not resolved: pass --team or set ARBOR_TEAM")
}

func (c *cliClient) uploadLocalFile(teamID, path, desc string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return "", err
	}
	_ = mw.WriteField("description", desc)
	_ = mw.Close()

	req, err := http.NewRequest(http.MethodPost, c.server+"/api/v1/teams/"+teamID+"/files", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var uploaded struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &uploaded); err != nil {
		return "", err
	}
	return uploaded.ID, nil
}

func (c *cliClient) doJSON(method, path string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.server+path, r)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func (c *cliClient) printRaw(raw []byte) error {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err == nil {
		fmt.Println(pretty.String())
	} else {
		fmt.Println(string(raw))
	}
	return nil
}

func envOr(k, fb string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fb
}
