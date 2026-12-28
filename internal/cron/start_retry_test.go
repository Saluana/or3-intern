package cron

import (
	"os"
	"testing"
)

func TestStartRetriesAfterStoreRepair(t *testing.T) {
	svc, path := makeService(t)
	defer svc.Stop()
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(); err == nil {
		t.Fatal("expected corrupt store to prevent startup")
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	mustAddJob(t, New(path, svc.runner), CronJob{ID: "retry", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: 60000}})
	mustStartService(t, svc)
	if len(svc.c.Entries()) != 1 {
		t.Fatal("retry did not arm the persisted job")
	}
}
