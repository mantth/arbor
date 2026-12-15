package api

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/songsong/arbor/backend/internal/domain"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func (s *Server) handleWS(c *gin.Context) {
	actor := actorFromGin(c)
	teamID := c.Query("team_id")
	if !actor.IsHuman() {
		teamID = actor.TeamID
	} else if teamID != "" {
		if err := s.hub.AssertTeamAccess(actor, teamID); err != nil {
			writeServiceError(c, err)
			return
		}
	}

	conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	sub := s.hub.Broker().Subscribe(teamID)
	defer s.hub.Broker().Unsubscribe(sub)

	if !actor.IsHuman() {
		s.hub.ConnectAgentStream(context.Background(), actor)
		defer s.hub.DisconnectAgentStream(actor, "ws_closed")
	}

	// Send initial hello event.
	_ = conn.WriteJSON(domain.Event{
		Type:   "connected",
		TeamID: teamID,
		Payload: map[string]any{
			"actor_type": actor.Type,
			"actor_id":   actor.ID,
			"actor_name": actor.Name,
		},
		Timestamp: time.Now().UTC(),
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			if !actor.IsHuman() {
				_, _ = s.hub.Heartbeat(context.Background(), actor)
			}
		}
	}()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case ev, ok := <-sub.Ch:
			if !ok {
				return
			}
			if !s.hub.CanActorSeeEvent(context.Background(), actor, ev) {
				continue
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(ev); err != nil {
				return
			}
		case <-ticker.C:
			if !actor.IsHuman() {
				_, _ = s.hub.Heartbeat(context.Background(), actor)
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
