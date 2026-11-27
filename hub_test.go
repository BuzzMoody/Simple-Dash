package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEncodeFrame(t *testing.T) {
	tests := []struct {
		event, data, want string
	}{
		{"widgets", `{"a":1}`, "event: widgets\ndata: {\"a\":1}\n\n"},
		{"", "x", "data: x\n\n"},
		{"note", "line1\nline2\r\n", "event: note\ndata: line1\ndata: line2\n\n"},
		{"empty", "", "event: empty\ndata: \n\n"},
	}
	for _, tt := range tests {
		if got := string(encodeFrame(tt.event, []byte(tt.data))); got != tt.want {
			t.Errorf("encodeFrame(%q, %q) = %q, want %q", tt.event, tt.data, got, tt.want)
		}
	}
}

func TestClientHubConcurrency(t *testing.T) {
	hub := newClientHub()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			c := hub.Register()
			hub.Broadcast(frame("data: hello\n\n"))
			hub.Unregister(c)
		}()
		go func() {
			defer wg.Done()
			hub.Broadcast(frame("data: services\n\n"))
		}()
	}
	wg.Wait()
	if n := hub.ClientCount(); n != 0 {
		t.Errorf("%d clients left registered", n)
	}
}

func TestClientHubEvictsSlowClient(t *testing.T) {
	hub := newClientHub()
	slow, fast := hub.Register(), hub.Register()
	var drained atomic.Int64

	evicted := 0
	for range clientBuffer + 1 {
		evicted += hub.Broadcast(frame("data: x\n\n"))
		<-fast.ch // the fast client keeps up; the slow one never reads
		drained.Add(1)
	}
	if evicted != 1 {
		t.Errorf("evicted %d clients, want 1 (only the one that never reads)", evicted)
	}
	select {
	case <-slow.evict:
	case <-time.After(time.Second):
		t.Fatal("slow client was not evicted")
	}
	select {
	case <-fast.evict:
		t.Error("a client that keeps up must not be evicted")
	default:
	}
	// Evicting twice must not panic (close of closed channel).
	hub.Broadcast(frame("data: again\n\n"))
}
