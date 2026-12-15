package mcp

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/arbor/backend/internal/broker"
	"github.com/songsong/arbor/backend/internal/domain"
	"github.com/songsong/arbor/backend/internal/service"
)

const (
	ResourceInboxPending     = "arbor://inbox/pending"
	ResourceApprovalsPending = "arbor://approvals/pending"
)

func IsSupportedResourceURI(uri string) bool {
	return uri == ResourceInboxPending || uri == ResourceApprovalsPending
}

type registeredServer struct {
	srv   *sdkmcp.Server
	actor domain.Actor
}

// PushRouter bridges Arbor Broker events to subscribed MCP Server sessions via notifications/resources/updated.
type PushRouter struct {
	hub *service.Hub
	sub *broker.Subscriber

	mu      sync.RWMutex
	servers map[*sdkmcp.Server]registeredServer

	cancel context.CancelFunc
	once   sync.Once
}

func NewPushRouter(hub *service.Hub) *PushRouter {
	ctx, cancel := context.WithCancel(context.Background())
	r := &PushRouter{
		hub:     hub,
		sub:     hub.Broker().Subscribe(""),
		servers: make(map[*sdkmcp.Server]registeredServer),
		cancel:  cancel,
	}
	go r.loop(ctx)
	return r
}

func (r *PushRouter) Close() {
	r.once.Do(func() {
		r.cancel()
		r.hub.Broker().Unsubscribe(r.sub)
	})
}

func (r *PushRouter) Register(srv *sdkmcp.Server, actor domain.Actor) {
	if r == nil || srv == nil {
		return
	}
	r.mu.Lock()
	r.servers[srv] = registeredServer{srv: srv, actor: actor}
	r.mu.Unlock()
}

func (r *PushRouter) Unregister(srv *sdkmcp.Server) {
	if r == nil || srv == nil {
		return
	}
	r.mu.Lock()
	delete(r.servers, srv)
	r.mu.Unlock()
}

func (r *PushRouter) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-r.sub.Ch:
			if !ok {
				return
			}
			r.handleEvent(ev)
		}
	}
}

func (r *PushRouter) handleEvent(ev domain.Event) {
	switch ev.Type {
	case "message.created":
		var msg domain.Message
		if decodePayload(ev.Payload, &msg) {
			inboxTargets := make(map[string]struct{})
			for _, d := range msg.Deliveries {
				if d.Status == domain.DeliveryPending {
					inboxTargets[d.RecipientAgentID] = struct{}{}
				}
			}
			for agentID := range inboxTargets {
				r.notifyAgent(ev.TeamID, agentID, ResourceInboxPending)
			}
		}

	case "delivery.acked", "delivery.nacked", "delivery.requeued":
		var d domain.Delivery
		if decodePayload(ev.Payload, &d) && d.RecipientAgentID != "" {
			r.notifyAgent(ev.TeamID, d.RecipientAgentID, ResourceInboxPending)
		}

	case "message.deleted":
		r.notifyTeam(ev.TeamID, ResourceInboxPending)
		r.notifyTeam(ev.TeamID, ResourceApprovalsPending)

	case "approval.created":
		var ap domain.Approval
		if decodePayload(ev.Payload, &ap) {
			r.notifyApprovalWatchers(&ap)
		} else {
			r.notifyTeam(ev.TeamID, ResourceApprovalsPending)
		}

	case "approval.updated":
		var ap domain.Approval
		if decodePayload(ev.Payload, &ap) {
			r.notifyApprovalWatchers(&ap)
			if (ap.Status == domain.ApprovalApproved || ap.Status == domain.ApprovalRejected) && ap.TargetAgentID != "" {
				r.notifyAgent(ev.TeamID, ap.TargetAgentID, ResourceInboxPending)
			}
		} else {
			r.notifyTeam(ev.TeamID, ResourceApprovalsPending)
		}

	case "approval.deleted":
		// Let approval subscribers refetch their (privacy-filtered) pending list.
		r.notifyTeam(ev.TeamID, ResourceApprovalsPending)
	}
}

func (r *PushRouter) notifyAgent(teamID, agentID, uri string) {
	r.mu.RLock()
	targets := make([]*sdkmcp.Server, 0, 2)
	for _, rs := range r.servers {
		if rs.actor.IsHuman() {
			targets = append(targets, rs.srv)
			continue
		}
		if rs.actor.TeamID == teamID && rs.actor.ID == agentID {
			targets = append(targets, rs.srv)
		}
	}
	r.mu.RUnlock()

	for _, srv := range targets {
		go pushResourceUpdated(srv, uri)
	}
}

func (r *PushRouter) notifyApprovalWatchers(ap *domain.Approval) {
	r.mu.RLock()
	targets := make([]*sdkmcp.Server, 0, 4)
	for _, rs := range r.servers {
		if r.hub.CanViewApproval(context.Background(), rs.actor, ap) {
			targets = append(targets, rs.srv)
		}
	}
	r.mu.RUnlock()

	for _, srv := range targets {
		go pushResourceUpdated(srv, ResourceApprovalsPending)
	}
}

func (r *PushRouter) notifyTeam(teamID, uri string) {
	r.mu.RLock()
	targets := make([]*sdkmcp.Server, 0, 4)
	for _, rs := range r.servers {
		if rs.actor.IsHuman() || rs.actor.TeamID == teamID {
			targets = append(targets, rs.srv)
		}
	}
	r.mu.RUnlock()

	for _, srv := range targets {
		go pushResourceUpdated(srv, uri)
	}
}

func pushResourceUpdated(srv *sdkmcp.Server, uri string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.ResourceUpdated(ctx, &sdkmcp.ResourceUpdatedNotificationParams{URI: uri})
}

func decodePayload(payload any, dst any) bool {
	if payload == nil {
		return false
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}
