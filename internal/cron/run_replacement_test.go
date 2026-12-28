package cron

import (
	"context"
	"testing"
)

func TestRunNowDoesNotConsumeReplacementJob(t *testing.T) {
	svc, _ := makeService(t)
	mustStartService(t, svc)
	defer svc.Stop()
	mustAddJob(t, svc, CronJob{ID: "job", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: 60000}})
	svc.runner = func(_ context.Context, job CronJob) (RunResult, error) {
		replacement := CronJob{
			Enabled:        true,
			DeleteAfterRun: true,
			Schedule:       CronSchedule{Kind: KindEvery, EveryMS: 120000},
			Payload:        testRunnerRunPayload("new task"),
		}
		_, err := svc.Update(job.ID, replacement)
		return RunResult{EnqueuedRunID: "old-run"}, err
	}

	mustRunNow(t, svc, "job", false)
	jobs, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatal("completion deleted a replacement that never ran")
	}
	if jobs[0].State.LastEnqueuedRunID != "" || jobs[0].State.LastRunAtMS != nil {
		t.Fatalf("replacement inherited stale run state: %+v", jobs[0].State)
	}
}

func TestRunNowRecordsResultWhenRunnerEnrichesMetadata(t *testing.T) {
	svc, _ := makeService(t)
	payload := testRunnerRunPayload("check")
	payload.AgentRun.Meta = map[string]any{"source": "test"}
	mustAddJob(t, svc, CronJob{ID: "job", Enabled: true, Schedule: CronSchedule{Kind: KindEvery, EveryMS: 60000}, Payload: payload})
	svc.runner = func(_ context.Context, job CronJob) (RunResult, error) {
		job.Payload.AgentRun.Meta["ui_task"] = "check"
		return RunResult{EnqueuedRunID: "run-1"}, nil
	}
	mustRunNow(t, svc, "job", false)
	jobs, err := svc.List()
	if err != nil || len(jobs) != 1 || jobs[0].State.LastEnqueuedRunID != "run-1" {
		t.Fatalf("missing run result, jobs=%+v err=%v", jobs, err)
	}
}
