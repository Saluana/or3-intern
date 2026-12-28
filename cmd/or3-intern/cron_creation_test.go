package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"or3-intern/internal/approval"
	"or3-intern/internal/cron"
)

func TestServiceCronCreateReturnsInsertedJobRegardlessOfListOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.sqlite")
	svc := cron.New(path, func(context.Context, cron.CronJob) (cron.RunResult, error) { return cron.RunResult{}, nil })
	if err := svc.Add(cron.CronJob{
		ID:       "existing",
		Schedule: cron.CronSchedule{Kind: cron.KindEvery, EveryMS: 60000},
		Payload:  cron.CronPayload{AgentRun: &cron.CronAgentRunPayload{RunnerID: "codex", Task: "existing task"}},
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate the clock moving back since the previous write.
	store, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	later := time.Now().Add(time.Hour).UnixMilli()
	if _, err := store.Exec(`UPDATE cron_jobs SET updated_at_ms=?, job_json=json_set(job_json, '$.updated_at_ms', ?)`, later, later); err != nil {
		t.Fatal(err)
	}

	server := &serviceServer{cronSvc: svc}
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/cron/jobs", strings.NewReader(`{
		"name":"new job","schedule":{"kind":"every","every_ms":60000},
		"payload":{"agent_run":{"runner_id":"codex","task":"new task"}}
	}`))
	req = req.WithContext(context.WithValue(req.Context(), serviceAuthContextKey{}, serviceAuthIdentity{Actor: "ops", Role: approval.RoleOperator}))
	rec := httptest.NewRecorder()
	server.handleCron(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	created, _ := mustDecodeJSONBody(t, rec.Body)["job"].(map[string]any)
	id, _ := created["id"].(string)
	if id == "" || id == "existing" || created["name"] != "new job" {
		t.Fatalf("wrong job returned: %#v", created)
	}
}
