package cronrunner

import (
	"os"
	"path/filepath"
	"testing"

	"or3-intern/internal/bus"
	"or3-intern/internal/cron"
)

func TestManualRunValidatesPersistedPayloadBeforeDispatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cron.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"jobs":[
		{"id":"legacy","enabled":true,"payload":{"agent_run":{"runner_id":"codex","task":"review"}}},
		{"id":"incomplete","enabled":true,"payload":{"kind":"runner_run"}}
	]}`), 0600); err != nil {
		t.Fatal(err)
	}
	queue := &fakeRunnerRunEnqueuer{}
	svc := cron.New(path, New(bus.New(1), "default", queue))
	// The cron run command uses the store without starting the scheduler.
	if _, err := svc.RunNow(t.Context(), "legacy", false); err != nil {
		t.Errorf("legacy job: %v", err)
	} else if queue.req.Mode != cron.DefaultRunnerRunCronMode || queue.req.Isolation != cron.DefaultRunnerRunCronIsolation {
		t.Errorf("compatibility defaults missing: %+v", queue.req)
	}
	if _, err := svc.RunNow(t.Context(), "incomplete", false); err == nil {
		t.Fatal("expected missing agent_run to be rejected")
	}
}
