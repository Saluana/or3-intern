package cron

import (
	"testing"
	"time"
)

func TestCronTimezoneAppliedOnce(t *testing.T) {
	svc, _ := makeService(t)
	mustStartService(t, svc)
	defer svc.Stop()
	schedule := CronSchedule{Kind: KindCron, Expr: "CRON_TZ=UTC 0 9 * * *", TZ: "UTC"}
	mustAddJob(t, svc, CronJob{ID: "daily", Enabled: true, Schedule: schedule})
	entry := svc.c.Entry(svc.entries["daily"])
	if !entry.Valid() {
		t.Fatal("accepted schedule has no active entry")
	}
	now := time.Date(2026, 1, 3, 8, 0, 0, 0, time.UTC)
	next := nextRunMS(schedule, now)
	if next == nil || *next != entry.Schedule.Next(now).UnixMilli() {
		t.Fatal("reported wake time disagrees with scheduler")
	}
}
