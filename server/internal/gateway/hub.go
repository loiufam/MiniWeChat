package gateway

import (
	"sync"

	"go.uber.org/zap"
)

// Hub 连接管理中心：connID / userID 双索引（一个用户允许多端多连接）
type Hub struct {
	lg *zap.Logger

	mu      sync.RWMutex
	clients map[string]*Client
	byUser  map[uint64]map[*Client]struct{}

	register   chan *Client
	unregister chan *Client
	done       chan struct{}
	closeOnce  sync.Once

	// OnUnregister 连接移除后的回调（清理 Redis 在线状态等）
	OnUnregister func(c *Client)
}

func NewHub(lg *zap.Logger) *Hub {
	return &Hub{
		lg:         lg,
		clients:    make(map[string]*Client),
		byUser:     make(map[uint64]map[*Client]struct{}),
		register:   make(chan *Client),
		unregister: make(chan *Client),
		done:       make(chan struct{}),
	}
}

func (h *Hub) Run() {
	for {
		select {
		case c := <-h.register:
			h.mu.Lock()
			h.clients[c.id] = c
			if c.userID != 0 {
				if h.byUser[c.userID] == nil {
					h.byUser[c.userID] = make(map[*Client]struct{})
				}
				h.byUser[c.userID][c] = struct{}{}
			}
			h.mu.Unlock()
			h.lg.Info("ws client registered",
				zap.String("connId", c.id), zap.Uint64("userId", c.userID), zap.Int("online", h.Count()))
		case c := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[c.id]; ok {
				delete(h.clients, c.id)
				if set, ok := h.byUser[c.userID]; ok {
					delete(set, c)
					if len(set) == 0 {
						delete(h.byUser, c.userID)
					}
				}
				close(c.send)
			}
			h.mu.Unlock()
			h.lg.Info("ws client unregistered",
				zap.String("connId", c.id), zap.Uint64("userId", c.userID), zap.Int("online", h.Count()))
			if h.OnUnregister != nil {
				h.OnUnregister(c)
			}
		case <-h.done:
			return
		}
	}
}

func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// SendToUser 向某用户的所有在线连接投递事件（M2 消息推送使用）
func (h *Hub) SendToUser(userID uint64, env Envelope) {
	h.mu.RLock()
	var targets []*Client
	for c := range h.byUser[userID] {
		targets = append(targets, c)
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.Send(env)
	}
}

// IsOnline 用户是否有在线连接
func (h *Hub) IsOnline(userID uint64) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.byUser[userID]) > 0
}

// Close 关闭所有连接（进程退出时调用）
func (h *Hub) Close() {
	h.closeOnce.Do(func() {
		close(h.done)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, c := range h.clients {
			_ = c.conn.Close()
		}
	})
}
