package main

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"
)

type held struct {
	at   time.Time
	data []byte
}

type Hub struct {
	mu       sync.Mutex
	delay    time.Duration
	queue    []held
	newest   []byte
	shown    []byte
	shownAt  time.Time
	source   string
	live     int
	games    int
	healthy  time.Time
	watchers map[chan struct{}]bool
}

type HubStatus struct {
	Source       string    `json:"source"`
	Healthy      bool      `json:"healthy"`
	DelaySeconds int       `json:"delaySeconds"`
	Games        int       `json:"games"`
	Live         int       `json:"live"`
	Screens      int       `json:"screens"`
	ChangedAt    time.Time `json:"changedAt"`
}

func newHub(delay time.Duration) *Hub {
	return &Hub{delay: delay, watchers: map[chan struct{}]bool{}}
}

func (h *Hub) publish(board *Board, source string, now time.Time) {
	data, err := json.Marshal(board)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.source, h.live, h.games, h.healthy = source, board.live(), len(board.Events), now
	if bytes.Equal(data, h.newest) {
		return
	}
	h.newest = data
	if h.shown == nil {
		h.show(data, now)
		return
	}
	h.queue = append(h.queue, held{now, data})
	h.release(now)
}

func (h *Hub) confirm(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.healthy = now
}

func (h *Hub) show(data []byte, now time.Time) {
	h.shown, h.shownAt = data, now
	for watcher := range h.watchers {
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) release(now time.Time) {
	due := 0
	for due < len(h.queue) && now.Sub(h.queue[due].at) >= h.delay {
		due++
	}
	for _, next := range h.queue[:due] {
		h.show(next.data, now)
	}
	h.queue = h.queue[due:]
}

func (h *Hub) tick(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.release(now)
}

func (h *Hub) setDelay(delay time.Duration, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.delay = delay
	h.release(now)
}

const staleAfter = 90 * time.Second

func (h *Hub) current(now time.Time) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shown, h.shown != nil && now.Sub(h.healthy) < staleAfter
}

func (h *Hub) watch() (chan struct{}, func()) {
	watcher := make(chan struct{}, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.watchers[watcher] = true
	return watcher, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.watchers, watcher)
	}
}

func (h *Hub) status(now time.Time) HubStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return HubStatus{
		Source:       h.source,
		Healthy:      h.shown != nil && now.Sub(h.healthy) < staleAfter,
		DelaySeconds: int(h.delay / time.Second),
		Games:        h.games,
		Live:         h.live,
		Screens:      len(h.watchers),
		ChangedAt:    h.shownAt,
	}
}
