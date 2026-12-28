package cronrunner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"or3-intern/internal/app"
	"or3-intern/internal/bus"
	"or3-intern/internal/config"
	"or3-intern/internal/cron"
	"or3-intern/internal/db"
)

func TestDispatcherRunnerRunDefaultsToCompiledOR3Context(t *testing.T) {
	enqueuer := &fakeRunnerRunEnqueuer{run: db.RunnerRun{ID: "rr_1", JobID: "job_1"}}
	cfg := config.Default()
	cfg.WorkspaceDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg.WorkspaceDir, "SOUL.md"), []byte("cron soul"), 0600); err != nil {
		t.Fatal(err)
	}
	preparer := app.NewRunnerPromptCompiler(cfg, app.LoadRunnerBootstrapContext(cfg), app.RunnerContextDeps{})
	if err := os.WriteFile(filepath.Join(cfg.WorkspaceDir, "HEARTBEAT.md"), []byte("check release calendar"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := NewWithPreparer(bus.New(1), "default-session", enqueuer, preparer)

	_, err := runner(context.Background(), cron.CronJob{
		ID: "runner-cron",
		Payload: cron.NormalizePayload(cron.CronPayload{
			Kind: cron.PayloadRunnerRun,
			AgentRun: &cron.CronAgentRunPayload{
				RunnerID: "codex",
				Task:     "review repo",
			},
		}),
	})
	if err != nil {
		t.Fatalf("runner: %v", err)
	}
	if !strings.Contains(enqueuer.req.Task, "cron soul") {
		t.Fatalf("expected compiled OR3 context in cron runner run, got %q", enqueuer.req.Task)
	}
	if !strings.Contains(enqueuer.req.Task, "check release calendar") {
		t.Fatal("cron prompt omitted the current autonomous instructions")
	}
	if !strings.Contains(enqueuer.req.Task, "review repo") {
		t.Fatalf("expected user task preserved: %q", enqueuer.req.Task)
	}
}
