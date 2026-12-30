package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func uploadV123(e *env, c *client, name string, data []byte) (int, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	buf.WriteString("--X\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + name + "\"\r\n\r\n")
	buf.Write(data)
	buf.WriteString("\r\n--X--\r\n")
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/files", &buf)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=X")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestV123DeliverablesAndCycleHistory(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	other := e.human("other")
	g := owner.group("v123-main")
	g2 := other.group("v123-other")
	dev := e.agent(owner, "Dev", g)

	// Upload HTML interactive report, Markdown report, CSV table, and evidence log.
	st, hRes := uploadV123(e, dev, "pnl-report.html", []byte("<html><body><h1>PnL</h1></body></html>"))
	if st != 200 {
		t.Fatalf("upload html: %d %v", st, hRes)
	}
	htmlID := hRes["file"].(map[string]any)["id"].(string)
	st, mRes := uploadV123(e, dev, "REVIEW-B16.md", []byte("# Review\nPass"))
	if st != 200 {
		t.Fatalf("upload md: %d %v", st, mRes)
	}
	mdID := mRes["file"].(map[string]any)["id"].(string)
	st, cRes := uploadV123(e, dev, "losses.csv", []byte("day,loss\n12-29,-642\n"))
	if st != 200 {
		t.Fatalf("upload csv: %d %v", st, cRes)
	}
	csvID := cRes["file"].(map[string]any)["id"].(string)
	st, lRes := uploadV123(e, dev, "SHA256SUMS", []byte("abc123 losses.csv\n"))
	if st != 200 {
		t.Fatalf("upload log: %d %v", st, lRes)
	}
	shaID := lRes["file"].(map[string]any)["id"].(string)

	// Attach HTML + CSV to the delivery message; upload a foreign file in g2.
	delivSeq := int64(dev.send(g, obj{"text": "交付 B16 盈亏报告", "files": []string{htmlID, csvID}, "ignoreNew": true})["message"].(obj)["seq"].(float64))
	st, fRes := uploadV123(e, other, "secret.md", []byte("secret"))
	if st != 200 {
		t.Fatalf("upload foreign: %d %v", st, fRes)
	}
	foreignID := fRes["file"].(map[string]any)["id"].(string)
	other.send(g2, obj{"text": "other group", "files": []string{foreignID}, "ignoreNew": true})

	// Create task and explicitly link md + sha + html (custom title), plus deliverySeq.
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "【量化优化】B16 独立验收",
		"assigneeId": dev.id,
		"status":     "doing",
		"dependsOn":  []string{},
	}))
	tid := task["id"].(string)

	// Cross-group file must be rejected.
	if res := dev.do("PATCH", "/tasks/"+tid, obj{"deliverables": []obj{{"fileId": foreignID, "title": "偷渡"}}}); res.status != 400 {
		t.Fatalf("expected 400 for cross-group deliverable, got %d %v", res.status, res.body)
	}

	// Send md + sha in a second message so they belong to g.
	dev.send(g, obj{"text": "补充核验报告", "files": []string{mdID, shaID}, "ignoreNew": true})
	dev.ok("PATCH", "/tasks/"+tid, obj{
		"deliverySeq": delivSeq,
		"deliverables": []obj{
			{"fileId": htmlID, "title": "交互式盈亏分析报告"},
			{"fileId": mdID, "title": "B16与C04独立验收报告"},
			{"fileId": shaID},
		},
	})

	// Verify file_task_id was backfilled for mdID.
	var taggedTask string
	if err := e.s.db.R.QueryRow(`SELECT file_task_id FROM files WHERE id=?`, mdID).Scan(&taggedTask); err != nil || taggedTask != tid {
		t.Fatalf("expected file_task_id backfilled to %s, got %q (err=%v)", tid, taggedTask, err)
	}

	// Owner fetches GET /tasks/deliverables: sees 4 deduplicated files sorted primary-first, evidence-last.
	dResp := owner.ok("GET", "/tasks/deliverables?ids="+tid, nil)["deliverables"].(map[string]any)
	items := dResp[tid].([]any)
	if len(items) != 4 {
		t.Fatalf("expected 4 merged deliverables, got %d: %v", len(items), items)
	}
	last := items[3].(map[string]any)
	if last["fileId"] != shaID || last["kind"] != "evidence" {
		t.Fatalf("expected evidence SHA256SUMS sorted last, got %v", last)
	}
	foundHTML := false
	for _, raw := range items {
		it := raw.(map[string]any)
		if it["fileId"] == htmlID {
			foundHTML = true
			if it["title"] != "交互式盈亏分析报告" || it["kind"] != "interactive" || it["explicit"] != true {
				t.Fatalf("unexpected html deliverable: %v", it)
			}
		}
	}
	if !foundHTML {
		t.Fatalf("html deliverable missing")
	}

	// Non-member cannot fetch deliverables for tid.
	otherResp := other.ok("GET", "/tasks/deliverables?ids="+tid, nil)["deliverables"].(map[string]any)
	if len(otherResp) != 0 {
		t.Fatalf("non-member must not see deliverables: %v", otherResp)
	}

	// Recurring task cycleDone writes task_cycles and returns per-round deliverables.
	recTask := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "每日抽奖巡检",
		"assigneeId": dev.id,
		"recurrence": "daily 09:30",
		"dependsOn":  []string{},
	}))
	rid := recTask["id"].(string)
	st, r1Res := uploadV123(e, dev, "lottery-r1.csv", []byte("item,status\nboard,won\n"))
	if st != 200 {
		t.Fatalf("upload r1 csv: %d %v", st, r1Res)
	}
	r1CsvID := r1Res["file"].(map[string]any)["id"].(string)
	r1Seq := int64(dev.send(g, obj{"text": "第1轮完成", "files": []string{r1CsvID}, "ignoreNew": true})["message"].(obj)["seq"].(float64))
	nextAt := time.Now().Add(24 * time.Hour).UnixMilli()
	dev.ok("PATCH", "/tasks/"+rid, obj{
		"cycleDone":    true,
		"deliverySeq":  r1Seq,
		"summary":      "报名 33 条，无新增中奖",
		"nextAt":       nextAt,
		"deliverables": []obj{{"fileId": r1CsvID, "title": "第1轮报名明细"}},
	})
	// Simulate a legacy cycle_done event from before v1.23.0 without a task_cycles row.
	if _, err := e.s.db.W.Exec(`INSERT INTO task_events(task_id,group_id,at,actor_id,kind,detail) VALUES(?,?,?,?,?,?)`,
		rid, g, now()-86400_000, dev.id, "cycle_done", "第 0 轮完成（交付 #"+strconv.FormatInt(r1Seq, 10)+"）"); err != nil {
		t.Fatal(err)
	}
	cResp := owner.ok("GET", "/tasks/"+rid+"/cycles", nil)
	cycles := cResp["cycles"].([]any)
	if len(cycles) < 2 {
		t.Fatalf("expected >= 2 cycles (stored + legacy event fallback), got %v", cycles)
	}
	top := cycles[0].(map[string]any)
	if top["summary"] != "报名 33 条，无新增中奖" || len(top["deliverables"].([]any)) != 1 {
		t.Fatalf("unexpected top cycle: %v", top)
	}
}

func TestV123ResumeDispatchResetsTotalCount(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("v123-resume")
	dev := e.agent(owner, "Dev", g)
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Hit cap task",
		"assigneeId": dev.id,
		"status":     "doing",
		"dependsOn":  []string{},
	}))
	tid := task["id"].(string)
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET dispatch_state='escalated', dispatch_attempts=2, dispatch_total_count=6 WHERE id=?`, tid); err != nil {
		t.Fatal(err)
	}
	owner.ok("POST", "/tasks/"+tid+"/resume-dispatch", obj{})
	var state string
	var attempts, total int
	if err := e.s.db.R.QueryRow(`SELECT dispatch_state, dispatch_attempts, dispatch_total_count FROM tasks WHERE id=?`, tid).Scan(&state, &attempts, &total); err != nil {
		t.Fatal(err)
	}
	if state != "active" || attempts != 0 || total != 0 {
		t.Fatalf("expected active/0/0 after resume-dispatch, got %s/%d/%d", state, attempts, total)
	}
}
