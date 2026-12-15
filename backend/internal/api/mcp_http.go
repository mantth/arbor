package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/songsong/arbor/backend/internal/domain"
	arbormcp "github.com/songsong/arbor/backend/internal/mcp"
)

// sseStatusWriter wraps http.ResponseWriter + http.Flusher so we only mark an agent's SSE stream online
// once the MCP StreamableHTTPHandler accepts the GET stream with HTTP 200 (avoiding online/offline flicker on 404).
type sseStatusWriter struct {
	http.ResponseWriter
	onAccepted func()
	once       sync.Once
	accepted   bool
}

func (w *sseStatusWriter) WriteHeader(code int) {
	if code == http.StatusOK {
		w.once.Do(func() {
			w.accepted = true
			if w.onAccepted != nil {
				w.onAccepted()
			}
		})
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *sseStatusWriter) Write(p []byte) (int, error) {
	w.once.Do(func() {
		w.accepted = true
		if w.onAccepted != nil {
			w.onAccepted()
		}
	})
	return w.ResponseWriter.Write(p)
}

func (w *sseStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *sseStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) newMCPForActor(actor domain.Actor) *sdkmcp.Server {
	if s.supervisor != nil {
		return arbormcp.NewServerWithWaker(s.hub, actor, s.supervisor, s.mcpRouter)
	}
	return arbormcp.NewServer(s.hub, actor, s.mcpRouter)
}

func (s *Server) newMCPHTTPHandler() gin.HandlerFunc {
	sdkHandler := sdkmcp.NewStreamableHTTPHandler(
		func(r *http.Request) *sdkmcp.Server {
			actor := actorFromCtx(r.Context())
			if actor.ID == "" {
				return nil
			}
			return s.newMCPForActor(actor)
		},
		&sdkmcp.StreamableHTTPOptions{
			SessionTimeout:  2 * time.Hour,
			StreamKeepAlive: 20 * time.Second,
			EventStore:      sdkmcp.NewMemoryEventStore(nil),
		},
	)

	// Wrap the official Streamable HTTP handler with real-time presence tracking:
	// - GET /mcp (Standalone SSE stream): keeps agent online for the full stream lifetime and marks offline immediately on disconnect.
	// - POST /mcp (initialize / tools / resources / subscribe): refreshes heartbeat TTL.
	// - DELETE /mcp (session close): marks agent offline immediately if no other persistent streams remain.
	return func(c *gin.Context) {
		actor := actorFromGin(c)
		if actor.IsHuman() || actor.Agent == nil {
			sdkHandler.ServeHTTP(c.Writer, c.Request)
			return
		}

		switch c.Request.Method {
		case http.MethodGet:
			stopKeepalive := make(chan struct{})
			var stopOnce sync.Once
			stop := func() { stopOnce.Do(func() { close(stopKeepalive) }) }

			sw := &sseStatusWriter{
				ResponseWriter: c.Writer,
				onAccepted: func() {
					s.hub.ConnectAgentStream(c.Request.Context(), actor)
					go func() {
						ticker := time.NewTicker(20 * time.Second)
						defer ticker.Stop()
						for {
							select {
							case <-stopKeepalive:
								return
							case <-c.Request.Context().Done():
								return
							case <-ticker.C:
								_, _ = s.hub.Heartbeat(context.Background(), actor)
							}
						}
					}()
				},
			}
			defer func() {
				stop()
				if sw.accepted {
					s.hub.DisconnectAgentStream(actor, "mcp_sse_closed")
				}
			}()
			sdkHandler.ServeHTTP(sw, c.Request)

		case http.MethodDelete:
			sdkHandler.ServeHTTP(c.Writer, c.Request)
			_ = s.hub.MarkAgentOffline(context.Background(), actor, "mcp_session_closed")

		default:
			_, _ = s.hub.Heartbeat(c.Request.Context(), actor)
			sdkHandler.ServeHTTP(c.Writer, c.Request)
		}
	}
}

// newMCPStatelessHTTPHandler exposes a sessionless (Stateless: true) Streamable HTTP MCP endpoint
// for MCP 2026-07-28 (SEP-2567 / SEP-2575) clients using POST subscriptions/listen without Mcp-Session-Id.
func (s *Server) newMCPStatelessHTTPHandler() gin.HandlerFunc {
	sdkHandler := sdkmcp.NewStreamableHTTPHandler(
		func(r *http.Request) *sdkmcp.Server {
			actor := actorFromCtx(r.Context())
			if actor.ID == "" {
				return nil
			}
			return s.newMCPForActor(actor)
		},
		&sdkmcp.StreamableHTTPOptions{
			Stateless:       true,
			StreamKeepAlive: 20 * time.Second,
		},
	)

	return func(c *gin.Context) {
		actor := actorFromGin(c)
		if !actor.IsHuman() && actor.Agent != nil {
			_, _ = s.hub.Heartbeat(c.Request.Context(), actor)
		}
		sdkHandler.ServeHTTP(c.Writer, c.Request)
	}
}
