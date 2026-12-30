package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReaderPoolIsQueryOnly(t *testing.T) {
	e := newEnv(t)
	if _, err := e.s.db.R.Exec(`DELETE FROM events`); err == nil {
		t.Fatal("expected s.db.R to reject writes under query_only=1")
	}
}

func TestMigration60IndexesAndUsagePlan(t *testing.T) {
	e := newEnv(t)
	want := []string{
		"ix_runs_created",
		"ix_tasks_created_by",
		"ix_tasks_group_created",
		"ix_decisions_open_digest",
		"ix_decisions_agent_status",
		"ix_task_events_task_kind_id",
		"ix_files_sha",
		"ix_wakes_created",
	}
	for _, ix := range want {
		var name string
		if err := e.s.db.R.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, ix).Scan(&name); err != nil {
			t.Fatalf("missing index %s: %v", ix, err)
		}
	}
	var detail string
	rows, err := e.s.db.R.Query(`EXPLAIN QUERY PLAN SELECT COUNT(*) FROM runs r JOIN principals p ON p.id=r.agent_id WHERE r.created_at>=?`, now()-86_400_000)
	if err != nil {
		t.Fatalf("explain failed: %v", err)
	}
	defer rows.Close()
	var plans []string
	for rows.Next() {
		var id, parent, notused int
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plans = append(plans, detail)
	}
	joined := strings.Join(plans, "\n")
	if !strings.Contains(joined, "ix_runs_created") {
		t.Fatalf("expected usage query plan to use ix_runs_created, got:\n%s", joined)
	}
}

func TestReadSnapshotCanceledClientReturnsContextCanceled(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	g := alice.group("g1")
	alice.ok("POST", "/groups/"+g+"/tasks", map[string]any{"title": "t1", "dependsOn": []string{}})

	rctx, cancel := context.WithCancel(context.Background())
	cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/work-overview", nil).WithContext(rctx)
	w := httptest.NewRecorder()
	c := &ctx{w: w, r: req, a: &actor{ID: alice.id, Kind: "human", TokenKind: "session"}, lang: "zh"}

	_, err := e.s.getWorkOverview(c)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if err != nil && (strings.Contains(err.Error(), "Rows are closed") || strings.Contains(err.Error(), "committed or rolled back")) {
		t.Fatalf("unexpected sql race error: %v", err)
	}
	// Ensure writeErr suppresses canceled-request 500 error responses.
	e.s.writeErr(w, "zh", err)
	if w.Code != http.StatusOK && w.Code != 0 {
		t.Fatalf("expected canceled writeErr to skip writing 500, got %d", w.Code)
	}
}

func TestCleanupPrunesOldReadEventsOnly(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	g := alice.group("g1")
	oldRead := now() - 25*time.Hour.Milliseconds()
	oldMsg := now() - 48*time.Hour.Milliseconds()
	if _, err := e.s.db.W.Exec(`INSERT INTO events(group_id,type,data,created_at) VALUES(?,?,?,?),(?,?,?,?)`,
		g, "read", `{"marker":"old-read"}`, oldRead,
		g, "message", `{"marker":"old-msg"}`, oldMsg); err != nil {
		t.Fatal(err)
	}
	e.s.cleanup()
	var reads, msgs int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM events WHERE type='read' AND data LIKE '%old-read%'`).Scan(&reads); err != nil {
		t.Fatal(err)
	}
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM events WHERE type='message' AND data LIKE '%old-msg%'`).Scan(&msgs); err != nil {
		t.Fatal(err)
	}
	if reads != 0 {
		t.Fatalf("expected old read event pruned, got %d", reads)
	}
	if msgs != 1 {
		t.Fatalf("expected 48h message event retained, got %d", msgs)
	}
}

func TestWaitBGDrainsBackgroundWork(t *testing.T) {
	e := newEnv(t)
	var done atomic.Bool
	e.s.bgWG.Add(1)
	go func() {
		defer e.s.bgWG.Done()
		time.Sleep(30 * time.Millisecond)
		done.Store(true)
	}()
	e.s.waitBG(2 * time.Second)
	if !done.Load() {
		t.Fatal("expected waitBG to wait until background goroutine completed")
	}
}
