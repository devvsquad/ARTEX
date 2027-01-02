package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// planningRows counts the task's planner_progress rows.
func planningRows(t *testing.T, g *gateServer, task *Task) int {
	t.Helper()
	var n int
	if err := g.m.pg.QueryRow(`SELECT count(*) FROM planner_progress WHERE exploration_id=$1`, task.ExpID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// seedNeedsAttention stores the planner state that waits for new input or an
// operator: needs_attention, with no next check.
func seedNeedsAttention(t *testing.T, g *gateServer, task *Task) {
	t.Helper()
	ctx := t.Context()
	snap, err := task.Store.PlanningSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := task.Store.SavePlanningProgress(ctx, snap, "needs_attention", "provider refused the request", nil); err != nil {
		t.Fatal(err)
	}
	if n := planningRows(t, g, task); n != 1 {
		t.Fatalf("seeded planner_progress rows=%d, want 1", n)
	}
}

// resume_planning on a running task clears its planner recovery state and
// leaves it running, unpaused. Needs PostgreSQL (ARTEX_PG_DSN); skipped
// without it.
func TestResumePlanningRunningTask(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)

	code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
	if code != 200 || body["status"] != "running" || body["paused"] != false || body["queued"] != false {
		t.Fatalf("resume_planning: %d %v, want 200 with status running", code, body)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Paused || lifecycle.Status != "running" {
		t.Fatalf("lifecycle=%+v, want running and unpaused", lifecycle)
	}
}

// resume_planning on a paused task is the full resume: the pause is lifted,
// the recovery state cleared, and the result is the one resume returns.
// Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningPausedTaskTakesFullResume(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/control"
	pause := func() {
		t.Helper()
		if code, body := g.do(t, "POST", path, `{"action":"pause"}`); code != 200 || body["paused"] != true {
			t.Fatalf("pause: %d %v", code, body)
		}
	}

	pause()
	seedNeedsAttention(t, g, task)
	code, viaPlanning := g.do(t, "POST", path, `{"action":"resume_planning"}`)
	if code != 200 {
		t.Fatalf("resume_planning on a paused task: %d %v, want 200", code, viaPlanning)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
	if task.lifecycleSnapshot().Paused || g.s.engine.IsPaused(task.ID) {
		t.Fatalf("task still paused after resume_planning: %+v", task.lifecycleSnapshot())
	}

	pause()
	code, viaResume := g.do(t, "POST", path, `{"action":"resume"}`)
	if code != 200 || viaPlanning["status"] != viaResume["status"] || viaPlanning["queued"] != viaResume["queued"] ||
		viaPlanning["paused"] != viaResume["paused"] {
		t.Fatalf("resume_planning=%v, resume=%d %v; want the same result", viaPlanning, code, viaResume)
	}
}

// resume_planning on a queued task clears its planner recovery state but
// keeps the Engine pause, the admission barrier: the task stays queued and
// paused until it is dequeued. Admission then lifts the pause and starts the
// planner. Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningQueuedTaskKeepsAdmissionBarrier(t *testing.T) {
	g := newGateServer(t)
	defer restoreConcurrencySetting(t, g.m)()
	// Keep task queued until resume_planning runs: with an LLM configured the
	// holder fills the single slot, and without one the limit alone stops
	// reconcileConcurrency from dequeuing it. Holding concMu during setup keeps
	// the reconcile that New starts in the background from parking the new task
	// first, which would pin its queue mode to bootstrap; bootstrap admission
	// never starts the engine here because the server context is cancelled.
	if err := g.m.SetConcurrency(true, 1); err != nil {
		t.Fatal(err)
	}
	holder := g.newTask(t, db.TaskCreateOptions{})
	t.Cleanup(func() { g.s.engine.StopTask(holder.ID) })
	if err := g.m.SetTaskStatus(holder.ID, "running"); err != nil {
		t.Fatal(err)
	}
	g.s.engine.started.Store(holder.ID, true)
	task := func() *Task {
		g.s.concMu.Lock()
		defer g.s.concMu.Unlock()
		task := g.newTask(t, db.TaskCreateOptions{})
		t.Cleanup(func() { g.s.engine.StopTask(task.ID) })
		if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
			t.Fatal(err)
		}
		if err := g.m.EnqueueTask(task.ID, "resume"); err != nil {
			t.Fatal(err)
		}
		g.s.engine.Pause(task.ID, agent.AbortPausedByOrchestrator)
		return task
	}()
	seedNeedsAttention(t, g, task)

	code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
	if code != 200 || body["status"] != "queued" || body["queued"] != true {
		t.Fatalf("resume_planning: %d %v, want 200 with status queued", code, body)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
	if !task.lifecycleSnapshot().Queued || !g.s.engine.IsPaused(task.ID) {
		t.Fatalf("lifecycle=%+v enginePaused=%v, want queued and still paused", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
	if resets := task.planResets.Load(); resets != 1 {
		t.Fatalf("planResets=%d after resume_planning, want 1", resets)
	}

	// Admission through the FIFO promotion. With the limit off, the queued
	// task is dequeued whether or not an LLM is configured.
	if err := g.m.SetConcurrency(false, 1); err != nil {
		t.Fatal(err)
	}
	g.s.reconcileConcurrency()
	if task.lifecycleSnapshot().Queued || g.s.engine.IsPaused(task.ID) || !g.s.engine.Started(task.ID) {
		t.Fatalf("lifecycle=%+v enginePaused=%v started=%v, want admitted, unpaused and started",
			task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID), g.s.engine.Started(task.ID))
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after admission, want 0", n)
	}
	if resets := task.planResets.Load(); resets != 1 {
		t.Fatalf("planResets=%d after admission, want 1 (admission adds no reset)", resets)
	}
}

// A terminal task no longer plans: resume_planning is refused and the state
// kept. Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningTerminalTaskConflict(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)

	if code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`); code != 409 {
		t.Fatalf("resume_planning on a terminal task: %d %v, want 409", code, body)
	}
	if n := planningRows(t, g, task); n != 1 {
		t.Fatalf("planner_progress rows=%d after a refused resume_planning, want 1", n)
	}
}

// A done task whose goal was reopened after completion (its sole proof
// withdrawn) has open work again: the operator Resume and Resume Planning
// controls revive it through admission instead of refusing the terminal
// state. A done task with no open goal still refuses (above). Needs
// PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumeDoneTaskWithReopenedGoal(t *testing.T) {
	for _, action := range []string{"resume", "resume_planning"} {
		t.Run(action, func(t *testing.T) {
			g := newGateServer(t)
			task := g.newTask(t, db.TaskCreateOptions{})
			if _, err := task.Store.AddGoal(map[string]any{"text": "reopened goal"}, "human"); err != nil {
				t.Fatal(err)
			}
			if err := g.m.SetTaskStatus(task.ID, "done"); err != nil {
				t.Fatal(err)
			}
			seedNeedsAttention(t, g, task)

			code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"`+action+`"}`)
			if code != 200 || (body["status"] != "running" && body["status"] != "queued") {
				t.Fatalf("%s on a done task with an open goal: %d %v, want 200 running or queued", action, code, body)
			}
			if n := planningRows(t, g, task); n != 0 {
				t.Fatalf("planner_progress rows=%d after %s, want 0", n, action)
			}
			if lifecycle := task.lifecycleSnapshot(); lifecycle.Status == "done" {
				t.Fatalf("lifecycle=%+v, want revived out of done", lifecycle)
			}
		})
	}
}

// A pause whose persistent write fails is compensated with Engine.Resume. That
// automatic resume lifts the Engine pause but must keep needs_attention: only
// an operator resume clears it. Needs PostgreSQL (ARTEX_PG_DSN); skipped
// without it.
func TestFailedPauseKeepsNeedsAttention(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)
	// The row is already paused in PostgreSQL but not in memory, so
	// ApplyTaskPause fails after the Engine pause was installed.
	if _, err := g.m.pg.Exec(`UPDATE tasks SET paused=true WHERE exploration_id=$1`, task.ExpID); err != nil {
		t.Fatal(err)
	}

	if code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"pause"}`); code == 200 {
		t.Fatalf("pause: %d %v, want the persistent write to fail", code, body)
	}
	if g.s.engine.IsPaused(task.ID) {
		t.Fatal("the failed pause was not compensated: Engine still paused")
	}
	if n := planningRows(t, g, task); n != 1 {
		t.Fatalf("planner_progress rows=%d after a failed pause, want 1 (needs_attention kept)", n)
	}
}

// An operator resume of a paused task clears needs_attention. Needs
// PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestOperatorResumeClearsNeedsAttention(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/control"
	if code, body := g.do(t, "POST", path, `{"action":"pause"}`); code != 200 || body["paused"] != true {
		t.Fatalf("pause: %d %v", code, body)
	}
	seedNeedsAttention(t, g, task)

	if code, body := g.do(t, "POST", path, `{"action":"resume"}`); code != 200 {
		t.Fatalf("resume: %d %v, want 200", code, body)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after an operator resume, want 0", n)
	}
	if task.lifecycleSnapshot().Paused || g.s.engine.IsPaused(task.ID) {
		t.Fatalf("task still paused after resume: %+v", task.lifecycleSnapshot())
	}
}

// The batch control endpoint keeps accepting only pause and resume.
func TestBatchControlRefusesResumePlanning(t *testing.T) {
	t.Parallel()
	s := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/api/tasks/control/batch", strings.NewReader(`{"task_ids":["1"],"action":"resume_planning"}`))
	rec := httptest.NewRecorder()
	s.controlTasksBatch(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "action must be pause|resume") {
		t.Fatalf("batch resume_planning: %d %s, want 400", rec.Code, rec.Body.String())
	}
}

// The done-task revival rechecks the open goal inside the admission
// UPDATE: if the reopened goal becomes met again before admission
// commits, the revive refuses and the task stays done instead of
// flapping done to running to done. Needs PostgreSQL (ARTEX_PG_DSN);
// skipped without it.
func TestAdmitDoneTaskWithOpenGoalRechecksAtAdmission(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	goalID, err := task.Store.AddGoal(map[string]any{"text": "reopened goal"}, "human")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.m.SetTaskStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := task.Store.SetNodeState(goalID, "met"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.s.admitDoneTaskWithOpenGoal(task); err == nil {
		t.Fatal("admission with every goal settled succeeded, want refusal")
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Status != "done" {
		t.Fatalf("lifecycle=%+v, want still done", lifecycle)
	}

	if err := task.Store.SetNodeState(goalID, "open"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.s.admitDoneTaskWithOpenGoal(task); err != nil {
		t.Fatalf("admission with an open goal: %v", err)
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Status == "done" {
		t.Fatalf("lifecycle=%+v, want revived out of done", lifecycle)
	}
}

// A delayed done-task Resume that reaches admission after the task has
// moved on to timeout or failed must refuse: only a still-done task with
// an open goal revives through this path. Needs PostgreSQL
// (ARTEX_PG_DSN); skipped without it.
func TestAdmitDoneTaskWithOpenGoalRefusesNonDone(t *testing.T) {
	for _, status := range []string{"timeout", "failed"} {
		t.Run(status, func(t *testing.T) {
			g := newGateServer(t)
			task := g.newTask(t, db.TaskCreateOptions{})
			if _, err := task.Store.AddGoal(map[string]any{"text": "reopened goal"}, "human"); err != nil {
				t.Fatal(err)
			}
			if err := g.m.SetTaskStatus(task.ID, status); err != nil {
				t.Fatal(err)
			}
			if _, err := g.s.admitDoneTaskWithOpenGoal(task); err == nil {
				t.Fatalf("admission revived a %s task, want refusal", status)
			}
			if lifecycle := task.lifecycleSnapshot(); lifecycle.Status != status {
				t.Fatalf("lifecycle=%+v, want still %s", lifecycle, status)
			}
		})
	}
}

// In local execution mode, admission of a done task whose predecessor
// processes cannot be confirmed stopped must refuse and record the
// incomplete cleanup, like an explicit Pause. Resume stays blocked until
// a Pause retry finishes cleanup. Needs PostgreSQL (ARTEX_PG_DSN);
// skipped without it.
func TestResumeDoneTaskLocalCleanupFailureBlocks(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if _, err := task.Store.AddGoal(map[string]any{"text": "reopened goal"}, "human"); err != nil {
		t.Fatal(err)
	}
	if err := g.m.SetTaskStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	survived := errors.New("fixture: local cleanup incomplete")
	g.s.engine.localCleanup = func(string, ExecPrivilege) error { return survived }

	if _, err := g.s.applyTaskControl(task, "resume"); !errors.Is(err, survived) {
		t.Fatalf("resume error = %v, want the local cleanup failure", err)
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Status != "done" {
		t.Fatalf("lifecycle=%+v, want still done after refused admission", lifecycle)
	}
	if !task.localPauseIncomplete {
		t.Fatal("admission did not record the incomplete local cleanup")
	}
	if _, err := g.s.applyTaskControl(task, "resume"); !errors.Is(err, errLocalPauseIncomplete) {
		t.Fatalf("resume while cleanup incomplete: %v", err)
	}
	if _, err := g.s.applyTaskControl(task, "pause"); !errors.Is(err, survived) {
		t.Fatalf("pause retry while cleanup still fails: %v", err)
	}

	g.s.engine.localCleanup = func(string, ExecPrivilege) error { return nil }
	result, err := g.s.applyTaskControl(task, "pause")
	if err != nil || result.Status != "done" || task.localPauseIncomplete {
		t.Fatalf("pause retry after successful cleanup: result=%+v err=%v incomplete=%v", result, err, task.localPauseIncomplete)
	}
	if _, err := g.s.applyTaskControl(task, "resume"); err != nil {
		t.Fatalf("resume after cleanup finished: %v", err)
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Status == "done" {
		t.Fatalf("lifecycle=%+v, want revived out of done", lifecycle)
	}
}

// Revival of a done task while terminal sandbox cleanup holds the task's
// sandbox lifecycle lock waits for the delete to finish, then admits
// instead of refusing and leaving the task done with an open goal.
// Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumeDoneTaskWaitsForSandboxCleanup(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if _, err := task.Store.AddGoal(map[string]any{"text": "reopened goal"}, "human"); err != nil {
		t.Fatal(err)
	}
	if err := g.m.SetTaskStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	unlock := g.s.lockTaskSandbox(task.ID)
	done := make(chan error, 1)
	go func() {
		_, err := g.s.applyTaskControl(task, "resume")
		done <- err
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("resume finished during sandbox cleanup: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("resume after sandbox cleanup: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resume did not finish after sandbox cleanup released the lock")
	}
	if lifecycle := task.lifecycleSnapshot(); lifecycle.Status == "done" {
		t.Fatalf("lifecycle=%+v, want revived out of done", lifecycle)
	}
}

func TestPersistedStopUnseen(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		persisted db.PersistedTaskRunState
		lifecycle taskLifecycleState
		want      bool
	}{
		{
			name:      "runnable matches running",
			persisted: db.PersistedTaskRunState{Status: "running"},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      false,
		},
		{
			name:      "db paused unseen in running memory",
			persisted: db.PersistedTaskRunState{Status: "running", Paused: true},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      true,
		},
		{
			name:      "db paused already mirrored in memory",
			persisted: db.PersistedTaskRunState{Status: "running", Paused: true},
			lifecycle: taskLifecycleState{Status: "running", Paused: true},
			want:      false,
		},
		{
			name:      "db paused on queued task unseen in memory",
			persisted: db.PersistedTaskRunState{Status: "running", Paused: true, Queued: true},
			lifecycle: taskLifecycleState{Status: "running", Queued: true},
			want:      true,
		},
		{
			name:      "db status paused unseen in memory",
			persisted: db.PersistedTaskRunState{Status: "paused"},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      true,
		},
		{
			name:      "db status paused still unseen when only Paused flag set",
			persisted: db.PersistedTaskRunState{Status: "paused"},
			lifecycle: taskLifecycleState{Status: "running", Paused: true},
			want:      true,
		},
		{
			name:      "db status paused already mirrored",
			persisted: db.PersistedTaskRunState{Status: "paused"},
			lifecycle: taskLifecycleState{Status: "paused", Paused: true},
			want:      false,
		},
		{
			name:      "db terminal done unseen in memory",
			persisted: db.PersistedTaskRunState{Status: "done"},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      true,
		},
		{
			name:      "db terminal failed unseen in memory",
			persisted: db.PersistedTaskRunState{Status: "failed"},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      true,
		},
		{
			name:      "db terminal already mirrored",
			persisted: db.PersistedTaskRunState{Status: "done"},
			lifecycle: taskLifecycleState{Status: "done"},
			want:      false,
		},
		{
			name:      "db queued unseen in memory",
			persisted: db.PersistedTaskRunState{Status: "running", Queued: true},
			lifecycle: taskLifecycleState{Status: "running"},
			want:      true,
		},
		{
			name:      "db queued already mirrored skips extra cleanup",
			persisted: db.PersistedTaskRunState{Status: "running", Queued: true},
			lifecycle: taskLifecycleState{Status: "running", Queued: true},
			want:      false,
		},
		{
			name:      "db paused and terminal unseen when memory only paused",
			persisted: db.PersistedTaskRunState{Status: "done", Paused: true},
			lifecycle: taskLifecycleState{Status: "running", Paused: true},
			want:      true,
		},
		{
			name:      "db paused and queued unseen when memory only paused",
			persisted: db.PersistedTaskRunState{Status: "running", Paused: true, Queued: true},
			lifecycle: taskLifecycleState{Status: "running", Paused: true},
			want:      true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := persistedStopUnseen(tc.persisted, tc.lifecycle); got != tc.want {
				t.Fatalf("persistedStopUnseen(%+v, %+v) = %v, want %v", tc.persisted, tc.lifecycle, got, tc.want)
			}
		})
	}
}

// resume_planning on a task paused only in PostgreSQL must not return HTTP 200
// running, paused=false while PostgreSQL still holds paused=true: reconciling
// the persisted pause first routes through full resume so the durable row
// matches the returned state. Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningMirrorsDBOnlyPauseOnRunningTask(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)
	if _, err := g.m.pg.Exec(`UPDATE tasks SET paused=true WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
		t.Fatal(err)
	}

	code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
	queuedResp, ok := body["queued"].(bool)
	if code != 200 || !ok || body["paused"] != false || (queuedResp && body["status"] != "queued") || (!queuedResp && body["status"] != "running") {
		t.Fatalf("resume_planning after DB-only pause: %d %v, want 200 unpaused consistent running/queued", code, body)
	}
	var paused, queued bool
	var status string
	if err := g.m.pg.QueryRow(`SELECT status, paused, queued FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&status, &paused, &queued); err != nil {
		t.Fatal(err)
	}
	if paused || queued != queuedResp || status != "running" {
		t.Fatalf("durable DB state = (status=%q paused=%v queued=%v), response = %v", status, paused, queued, body)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
	if task.lifecycleSnapshot().Paused || (!queuedResp && g.s.engine.IsPaused(task.ID)) {
		t.Fatalf("in-memory state stayed paused: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
}

// A queued task paused only in PostgreSQL must take full resume on
// resume_planning instead of staying paused in the database—both when a slot is
// free (immediate dequeue) and when concurrency keeps it queued (clearing
// paused=false in PG so later automatic dequeue succeeds). Needs PostgreSQL
// (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningMirrorsDBOnlyPauseOnQueuedTask(t *testing.T) {
	t.Run("concurrency_off", func(t *testing.T) {
		m, s, task := newSandboxPauseTestTask(t)
		defer restoreConcurrencySetting(t, m)()
		if err := m.SetConcurrency(false, 1); err != nil {
			t.Fatal(err)
		}
		if err := m.SetTaskStatus(task.ID, "running"); err != nil {
			t.Fatal(err)
		}
		if err := m.EnqueueTask(task.ID, "resume"); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`UPDATE tasks SET paused=true WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
			t.Fatal(err)
		}

		result, err := s.applyTaskControl(task, "resume_planning")
		if err != nil {
			t.Fatalf("resume_planning on queued task paused in DB: %v", err)
		}
		if result.Paused || result.Queued || result.Status != "running" {
			t.Fatalf("resume_planning result = %+v, want running unpaused not queued", result)
		}
		var paused, queued bool
		if err := m.pg.QueryRow(`SELECT paused, queued FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&paused, &queued); err != nil {
			t.Fatal(err)
		}
		if paused || queued {
			t.Fatalf("durable DB state after resume_planning: paused=%v queued=%v, want both false", paused, queued)
		}
	})

	t.Run("concurrency_limited", func(t *testing.T) {
		g := newGateServer(t)
		defer restoreConcurrencySetting(t, g.m)()
		if err := g.m.SetConcurrency(true, 1); err != nil {
			t.Fatal(err)
		}
		holder := g.newTask(t, db.TaskCreateOptions{})
		t.Cleanup(func() { g.s.engine.StopTask(holder.ID) })
		if err := g.m.SetTaskStatus(holder.ID, "running"); err != nil {
			t.Fatal(err)
		}
		g.s.engine.started.Store(holder.ID, true)
		task := func() *Task {
			g.s.concMu.Lock()
			defer g.s.concMu.Unlock()
			task := g.newTask(t, db.TaskCreateOptions{})
			t.Cleanup(func() { g.s.engine.StopTask(task.ID) })
			if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
				t.Fatal(err)
			}
			if err := g.m.EnqueueTask(task.ID, "resume"); err != nil {
				t.Fatal(err)
			}
			g.s.engine.Pause(task.ID, agent.AbortPausedByOrchestrator)
			return task
		}()
		seedNeedsAttention(t, g, task)
		if _, err := g.m.pg.Exec(`UPDATE tasks SET paused=true WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
			t.Fatal(err)
		}

		code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
		if code != 200 || body["paused"] != false || body["queued"] != true || body["status"] != "queued" {
			t.Fatalf("resume_planning on held queued task paused in DB: %d %v, want 200 queued unpaused", code, body)
		}
		var paused, queued bool
		if err := g.m.pg.QueryRow(`SELECT paused, queued FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&paused, &queued); err != nil {
			t.Fatal(err)
		}
		if paused || !queued {
			t.Fatalf("durable DB state after held resume_planning: paused=%v queued=%v, want paused=false queued=true", paused, queued)
		}
		if n := planningRows(t, g, task); n != 0 {
			t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
		}
		if task.lifecycleSnapshot().Paused || !task.lifecycleSnapshot().Queued || !g.s.engine.IsPaused(task.ID) {
			t.Fatalf("held task state mismatch: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
		}
		// Now that the durable pause is cleared, automatic dequeue must promote the task.
		if err := g.m.SetConcurrency(false, 1); err != nil {
			t.Fatal(err)
		}
		g.s.reconcileConcurrency()
		if task.lifecycleSnapshot().Queued || g.s.engine.IsPaused(task.ID) {
			t.Fatalf("task stayed queued/paused after reconcile: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
		}
		if err := g.m.pg.QueryRow(`SELECT paused, queued FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&paused, &queued); err != nil {
			t.Fatal(err)
		}
		if paused || queued {
			t.Fatalf("durable DB state after reconcile: paused=%v queued=%v, want both false", paused, queued)
		}
	})
}

// A persisted status='paused' must also be reconciled by resume_planning so
// PostgreSQL transitions back to running instead of remaining paused. Needs
// PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningMirrorsDBOnlyPausedStatus(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)
	if _, err := g.m.pg.Exec(`UPDATE tasks SET status='paused' WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
		t.Fatal(err)
	}

	code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
	queuedResp, ok := body["queued"].(bool)
	if code != 200 || !ok || body["paused"] != false || (queuedResp && body["status"] != "queued") || (!queuedResp && body["status"] != "running") {
		t.Fatalf("resume_planning after DB status=paused: %d %v, want 200 unpaused consistent running/queued", code, body)
	}
	var status string
	var paused, queued bool
	if err := g.m.pg.QueryRow(`SELECT status, paused, queued FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&status, &paused, &queued); err != nil {
		t.Fatal(err)
	}
	if status != "running" || paused || queued != queuedResp {
		t.Fatalf("durable DB state = (status=%q paused=%v queued=%v), response = %v", status, paused, queued, body)
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
	if task.lifecycleSnapshot().Paused || (!queuedResp && g.s.engine.IsPaused(task.ID)) {
		t.Fatalf("in-memory state stayed paused: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
}

// An out-of-band DB pause that lands after the pre-lock check and before
// concMu is acquired must return a conflict rather than lifting the Engine
// barrier or reporting HTTP 200 running, paused=false. Needs PostgreSQL
// (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningConcurrentDBPauseReturnsConflict(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)

	// Hold concMu so resume_planning completes its pre-lock persisted read
	// (seeing paused=false) and then blocks inside lockTaskControl after
	// beginTaskOperation increments inflight for this task.
	g.s.concMu.Lock()
	type controlOutcome struct {
		res taskControlResult
		err error
	}
	done := make(chan controlOutcome, 1)
	go func() {
		res, err := g.s.applyTaskControl(task, "resume_planning")
		done <- controlOutcome{res: res, err: err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for g.s.engine.inflightCount(task.ID) == 0 {
		if time.Now().After(deadline) {
			g.s.concMu.Unlock()
			t.Fatal("resume_planning did not reach lockTaskControl")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := g.m.pg.Exec(`UPDATE tasks SET paused=true WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
		g.s.concMu.Unlock()
		t.Fatal(err)
	}
	g.s.concMu.Unlock()

	var outcome controlOutcome
	select {
	case outcome = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resume_planning did not complete after concMu unlock")
	}
	if outcome.err == nil || !strings.Contains(outcome.err.Error(), "paused") {
		t.Fatalf("concurrent DB pause outcome = (%+v, %v), want paused conflict error", outcome.res, outcome.err)
	}
	var paused bool
	if err := g.m.pg.QueryRow(`SELECT paused FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&paused); err != nil {
		t.Fatal(err)
	}
	if !paused {
		t.Fatal("concurrent DB pause was cleared despite conflict error")
	}
	if !task.lifecycleSnapshot().Paused || !g.s.engine.IsPaused(task.ID) {
		t.Fatalf("concurrent DB pause was not mirrored: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
	if n := planningRows(t, g, task); n != 1 {
		t.Fatalf("planner_progress rows=%d after refused resume_planning, want 1", n)
	}
}

// An out-of-band DB queue hold arriving after the pre-lock check and before
// concMu is acquired must return durable queued state and install the Engine
// barrier instead of lifting it and reporting running. Needs PostgreSQL
// (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningConcurrentDBQueueHoldReturnsQueued(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)

	g.s.concMu.Lock()
	type controlOutcome struct {
		res taskControlResult
		err error
	}
	done := make(chan controlOutcome, 1)
	go func() {
		res, err := g.s.applyTaskControl(task, "resume_planning")
		done <- controlOutcome{res: res, err: err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for g.s.engine.inflightCount(task.ID) == 0 {
		if time.Now().After(deadline) {
			g.s.concMu.Unlock()
			t.Fatal("resume_planning did not reach lockTaskControl")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := g.m.pg.Exec(`UPDATE tasks SET queued=true, queued_at=now() WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
		g.s.concMu.Unlock()
		t.Fatal(err)
	}
	g.s.concMu.Unlock()

	var outcome controlOutcome
	select {
	case outcome = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resume_planning did not complete after concMu unlock")
	}
	if outcome.err != nil || !outcome.res.Queued || outcome.res.Status != "queued" || outcome.res.Paused {
		t.Fatalf("concurrent DB queue hold outcome = (%+v, %v), want queued unpaused", outcome.res, outcome.err)
	}
	if !task.lifecycleSnapshot().Queued || !g.s.engine.IsPaused(task.ID) {
		t.Fatalf("concurrent DB queue hold barrier lost: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
}

// A DB-only terminal transition (without an open goal) or soft-delete must
// return HTTP 409 rather than HTTP 200 running; a DB-only done task with a
// reopened goal revives through full resume. Needs PostgreSQL (ARTEX_PG_DSN);
// skipped without it.
func TestResumePlanningDBOnlyTerminalAndDeletedConflict(t *testing.T) {
	for _, status := range []string{"done", "failed", "timeout"} {
		t.Run("terminal_"+status, func(t *testing.T) {
			g := newGateServer(t)
			task := g.newTask(t, db.TaskCreateOptions{})
			if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
				t.Fatal(err)
			}
			seedNeedsAttention(t, g, task)
			if _, err := g.m.pg.Exec(`UPDATE tasks SET status=$2 WHERE id=$1`, mustTaskID(t, task.ID), status); err != nil {
				t.Fatal(err)
			}
			if code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`); code != 409 {
				t.Fatalf("resume_planning on DB-only %s task: %d %v, want 409", status, code, body)
			}
			if n := planningRows(t, g, task); n != 1 {
				t.Fatalf("planner_progress rows=%d after refused resume_planning, want 1", n)
			}
		})
	}
	t.Run("done_with_open_goal_revives", func(t *testing.T) {
		g := newGateServer(t)
		task := g.newTask(t, db.TaskCreateOptions{})
		if _, err := task.Store.AddGoal(map[string]any{"text": "open goal"}, "human"); err != nil {
			t.Fatal(err)
		}
		if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
			t.Fatal(err)
		}
		seedNeedsAttention(t, g, task)
		if _, err := g.m.pg.Exec(`UPDATE tasks SET status='done' WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
			t.Fatal(err)
		}
		code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
		if code != 200 || (body["status"] != "running" && body["status"] != "queued") || body["paused"] != false {
			t.Fatalf("resume_planning on DB-only done task with open goal: %d %v, want 200 revived", code, body)
		}
		var status string
		if err := g.m.pg.QueryRow(`SELECT status FROM tasks WHERE id=$1`, mustTaskID(t, task.ID)).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "running" {
			t.Fatalf("durable status after DB-only done revival = %q, want running", status)
		}
		if n := planningRows(t, g, task); n != 0 {
			t.Fatalf("planner_progress rows=%d after revival, want 0", n)
		}
	})
	t.Run("deleted", func(t *testing.T) {
		g := newGateServer(t)
		task := g.newTask(t, db.TaskCreateOptions{})
		if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
			t.Fatal(err)
		}
		seedNeedsAttention(t, g, task)
		if _, err := g.m.pg.Exec(`UPDATE tasks SET deleted_at=now() WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
			t.Fatal(err)
		}
		if code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`); code != 409 {
			t.Fatalf("resume_planning on DB-only deleted task: %d %v, want 409", code, body)
		}
		if n := planningRows(t, g, task); n != 1 {
			t.Fatalf("planner_progress rows=%d after refused resume_planning, want 1", n)
		}
	})
}

// A DB-only queue hold must be mirrored so resume_planning returns durable
// queued state and preserves the Engine admission barrier instead of returning
// running. Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestResumePlanningDBOnlyQueueHoldReturnsQueued(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})
	if err := g.m.SetTaskStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	seedNeedsAttention(t, g, task)
	if _, err := g.m.pg.Exec(`UPDATE tasks SET queued=true, queued_at=now() WHERE id=$1`, mustTaskID(t, task.ID)); err != nil {
		t.Fatal(err)
	}

	code, body := g.do(t, "POST", "/api/tasks/"+task.ID+"/control", `{"action":"resume_planning"}`)
	if code != 200 || body["status"] != "queued" || body["queued"] != true || body["paused"] != false {
		t.Fatalf("resume_planning after DB-only queue hold: %d %v, want 200 queued unpaused", code, body)
	}
	if !task.lifecycleSnapshot().Queued || !g.s.engine.IsPaused(task.ID) {
		t.Fatalf("DB-only queue hold barrier lost: lifecycle=%+v enginePaused=%v", task.lifecycleSnapshot(), g.s.engine.IsPaused(task.ID))
	}
	if n := planningRows(t, g, task); n != 0 {
		t.Fatalf("planner_progress rows=%d after resume_planning, want 0", n)
	}
}
