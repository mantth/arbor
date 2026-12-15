package broker

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/songsong/arbor/backend/internal/domain"
)

const redisChannel = "arbor:events"

type Subscriber struct {
	TeamID string // empty means all teams (Human Commander view)
	Ch     chan domain.Event
}

type agentMeta struct {
	teamID string
	name   string
}

type Broker struct {
	mu                sync.RWMutex
	subs              map[*Subscriber]struct{}
	onlineUntil       map[string]time.Time
	activeConns       map[string]int
	explicitOfflineAt map[string]time.Time
	meta              map[string]agentMeta
	onlineTTL         time.Duration

	rdb    *redis.Client
	cancel context.CancelFunc
}

func New(redisURL string, onlineTTL time.Duration) *Broker {
	if onlineTTL <= 0 {
		onlineTTL = 45 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &Broker{
		subs:              make(map[*Subscriber]struct{}),
		onlineUntil:       make(map[string]time.Time),
		activeConns:       make(map[string]int),
		explicitOfflineAt: make(map[string]time.Time),
		meta:              make(map[string]agentMeta),
		onlineTTL:         onlineTTL,
		cancel:            cancel,
	}

	if redisURL != "" {
		opt, err := redis.ParseURL(redisURL)
		if err != nil {
			log.Printf("[broker] invalid REDIS_URL (%v), falling back to in-memory broker", err)
		} else {
			rdb := redis.NewClient(opt)
			pingCtx, pingCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := rdb.Ping(pingCtx).Err(); err != nil {
				log.Printf("[broker] redis ping failed (%v), falling back to in-memory broker", err)
				_ = rdb.Close()
			} else {
				log.Printf("[broker] connected to Redis Pub/Sub at %s", opt.Addr)
				b.rdb = rdb
				go b.listenRedis(ctx)
			}
			pingCancel()
		}
	}

	go b.sweepExpiredPresence(ctx)
	return b
}

func (b *Broker) Backend() string {
	if b.rdb != nil {
		return "redis"
	}
	return "memory"
}

func (b *Broker) Close() {
	if b.cancel != nil {
		b.cancel()
	}
	if b.rdb != nil {
		_ = b.rdb.Close()
	}
}

func (b *Broker) Subscribe(teamID string) *Subscriber {
	sub := &Subscriber{
		TeamID: teamID,
		Ch:     make(chan domain.Event, 64),
	}
	b.mu.Lock()
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	return sub
}

func (b *Broker) Unsubscribe(sub *Subscriber) {
	b.mu.Lock()
	if _, ok := b.subs[sub]; ok {
		delete(b.subs, sub)
		close(sub.Ch)
	}
	b.mu.Unlock()
}

func (b *Broker) Publish(ev domain.Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if b.rdb != nil {
		data, err := json.Marshal(ev)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err = b.rdb.Publish(ctx, redisChannel, data).Err()
			cancel()
			if err == nil {
				return
			}
			log.Printf("[broker] redis publish error (%v), falling back to local dispatch", err)
		}
	}
	b.dispatchLocal(ev)
}

func (b *Broker) dispatchLocal(ev domain.Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for sub := range b.subs {
		if sub.TeamID != "" && ev.TeamID != "" && sub.TeamID != ev.TeamID {
			continue
		}
		select {
		case sub.Ch <- ev:
		default:
			// Drop slow subscriber event instead of blocking publishers.
		}
	}
}

func (b *Broker) listenRedis(ctx context.Context) {
	pubsub := b.rdb.Subscribe(ctx, redisChannel)
	defer pubsub.Close()
	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			var ev domain.Event
			if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
				continue
			}
			b.dispatchLocal(ev)
		}
	}
}

// MarkOnline refreshes an agent's presence TTL and returns true if it transitioned from offline -> online.
func (b *Broker) MarkOnline(agentID, teamID, name string) bool {
	now := time.Now().UTC()
	b.mu.Lock()
	wasOnline := b.isOnlineLocked(agentID, now)
	b.onlineUntil[agentID] = now.Add(b.onlineTTL)
	delete(b.explicitOfflineAt, agentID)
	if teamID != "" || name != "" {
		b.meta[agentID] = agentMeta{teamID: teamID, name: name}
	}
	b.mu.Unlock()

	b.setRedisPresence(agentID)
	return !wasOnline
}

// AcquireConn registers a live persistent stream (WebSocket or MCP SSE) for an agent.
func (b *Broker) AcquireConn(agentID, teamID, name string) bool {
	now := time.Now().UTC()
	b.mu.Lock()
	wasOnline := b.isOnlineLocked(agentID, now)
	b.activeConns[agentID]++
	b.onlineUntil[agentID] = now.Add(b.onlineTTL)
	delete(b.explicitOfflineAt, agentID)
	if teamID != "" || name != "" {
		b.meta[agentID] = agentMeta{teamID: teamID, name: name}
	}
	b.mu.Unlock()

	b.setRedisPresence(agentID)
	return !wasOnline
}

// ReleaseConn unregisters a persistent stream; if no streams remain, marks offline immediately.
func (b *Broker) ReleaseConn(agentID string) (becameOffline bool, teamID, name string) {
	now := time.Now().UTC()
	b.mu.Lock()
	if c := b.activeConns[agentID]; c > 1 {
		b.activeConns[agentID] = c - 1
		b.mu.Unlock()
		return false, "", ""
	}
	delete(b.activeConns, agentID)
	delete(b.onlineUntil, agentID)
	b.explicitOfflineAt[agentID] = now
	m := b.meta[agentID]
	b.mu.Unlock()

	b.delRedisPresence(agentID)
	return true, m.teamID, m.name
}

// MarkOffline explicitly marks an agent offline (e.g. graceful CLI/MCP exit) if no active streams remain.
func (b *Broker) MarkOffline(agentID string) (becameOffline bool, teamID, name string) {
	now := time.Now().UTC()
	b.mu.Lock()
	if b.activeConns[agentID] > 0 {
		b.mu.Unlock()
		return false, "", ""
	}
	wasOnline := b.isOnlineLocked(agentID, now)
	delete(b.onlineUntil, agentID)
	b.explicitOfflineAt[agentID] = now
	m := b.meta[agentID]
	b.mu.Unlock()

	b.delRedisPresence(agentID)
	return wasOnline, m.teamID, m.name
}

func (b *Broker) IsOnline(agentID string, lastSeen *time.Time) bool {
	now := time.Now().UTC()
	b.mu.RLock()
	if b.activeConns[agentID] > 0 {
		b.mu.RUnlock()
		return true
	}
	if until, ok := b.onlineUntil[agentID]; ok && now.Before(until) {
		b.mu.RUnlock()
		return true
	}
	offAt, hasExplicitOff := b.explicitOfflineAt[agentID]
	b.mu.RUnlock()

	if hasExplicitOff && (lastSeen == nil || !lastSeen.After(offAt)) {
		return false
	}
	if b.rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		n, err := b.rdb.Exists(ctx, "arbor:presence:"+agentID).Result()
		cancel()
		if err == nil && n > 0 {
			return true
		}
	}
	if lastSeen != nil && now.Sub(*lastSeen) < b.onlineTTL {
		return true
	}
	return false
}

func (b *Broker) isOnlineLocked(agentID string, now time.Time) bool {
	if b.activeConns[agentID] > 0 {
		return true
	}
	if until, ok := b.onlineUntil[agentID]; ok && now.Before(until) {
		return true
	}
	return false
}

// sweepExpiredPresence periodically detects TTL expirations and broadcasts offline events in real time.
func (b *Broker) sweepExpiredPresence(ctx context.Context) {
	interval := 5 * time.Second
	if b.onlineTTL < 10*time.Second {
		interval = b.onlineTTL / 2
		if interval < 100*time.Millisecond {
			interval = 100 * time.Millisecond
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.expireStale(time.Now().UTC())
		}
	}
}

func (b *Broker) expireStale(now time.Time) {
	type expiredItem struct {
		agentID string
		teamID  string
		name    string
	}
	var expired []expiredItem

	b.mu.Lock()
	for agentID, until := range b.onlineUntil {
		if b.activeConns[agentID] > 0 {
			continue
		}
		if now.After(until) {
			delete(b.onlineUntil, agentID)
			b.explicitOfflineAt[agentID] = now
			m := b.meta[agentID]
			expired = append(expired, expiredItem{
				agentID: agentID,
				teamID:  m.teamID,
				name:    m.name,
			})
		}
	}
	b.mu.Unlock()

	for _, it := range expired {
		b.delRedisPresence(it.agentID)
		if it.teamID != "" {
			b.Publish(domain.Event{
				Type:   "agent.presence",
				TeamID: it.teamID,
				Payload: map[string]any{
					"agent_id": it.agentID,
					"name":     it.name,
					"online":   false,
					"reason":   "ttl_expired",
				},
			})
		}
	}
}

func (b *Broker) setRedisPresence(agentID string) {
	if b.rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = b.rdb.Set(ctx, "arbor:presence:"+agentID, "1", b.onlineTTL).Err()
	cancel()
}

func (b *Broker) delRedisPresence(agentID string) {
	if b.rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = b.rdb.Del(ctx, "arbor:presence:"+agentID).Err()
	cancel()
}
