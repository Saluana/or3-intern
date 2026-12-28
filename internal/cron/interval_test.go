package cron

import (
	"testing"
	"time"
)

func TestEveryScheduleHonorsMillisecondInterval(t *testing.T) {
	svc, _ := makeService(t)
	mustStartService(t, svc)
	defer svc.Stop()
	job := CronJob{ID: "fractional", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: 1500}}
	mustAddJob(t, svc, job)

	start := time.UnixMilli(1700000000250)
	schedule := svc.c.Entry(svc.entries[job.ID]).Schedule
	next := schedule.Next(start)
	if got := next.Sub(start); got != 1500*time.Millisecond {
		t.Fatalf("first delay = %s, want 1.5s", got)
	}
	if got := schedule.Next(next).Sub(next); got != 1500*time.Millisecond {
		t.Fatalf("recurrence = %s, want 1.5s", got)
	}
}

func TestEveryScheduleRejectsDurationOverflow(t *testing.T) {
	if err := ValidateSchedule(CronSchedule{Kind: KindEvery, EveryMS: 1<<63 - 1}); err == nil {
		t.Fatal("expected unrepresentable interval to be rejected")
	}
}
