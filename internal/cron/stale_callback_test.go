package cron

import (
	"context"
	"testing"
	"time"
)

func TestQueuedCallbacksCannotRunRescheduledJob(t *testing.T) {
	svc, _ := makeService(t)
	var callbacks []func()
	svc.after = func(_ time.Duration, fn func()) scheduledTimer {
		callbacks = append(callbacks, fn)
		return stubScheduledTimer{}
	}
	runs := 0
	svc.runner = func(context.Context, CronJob) (RunResult, error) { runs++; return RunResult{}, nil }
	mustStartService(t, svc)
	defer svc.Stop()
	job := CronJob{ID: "reminder", Enabled: true, Schedule: CronSchedule{Kind: KindAt, AtMS: time.Now().Add(time.Hour).UnixMilli()}, Payload: testRunnerRunPayload("reminder")}
	mustAddJob(t, svc, job)
	job.Schedule.AtMS += time.Hour.Milliseconds()
	if _, err := svc.Update(job.ID, job); err != nil {
		t.Fatal(err)
	}
	// Stop cannot recall a callback already waiting for the scheduler lock.
	callbacks[0]()
	svc.Stop()
	mustStartService(t, svc)
	if len(callbacks) != 3 {
		t.Fatalf("got %d timer callbacks", len(callbacks))
	}
	callbacks[1]()
	if runs != 0 {
		t.Errorf("%d obsolete callbacks dispatched a job", runs)
	}
	callbacks[2]()
	if runs != 1 {
		t.Errorf("expected only the current callback to run, got %d runs", runs)
	}
}
