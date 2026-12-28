package main

import (
	"or3-intern/internal/bus"
	"or3-intern/internal/heartbeat"
	"testing"
)

func TestWorkerReleasesHeartbeatAfterDispatchFailure(t *testing.T) {
	events := bus.New(1)
	workers := runWorkers(t.Context(), events, nil, 1, nil, nil, nil, nil)
	calls := 0
	meta := map[string]any{heartbeat.MetaKeyDone: func() { calls++ }}
	if !events.Publish(bus.Event{Type: bus.EventHeartbeat, Channel: heartbeat.DefaultChannel, Message: heartbeat.SeedMessage, Meta: meta}) {
		events.Close()
		workers.Wait()
		t.Fatal("heartbeat was not queued")
	}
	events.Close()
	workers.Wait()
	if calls != 1 {
		t.Fatalf("completion callback ran %d times, want once", calls)
	}
	if _, ok := meta[heartbeat.MetaKeyDone]; !ok {
		t.Fatal("worker modified shared event metadata")
	}
}
