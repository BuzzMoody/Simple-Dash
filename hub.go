package main

import (
	"bytes"
	"sync"
)

// frame is one encoded SSE message. It is built once per broadcast and shared read-only by every client.
type frame []byte

var (
	pingFrame  = frame(": ping\n\n")
	retryFrame = frame("retry: 3000\n\n") // the browser's automatic reconnect delay
)

// encodeFrame builds a spec-correct SSE frame: each line of data gets its own "data:" field, so a payload containing
// newlines can never break the framing.
func encodeFrame(event string, data []byte) frame {
	var b bytes.Buffer
	b.Grow(len(event) + len(data) + 16)
	if event != "" {
		b.WriteString("event: ")
		b.WriteString(event)
		b.WriteByte('\n')
	}
	if len(data) == 0 {
		b.WriteString("data: \n")
	}
	for line := range bytes.Lines(data) {
		b.WriteString("data: ")
		b.Write(bytes.TrimRight(line, "\r\n"))
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return b.Bytes()
}

const clientBuffer = 16

// sseClient is one connected stream. ch is never closed (so a send can never panic); evict is closed by the hub when
// the client falls behind, which makes the handler return and the browser reconnect for a fresh snapshot.
type sseClient struct {
	ch    chan frame
	evict chan struct{}
	once  sync.Once
}

func (c *sseClient) evictNow() { c.once.Do(func() { close(c.evict) }) }

type ClientHub struct {
	mu      sync.RWMutex
	clients map[*sseClient]struct{}
}

func newClientHub() *ClientHub {
	return &ClientHub{clients: make(map[*sseClient]struct{})}
}

func (h *ClientHub) Register() *sseClient {
	c := &sseClient{ch: make(chan frame, clientBuffer), evict: make(chan struct{})}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *ClientHub) Unregister(c *sseClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// Broadcast never blocks. A client whose buffer is full is evicted rather than silently missing the frame, so every
// stream is either complete or forced to resync. It returns how many clients were evicted.
func (h *ClientHub) Broadcast(f frame) (evicted int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c.ch <- f:
		default:
			c.evictNow()
			evicted++
		}
	}
	return evicted
}

func (h *ClientHub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
