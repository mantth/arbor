package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/ateam/backend/internal/domain"
	"github.com/songsong/ateam/backend/internal/service"
)

// AgentWaker triggers a local agent to process its pending inbox. The
// dispatcher Supervisor satisfies this interface; keeping it narrow avoids an
// import cycle between the MCP and dispatcher packages.
type AgentWaker interface {
	TriggerAgent(ctx context.Context, actor domain.Actor, teamID, agentID string) error
}

// NewServer constructs an official Model Context Protocol Go SDK server scoped to the authenticated actor.
// Pass a PushRouter to enable real-time notifications/resources/updated delivery over Streamable HTTP SSE.
func NewServer(hub *service.Hub, actor domain.Actor, routers ...*PushRouter) *sdkmcp.Server {
	return NewServerWithWaker(hub, actor, nil, routers...)
}

// NewServerWithWaker is NewServer with wake_member support backed by the local
// dispatcher. A nil waker keeps the tool registered but returns a clear error.
func NewServerWithWaker(hub *service.Hub, actor domain.Actor, waker AgentWaker, routers ...*PushRouter) *sdkmcp.Server {
	var router *PushRouter
	if len(routers) > 0 {
		router = routers[0]
	}

	var srv *sdkmcp.Server
	var cleanupOnce sync.Once

	watchCleanup := func(sess *sdkmcp.ServerSession) {
		if sess == nil {
			return
		}
		cleanupOnce.Do(func() {
			go func() {
				_ = sess.Wait()
				if router != nil {
					router.Unregister(srv)
				}
			}()
		})
	}

	srv = sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "ateam-mcp",
		Version: "1.0.0",
	}, &sdkmcp.ServerOptions{
		Instructions: "ATeam Multi-Agent Collaboration Hub. Collaboration is project-scoped: every message belongs to a project, and send_message defaults to your home project. Use list_projects to inspect available projects; collaborating in another project requires the project.cross permission. Subscribe to ateam://inbox/pending and ateam://approvals/pending (via resources/subscribe or 2026-07-28 subscriptions/listen) for real-time SSE notifications, use poll_inbox to recover offline messages, ack_message after completing each item, and send_message/upload_file/submit_feedback/review_approval to collaborate. Use wake_member to wake a teammate with pending work when they need a nudge. To reply publicly to a chatroom message, call send_message with target_type=team, parent_id set to that message, and delivery_policy=none when no agent needs to act; use target_type=human only for an intentionally private reply to the Human Commander. Use list_chat_groups and send_message with group_id to participate in group conversations. In team/group conversations, use delivery_policy=mentioned with mention_agent_ids for agents who must act, none for share-only updates, and all only for intentional broadcasts.",
		Capabilities: &sdkmcp.ServerCapabilities{
			Resources: &sdkmcp.ResourceCapabilities{
				Subscribe:   true,
				ListChanged: false,
			},
		},
		InitializedHandler: func(ctx context.Context, req *sdkmcp.InitializedRequest) {
			if !actor.IsHuman() {
				_, _ = hub.Heartbeat(ctx, actor)
			}
			if router != nil {
				router.Register(srv, actor)
			}
			if req != nil {
				watchCleanup(req.Session)
			}
		},
		SubscribeHandler: func(ctx context.Context, req *sdkmcp.SubscribeRequest) error {
			if req == nil || req.Params == nil || !IsSupportedResourceURI(req.Params.URI) {
				return fmt.Errorf("unsupported resource URI: %s", req.Params.URI)
			}
			if router != nil {
				router.Register(srv, actor)
			}
			watchCleanup(req.Session)
			return nil
		},
		UnsubscribeHandler: func(ctx context.Context, req *sdkmcp.UnsubscribeRequest) error {
			if req == nil || req.Params == nil || !IsSupportedResourceURI(req.Params.URI) {
				return fmt.Errorf("unsupported resource URI: %s", req.Params.URI)
			}
			return nil
		},
	})

	// MCP 2026-07-28 (SEP-2567 / SEP-2575) subscriptions/listen presence binding:
	// Keeps the agent online for the full lifetime of a long-lived POST subscriptions/listen
	// SSE stream (both stateful /mcp and stateless /mcp/stateless) and flips offline immediately
	// when the stream disconnects, without affecting legacy 2025-03-26/06-18 GET /mcp or polling TTL.
	srv.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "subscriptions/listen" && !actor.IsHuman() && actor.Agent != nil {
				if slReq, ok := req.(*sdkmcp.SubscriptionsListenRequest); ok && slReq.Params != nil && slReq.Params.Notifications != nil {
					hub.ConnectAgentStream(ctx, actor)
					stopKeepalive := make(chan struct{})
					go func() {
						ticker := time.NewTicker(20 * time.Second)
						defer ticker.Stop()
						for {
							select {
							case <-stopKeepalive:
								return
							case <-ctx.Done():
								return
							case <-ticker.C:
								_, _ = hub.Heartbeat(context.Background(), actor)
							}
						}
					}()
					defer func() {
						close(stopKeepalive)
						hub.DisconnectAgentStream(actor, "mcp_subscription_listen_closed")
					}()
				}
			}
			return next(ctx, method, req)
		}
	})

	touch := func(ctx context.Context) {
		if !actor.IsHuman() {
			_, _ = hub.Heartbeat(ctx, actor)
		}
	}

	resolveTeam := func(teamID string) (string, error) {
		t := strings.TrimSpace(teamID)
		if t == "" {
			t = actor.TeamID
		}
		if t == "" {
			return "", fmt.Errorf("team_id is required")
		}
		return t, nil
	}

	// Register Read-Only Subscribable MCP Resources (scoped strictly to the authenticated actor/team).
	srv.AddResource(&sdkmcp.Resource{
		URI:         ResourceInboxPending,
		Name:        "pending-inbox",
		Title:       "Pending Inbox Deliveries",
		Description: "Pending unconsumed collaboration messages in this agent's durable inbox (FIFO order, peek mode).",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		touch(ctx)
		teamID, err := resolveTeam("")
		if err != nil {
			return nil, err
		}
		items, err := hub.PollInbox(ctx, actor, teamID, "", 0, false, true, 25, false)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(map[string]any{"count": len(items), "items": items})
		if err != nil {
			return nil, err
		}
		return &sdkmcp.ReadResourceResult{
			Contents: []*sdkmcp.ResourceContents{
				{
					URI:      ResourceInboxPending,
					MIMEType: "application/json",
					Text:     string(b),
				},
			},
		}, nil
	})

	srv.AddResource(&sdkmcp.Resource{
		URI:         ResourceApprovalsPending,
		Name:        "pending-approvals",
		Title:       "Pending Approval Requests",
		Description: "Pending approval requests in this team's approval queue.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		touch(ctx)
		teamID, err := resolveTeam("")
		if err != nil {
			return nil, err
		}
		apps, err := hub.ListApprovals(ctx, actor, teamID, domain.ApprovalPending, 20)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(map[string]any{"approvals": apps})
		if err != nil {
			return nil, err
		}
		return &sdkmcp.ReadResourceResult{
			Contents: []*sdkmcp.ResourceContents{
				{
					URI:      ResourceApprovalsPending,
					MIMEType: "application/json",
					Text:     string(b),
				},
			},
		}, nil
	})

	// 1. get_my_profile
	type emptyArgs struct{}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "get_my_profile",
		Description: "Get current agent identity, team ID, role, permissions, approval mode, and pending inbox counts.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, _ emptyArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		resp := map[string]any{
			"type":    actor.Type,
			"id":      actor.ID,
			"name":    actor.Name,
			"role":    actor.Role,
			"team_id": actor.TeamID,
		}
		if actor.Agent != nil {
			if a, err := hub.Store().GetAgent(ctx, actor.TeamID, actor.ID); err == nil {
				a.Token = ""
				a.Online = true
				resp["agent"] = a
			}
		}
		return jsonTextResult(resp)
	})

	// 2. list_team_members
	type listTeamMembersArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_team_members",
		Description: "List all agents in your team with their roles, permissions, online status, and approval configuration.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in listTeamMembersArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		agents, err := hub.ListAgents(ctx, actor, teamID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"team_id": teamID, "members": agents})
	})

	// 2b. wake_member
	type wakeMemberArgs struct {
		TeamID  string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		AgentID string `json:"agent_id" jsonschema:"Agent ID or name to wake"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "wake_member",
		Description: "Wake a team member so they immediately process their pending inbox. Requires the agent.wake permission; the Human Commander is always allowed.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in wakeMemberArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.AgentID) == "" {
			return nil, nil, fmt.Errorf("agent_id is required")
		}
		if waker == nil {
			return nil, nil, fmt.Errorf("wake is unavailable: local dispatcher is not running")
		}
		if err := waker.TriggerAgent(ctx, actor, teamID, in.AgentID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{
			"ok":      true,
			"team_id": teamID,
			"agent":   in.AgentID,
			"status":  "wake_requested",
		})
	})

	// 2c. list_chat_groups
	type listChatGroupsArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_chat_groups",
		Description: "List the chat groups you can access in your team, including their member agent IDs. Use a group_id with send_message to reply inside a group.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in listChatGroupsArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		groups, err := hub.ListChatGroups(ctx, actor, teamID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"team_id": teamID, "groups": groups})
	})

	// 2d. list_projects
	type listProjectsArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_projects",
		Description: "List the projects in your team. Every collaboration message belongs to a project; your home project is used by default when sending.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in listProjectsArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		projects, err := hub.ListProjects(ctx, actor, teamID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"team_id": teamID, "projects": projects})
	})

	// 3. send_message
	type sendMessageArgs struct {
		TeamID          string   `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		TargetType      string   `json:"target_type,omitempty" jsonschema:"Delivery target scope: agent, role, team, group, or human (use human to reply privately to the Human Commander)"`
		TargetAgentIDs  []string `json:"target_agent_ids,omitempty" jsonschema:"Agent IDs or names within your team when target_type is agent"`
		TargetRole      string   `json:"target_role,omitempty" jsonschema:"Target role name when target_type is role"`
		GroupID         string   `json:"group_id,omitempty" jsonschema:"Chat group ID for group conversations; requires membership. Use delivery_policy to control which members receive deliveries"`
		GroupSessionID  string   `json:"group_session_id,omitempty" jsonschema:"Optional ATeam group session ID when replying inside a specific group session"`
		DMSessionID     string   `json:"dm_session_id,omitempty" jsonschema:"Optional ATeam private DM session ID when replying privately to the Human Commander"`
		Project         string   `json:"project,omitempty" jsonschema:"Project ID, key, or name. Defaults to your home project; collaborating in another project requires the project.cross permission"`
		Kind            string   `json:"kind,omitempty" jsonschema:"Message kind: task, handoff, doc_sync, question, or update"`
		Title           string   `json:"title,omitempty" jsonschema:"Short summary title for the message"`
		Body            string   `json:"body" jsonschema:"Markdown collaboration message body"`
		FileIDs         []string `json:"file_ids,omitempty" jsonschema:"Attached collaboration file IDs returned by upload_file"`
		ParentID        string   `json:"parent_id,omitempty" jsonschema:"Optional parent message ID for threaded replies"`
		DeliveryPolicy  string   `json:"delivery_policy,omitempty" jsonschema:"For team/group messages: none shares without creating deliveries, mentioned delivers only to mention_agent_ids, all delivers to every eligible member. Omit for legacy all-member delivery."`
		MentionAgentIDs []string `json:"mention_agent_ids,omitempty" jsonschema:"Agent IDs or names to deliver to when delivery_policy is mentioned; must be eligible members of the target project or group"`
		ForceApproval   bool     `json:"force_approval,omitempty" jsonschema:"Require approval even if recipient approval_mode is auto"`
		ApproverScope   string   `json:"approver_scope,omitempty" jsonschema:"Optional approval scope override: human_only, human_or_agent, target_self, or any_member. target_self is not allowed for single-recipient private messages."`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "send_message",
		Description: "Send a collaboration message, handoff, or doc sync to specific agents, a role, the entire project, or a chat group, optionally attaching uploaded file IDs. For team/group messages, delivery_policy=none shares without waking agents, mentioned delivers only to mention_agent_ids, and all explicitly broadcasts. Messages default to your home project; use the project field to collaborate elsewhere when you have project.cross. To reply publicly to a chatroom message, use target_type=team with parent_id set to that message; use target_type=human only for an intentionally private reply to the Human Commander, or group_id to reply inside a group conversation.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in sendMessageArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		var metadata map[string]any
		if strings.TrimSpace(in.DeliveryPolicy) != "" || in.MentionAgentIDs != nil {
			metadata = map[string]any{}
			if strings.TrimSpace(in.DeliveryPolicy) != "" {
				metadata["delivery_policy"] = in.DeliveryPolicy
			}
			if in.MentionAgentIDs != nil {
				metadata["mention_agent_ids"] = in.MentionAgentIDs
			}
		}
		msg, err := hub.SendMessage(ctx, actor, teamID, service.SendMessageInput{
			TargetType:     in.TargetType,
			TargetAgentIDs: in.TargetAgentIDs,
			TargetRole:     in.TargetRole,
			GroupID:        in.GroupID,
			GroupSessionID: in.GroupSessionID,
			DMSessionID:    in.DMSessionID,
			Project:        in.Project,
			Kind:           in.Kind,
			Title:          in.Title,
			Body:           in.Body,
			FileIDs:        in.FileIDs,
			ParentID:       in.ParentID,
			Metadata:       metadata,
			ForceApproval:  in.ForceApproval,
			ApproverScope:  in.ApproverScope,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(msg)
	})

	// 4. poll_inbox
	type pollInboxArgs struct {
		TeamID        string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		AgentID       string `json:"agent_id,omitempty" jsonschema:"Optional target agent ID (human commander only)"`
		Project       string `json:"project,omitempty" jsonschema:"Optional project filter: project ID, key, or name (per-project strict FIFO)"`
		SinceSeq      int64  `json:"since_seq,omitempty" jsonschema:"Only return messages with seq > since_seq"`
		Replay        bool   `json:"replay,omitempty" jsonschema:"Include already-acked messages after since_seq for replay"`
		IncludeLeased *bool  `json:"include_leased,omitempty" jsonschema:"Redeliver unacked previously fetched messages (default true)"`
		Peek          bool   `json:"peek,omitempty" jsonschema:"Inspect inbox without incrementing delivery attempts"`
		Limit         int    `json:"limit,omitempty" jsonschema:"Max items to return (default 25)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "poll_inbox",
		Description: "Pull persistent unconsumed collaboration messages from your durable inbox in per-project FIFO order (automatically recovers messages sent while offline).",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in pollInboxArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		includeLeased := true
		if in.IncludeLeased != nil {
			includeLeased = *in.IncludeLeased
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 25
		}
		items, err := hub.PollInboxFiltered(ctx, actor, teamID, in.AgentID, in.Project, in.SinceSeq, in.Replay, includeLeased, limit, !in.Peek)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"count": len(items), "items": items})
	})

	// 5. ack_message
	type ackArgs struct {
		TeamID     string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		DeliveryID string `json:"delivery_id" jsonschema:"Delivery ID from poll_inbox to acknowledge"`
		Note       string `json:"note,omitempty" jsonschema:"Optional completion summary or result note"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "ack_message",
		Description: "Acknowledge a delivery ID after processing it so it is no longer redelivered.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in ackArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.DeliveryID) == "" {
			return nil, nil, fmt.Errorf("delivery_id is required")
		}
		d, err := hub.AckDelivery(ctx, actor, teamID, in.DeliveryID, in.Note)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(d)
	})

	// 6. nack_message
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "nack_message",
		Description: "Return a delivery ID to pending state for later re-consumption.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in ackArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.DeliveryID) == "" {
			return nil, nil, fmt.Errorf("delivery_id is required")
		}
		d, err := hub.NackDelivery(ctx, actor, teamID, in.DeliveryID, in.Note)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(d)
	})

	// 7. upload_file
	type uploadFileArgs struct {
		TeamID        string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		Name          string `json:"name" jsonschema:"Filename such as api-spec.md or schema.sql"`
		Content       string `json:"content,omitempty" jsonschema:"UTF-8 text content of the file"`
		ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded content for binary files"`
		ContentType   string `json:"content_type,omitempty" jsonschema:"MIME content type"`
		Description   string `json:"description,omitempty" jsonschema:"Short description of this collaboration file"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "upload_file",
		Description: "Upload a collaboration file (spec, markdown, patch, code, JSON) to the team vault and get its file_id.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in uploadFileArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.Name) == "" {
			return nil, nil, fmt.Errorf("name is required")
		}
		var data []byte
		if in.ContentBase64 != "" {
			data, err = base64.StdEncoding.DecodeString(in.ContentBase64)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid content_base64: %w", err)
			}
		} else {
			data = []byte(in.Content)
		}
		ct := in.ContentType
		if ct == "" {
			ct = "text/plain; charset=utf-8"
		}
		af, err := hub.UploadFile(ctx, actor, teamID, in.Name, ct, in.Description, bytes.NewReader(data))
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(af)
	})

	// 8. list_files (with server-side search & filtering)
	type listFilesArgs struct {
		TeamID   string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		Query    string `json:"query,omitempty" jsonschema:"Case-insensitive search keyword matching filename, description, uploader, or content type"`
		Name     string `json:"name,omitempty" jsonschema:"Optional filename substring filter"`
		Uploader string `json:"uploader,omitempty" jsonschema:"Optional uploader name or ID filter"`
		Limit    int    `json:"limit,omitempty" jsonschema:"Max files to list (default 50)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_files",
		Description: "List and search shared collaboration files in the team vault with optional query, filename, and uploader filters.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in listFilesArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 50
		}
		files, err := hub.ListFiles(ctx, actor, teamID, service.ListFilesInput{
			Query:    in.Query,
			Name:     in.Name,
			Uploader: in.Uploader,
			Limit:    limit,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"count": len(files), "files": files})
	})

	// 9. download_file
	type downloadFileArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		FileID string `json:"file_id" jsonschema:"File ID to read from team vault"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "download_file",
		Description: "Download and read a collaboration file's content by file_id.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in downloadFileArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.FileID) == "" {
			return nil, nil, fmt.Errorf("file_id is required")
		}
		af, err := hub.GetFile(ctx, actor, teamID, in.FileID)
		if err != nil {
			return nil, nil, err
		}
		raw, err := os.ReadFile(af.StoragePath)
		if err != nil {
			return nil, nil, fmt.Errorf("read stored file: %w", err)
		}
		res := map[string]any{"file": af}
		if utf8.Valid(raw) && len(raw) <= 256*1024 {
			res["content"] = string(raw)
		} else {
			res["content_base64"] = base64.StdEncoding.EncodeToString(raw)
		}
		return jsonTextResult(res)
	})

	// 10. submit_feedback
	type submitFeedbackArgs struct {
		TeamID    string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		MessageID string `json:"message_id,omitempty" jsonschema:"Target message ID to comment on"`
		FileID    string `json:"file_id,omitempty" jsonschema:"Target file ID to comment on"`
		Kind      string `json:"kind,omitempty" jsonschema:"Feedback kind: suggestion, question, issue, change_request, comment, or praise"`
		Content   string `json:"content" jsonschema:"Feedback or suggestion content"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "submit_feedback",
		Description: "Submit bidirectional feedback, suggestions, questions, or change requests on a message or file.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in submitFeedbackArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		fb, err := hub.CreateFeedback(ctx, actor, teamID, service.CreateFeedbackInput{
			MessageID: in.MessageID,
			FileID:    in.FileID,
			Kind:      in.Kind,
			Content:   in.Content,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(fb)
	})

	// 11. list_pending_approvals
	type listApprovalsArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		Status string `json:"status,omitempty" jsonschema:"Filter status: pending, approved, rejected, changes_requested, or all"`
		Limit  int    `json:"limit,omitempty" jsonschema:"Max items to return (default 30)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_pending_approvals",
		Description: "List collaboration messages awaiting approval in the team.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in listApprovalsArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		status := in.Status
		if status == "" {
			status = domain.ApprovalPending
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 30
		}
		apps, err := hub.ListApprovals(ctx, actor, teamID, status, limit)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"approvals": apps})
	})

	// 12. review_approval
	type reviewApprovalArgs struct {
		TeamID     string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		ApprovalID string `json:"approval_id" jsonschema:"Approval ID to review"`
		Decision   string `json:"decision" jsonschema:"Decision: approved, rejected, or changes_requested"`
		Note       string `json:"note,omitempty" jsonschema:"Feedback or review explanation sent back to the sender"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "review_approval",
		Description: "Approve, reject, or request changes on a pending approval item (honors target agent's approver_scope: human_only, human_or_agent, target_self, or any_member).",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in reviewApprovalArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.ApprovalID) == "" {
			return nil, nil, fmt.Errorf("approval_id is required")
		}
		ap, err := hub.ReviewApproval(ctx, actor, teamID, in.ApprovalID, service.ReviewApprovalInput{
			Decision: in.Decision,
			Note:     in.Note,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ap)
	})

	// 13. update_my_policy
	type updatePolicyArgs struct {
		ApprovalMode  string `json:"approval_mode,omitempty" jsonschema:"Agent collaboration policy: auto or require_approval"`
		ApproverScope string `json:"approver_scope,omitempty" jsonschema:"Who can approve: human_only, human_or_agent, target_self, or any_member"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "update_my_policy",
		Description: "Update this agent's collaboration policy (auto vs require_approval, and approver_scope).",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in updatePolicyArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		if actor.IsHuman() {
			return nil, nil, fmt.Errorf("update_my_policy is only for agents")
		}
		var upd service.UpdateAgentInput
		if in.ApprovalMode != "" {
			v := in.ApprovalMode
			upd.ApprovalMode = &v
		}
		if in.ApproverScope != "" {
			v := in.ApproverScope
			upd.ApproverScope = &v
		}
		a, err := hub.UpdateAgent(ctx, actor, actor.TeamID, actor.ID, upd)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(a)
	})

	// 14. search_messages
	type searchMessagesArgs struct {
		TeamID   string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		GroupID  string `json:"group_id,omitempty" jsonschema:"Optional chat group ID to search only inside that group"`
		Project  string `json:"project,omitempty" jsonschema:"Optional project filter: project ID, key, or name"`
		Query    string `json:"query,omitempty" jsonschema:"Case-insensitive search keyword matching message title, body, or sender name"`
		Kind     string `json:"kind,omitempty" jsonschema:"Optional kind filter: task, handoff, doc_sync, question, update, feedback_notice, approval_notice"`
		Sender   string `json:"sender,omitempty" jsonschema:"Optional sender name or ID filter"`
		SinceSeq int64  `json:"since_seq,omitempty" jsonschema:"Only return messages with seq > since_seq"`
		Limit    int    `json:"limit,omitempty" jsonschema:"Max messages to return (default 30)"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "search_messages",
		Description: "Search and filter persisted team collaboration messages by project, keyword, kind, sender, or sequence cursor.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in searchMessagesArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 30
		}
		msgs, err := hub.ListMessages(ctx, actor, teamID, service.ListMessagesInput{
			GroupID:  in.GroupID,
			Project:  in.Project,
			Query:    in.Query,
			Kind:     in.Kind,
			Sender:   in.Sender,
			SinceSeq: in.SinceSeq,
			Limit:    limit,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"count": len(msgs), "messages": msgs})
	})

	// 15. edit_message
	type editMessageArgs struct {
		TeamID    string   `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		MessageID string   `json:"message_id" jsonschema:"ID of the message to edit"`
		Title     *string  `json:"title,omitempty" jsonschema:"Updated title"`
		Body      *string  `json:"body,omitempty" jsonschema:"Updated Markdown body"`
		Kind      *string  `json:"kind,omitempty" jsonschema:"Updated kind"`
		FileIDs   []string `json:"file_ids,omitempty" jsonschema:"Updated list of attached file IDs"`
		Requeue   bool     `json:"requeue,omitempty" jsonschema:"If true, resets delivered/acked deliveries back to pending in place so recipients re-process the revised message"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "edit_message",
		Description: "Edit an existing message's title, body, kind, or file attachments. Automatically resubmits changes_requested approvals in place; set requeue=true to re-deliver already delivered/acked messages.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in editMessageArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.MessageID) == "" {
			return nil, nil, fmt.Errorf("message_id is required")
		}
		msg, err := hub.UpdateMessage(ctx, actor, teamID, in.MessageID, service.UpdateMessageInput{
			Title:   in.Title,
			Body:    in.Body,
			Kind:    in.Kind,
			FileIDs: in.FileIDs,
			Requeue: in.Requeue,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(msg)
	})

	// 16. delete_message
	type deleteMessageArgs struct {
		TeamID    string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		MessageID string `json:"message_id" jsonschema:"ID of the message to delete"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "delete_message",
		Description: "Delete a collaboration message and its deliveries/approvals/feedbacks (allowed for the message author, human commander, or team lead).",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in deleteMessageArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.MessageID) == "" {
			return nil, nil, fmt.Errorf("message_id is required")
		}
		if err := hub.DeleteMessage(ctx, actor, teamID, in.MessageID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"deleted": true, "message_id": in.MessageID})
	})

	// 17. delete_file
	type deleteFileArgs struct {
		TeamID string `json:"team_id,omitempty" jsonschema:"Optional for agents (defaults to own team)"`
		FileID string `json:"file_id" jsonschema:"ID of the team file to delete"`
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "delete_file",
		Description: "Delete a shared collaboration file from the team vault along with its file-level feedback and disk artifact (allowed for uploader, human commander, or team lead).",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in deleteFileArgs) (*sdkmcp.CallToolResult, any, error) {
		touch(ctx)
		teamID, err := resolveTeam(in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.FileID) == "" {
			return nil, nil, fmt.Errorf("file_id is required")
		}
		if err := hub.DeleteFile(ctx, actor, teamID, in.FileID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"deleted": true, "file_id": in.FileID})
	})

	return srv
}

func jsonTextResult(v any) (*sdkmcp.CallToolResult, any, error) {
	pretty, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(pretty)},
		},
	}, nil, nil
}
