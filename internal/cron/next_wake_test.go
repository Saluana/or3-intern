package cron

import (
	"testing"
	"time"
)

func TestManualRunKeepsIntervalDeadline(t *testing.T) {
	svc, _ := makeService(t)
	mustStartService(t, svc)
	defer svc.Stop()
	mustAddJob(t, svc, CronJob{ID: "hourly", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: time.Hour.Milliseconds()}})
	deadline := svc.c.Entry(svc.entries["hourly"]).Next
	svc.now = func() time.Time { return deadline.Add(-10 * time.Minute) }
	mustRunNow(t, svc, "hourly", false)
	status, err := svc.Status()
	if err != nil {
		t.Fatal(err)
	}
	next, _ := status["next_wake_at_ms"].(*int64)
	if next == nil {
		t.Fatal("missing next wake")
	}
	if *next != deadline.UnixMilli() {
		t.Fatalf("manual run changed reported deadline: got %v, want %v", time.UnixMilli(*next), deadline)
	}
}
