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

func TestWorkstreamCanceledDuringRead(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	a.group("first")
	a.group("second")
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &ctx{r: httptest.NewRequest("GET", "/workstream?tasks=1", nil).WithContext(request),
		a: &actor{ID: a.id, Kind: "human", TokenKind: "session"}}
	calls := 0
	got, err := e.s.readWorkstream(c, func(string) []obj {
		calls++
		cancel()
		return nil
	})
	if got != nil || !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("canceled read: calls=%d err=%v returnedData=%v", calls, err, got != nil)
	}
}

func TestSessionRenewalRollsBackOnTouchFailure(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	expires := now() + time.Hour.Milliseconds()
	if _, err := e.s.db.W.Exec(`UPDATE tokens SET last_used_at=0,expires_at=? WHERE principal_id=?`, expires, a.id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER fail_seen BEFORE UPDATE OF last_seen_at ON principals
		BEGIN SELECT RAISE(ABORT,'test: seen update failed'); END`); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", e.ts.URL+"/api/v1/me", nil)
	for _, cookie := range a.hc.Jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	if got, err := e.s.authenticate(w, req); err != nil || got == nil || got.ID != a.id {
		t.Fatalf("a failed touch must not invalidate an existing session: %v", err)
	}
	var last, expiry int64
	if err := e.s.db.R.QueryRow(`SELECT last_used_at,expires_at FROM tokens WHERE principal_id=?`, a.id).Scan(&last, &expiry); err != nil {
		t.Fatal(err)
	}
	if last != 0 || expiry != expires || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("a failed touch must not extend the stored session or renew its cookie")
	}
	if _, err := e.s.db.W.Exec("DROP TRIGGER fail_seen"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.authenticate(w, req); err != nil || w.Header().Get("Set-Cookie") == "" {
		t.Fatalf("the next successful touch should renew the session: %v", err)
	}
}

func TestSnapshotCancellationWhileWaitingForReader(t *testing.T) {
	e := newEnv(t)
	pool := e.s.db.R
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := pool.Stats().WaitCount
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, release, err := e.s.beginSnapshot(ctx)
		if release != nil {
			release()
		}
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for pool.Stats().WaitCount == before {
		if time.Now().After(deadline) {
			t.Fatal("snapshot never waited for the saturated reader pool")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting for reader: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled snapshot still waiting for a reader")
	}
}
