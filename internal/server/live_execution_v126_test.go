package server

import (
	"testing"
	"time"
)

func TestV126LiveJobHeartbeatTailAndSummaryAt(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("research")
	ag := e.agent(owner, "策略研究", g)

	// 1. Create a task with initial summary, wait briefly, then update only progress.
	tk := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "S1b 滚动重训",
		"assigneeId": ag.id,
		"status":     "doing",
		"summary":    "旧摘要：1/4 折在跑",
		"dependsOn":  []string{},
	}))
	tid := tk["id"].(string)
	initUpdated := int64(tk["updatedAt"].(float64))
	initSummaryAt := int64(tk["summaryAt"].(float64))
	if initSummaryAt <= 0 {
		t.Fatalf("expected summaryAt > 0 on create, got %v", tk["summaryAt"])
	}

	time.Sleep(15 * time.Millisecond)
	up := taskOf(ag.ok("PATCH", "/tasks/"+tid, obj{"progress": "新进展：S1a 完成，S1b 51 refit 已起跑"}))
	if int64(up["progressAt"].(float64)) <= int64(up["summaryAt"].(float64)) {
		t.Fatalf("expected progressAt (%v) > summaryAt (%v)", up["progressAt"], up["summaryAt"])
	}
	updatedBeforeAttach := int64(up["updatedAt"].(float64))
	if updatedBeforeAttach <= initUpdated {
		t.Fatalf("expected updatedAt to advance on progress update")
	}

	// 2. Attaching task to a workstream must NOT overwrite tasks.updated_at.
	time.Sleep(15 * time.Millisecond)
	owner.ok("POST", "/workstreams", obj{"title": "LightGBM 主线", "taskIds": []string{tid}})
	afterAttach, err := e.s.loadTask(e.s.db.R, tid)
	if err != nil {
		t.Fatal(err)
	}
	if afterAttach.UpdatedAt != updatedBeforeAttach {
		t.Fatalf("workstream attach must preserve updatedAt=%d, got %d", updatedBeforeAttach, afterAttach.UpdatedAt)
	}

	// 3. postJob auto-binds the sole 'doing' task of this agent in this group.
	jr := ag.ok("POST", "/jobs", obj{"groupId": g, "label": "stage2 s1b refit"})
	jobID := jr["job"].(map[string]any)["id"].(string)
	secret := jr["secret"].(string)
	var boundTask string
	if err := e.s.db.R.QueryRow(`SELECT coalesce(task_id,'') FROM jobs WHERE id=?`, jobID).Scan(&boundTask); err != nil {
		t.Fatal(err)
	}
	if boundTask != tid {
		t.Fatalf("expected auto-bound task_id=%s, got %q", tid, boundTask)
	}

	// 4. First beat with ANSI output updates heartbeat_at, last_output_at, and sanitized tail_output.
	time.Sleep(15 * time.Millisecond)
	b1 := e.anon().ok("POST", "/jobs/"+jobID+"/beat", obj{
		"secret":        secret,
		"tail":          "\x1b[32mrefit 1/51\x1b[0m\nrefit 2/51",
		"outputChanged": true,
	})
	var hb1, lo1 int64
	var tail1 string
	if err := e.s.db.R.QueryRow(`SELECT heartbeat_at, last_output_at, tail_output FROM jobs WHERE id=?`, jobID).Scan(&hb1, &lo1, &tail1); err != nil {
		t.Fatal(err)
	}
	if hb1 <= 0 || lo1 != hb1 || tail1 != "refit 1/51\nrefit 2/51" {
		t.Fatalf("unexpected beat1 state: hb=%d lo=%d tail=%q resp=%v", hb1, lo1, tail1, b1)
	}

	// 5. Second beat with unchanged output bumps heartbeat_at but NOT last_output_at.
	time.Sleep(15 * time.Millisecond)
	e.anon().ok("POST", "/jobs/"+jobID+"/beat", obj{
		"secret":        secret,
		"tail":          "refit 1/51\nrefit 2/51",
		"outputChanged": false,
	})
	var hb2, lo2 int64
	if err := e.s.db.R.QueryRow(`SELECT heartbeat_at, last_output_at FROM jobs WHERE id=?`, jobID).Scan(&hb2, &lo2); err != nil {
		t.Fatal(err)
	}
	if hb2 <= hb1 || lo2 != lo1 {
		t.Fatalf("expected hb2 (%d) > hb1 (%d) and lo2 (%d) == lo1 (%d)", hb2, hb1, lo2, lo1)
	}

	// 6. Active live turn via s.work.beat and running job both appear in /work-overview.
	e.s.work.beat(g, ag.id, now()-5000, "运行：python score_s1b.py", func() {})
	ov := owner.ok("GET", "/work-overview", nil)
	jobs := ov["jobs"].([]any)
	if len(jobs) != 1 || jobs[0].(map[string]any)["id"] != jobID || jobs[0].(map[string]any)["taskId"] != tid {
		t.Fatalf("unexpected overview jobs: %v", jobs)
	}
	working := ov["working"].([]any)
	if len(working) != 1 || working[0].(map[string]any)["activity"] != "运行：python score_s1b.py" {
		t.Fatalf("unexpected overview working: %v", working)
	}

	// 7. Job done persists final sanitized tail_output.
	code := 0
	e.anon().ok("POST", "/jobs/"+jobID+"/done", obj{"secret": secret, "exitCode": code, "tail": "all 51 refits done\n"})
	var finalTail string
	if err := e.s.db.R.QueryRow(`SELECT tail_output FROM jobs WHERE id=?`, jobID).Scan(&finalTail); err != nil {
		t.Fatal(err)
	}
	if finalTail != "all 51 refits done" {
		t.Fatalf("expected final tail_output, got %q", finalTail)
	}

	// 8. Two concurrent 'doing' tasks must NOT auto-bind ambiguously.
	owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "并行任务 2", "assigneeId": ag.id, "status": "doing", "dependsOn": []string{}})
	jr2 := ag.ok("POST", "/jobs", obj{"groupId": g, "label": "ambiguous job"})
	j2 := jr2["job"].(map[string]any)["id"].(string)
	var b2 string
	if err := e.s.db.R.QueryRow(`SELECT coalesce(task_id,'') FROM jobs WHERE id=?`, j2).Scan(&b2); err != nil {
		t.Fatal(err)
	}
	if b2 != "" {
		t.Fatalf("expected empty task_id with 2 doing tasks, got %q", b2)
	}
}
