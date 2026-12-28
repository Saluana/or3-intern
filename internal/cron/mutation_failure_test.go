package cron

import (
	"path/filepath"
	"testing"
)

func TestFailedMutationKeepsOriginalSchedule(t *testing.T) {
	svc, _ := makeService(t)
	svc.path = filepath.Join(t.TempDir(), "jobs.sqlite")
	mustStartService(t, svc)
	defer svc.Stop()

	job := CronJob{ID: "daily", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: 60000}, Payload: testRunnerRunPayload("check")}
	mustAddJob(t, svc, job)
	original := svc.entries[job.ID]
	db, err := svc.openSQLite()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, op := range []string{"UPDATE", "DELETE"} {
		if _, err := db.Exec("CREATE TRIGGER fail_" + op + " BEFORE " + op + " ON cron_jobs BEGIN SELECT RAISE(ABORT, 'write failed'); END"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected write failure")
		}
		if !svc.c.Entry(original).Valid() {
			t.Error("failed write removed the original schedule")
		}
	}

	job.Schedule.EveryMS = 120000
	_, err = svc.Update(job.ID, job)
	check(err)
	_, err = svc.SetEnabled(job.ID, false)
	check(err)
	_, err = svc.Remove(job.ID)
	check(err)
}
