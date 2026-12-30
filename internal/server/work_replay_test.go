package server

import (
	"archive/tar"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"testing"
)

// Local-only integration replay. Read a fixed allow-list without extracting
// files, replay against a disposable database, then roll back. No live wakes,
// external calls, model prompts, printed identifiers, user text or paths.
func TestPrivateWorkReplay(t *testing.T) {
	file := os.Getenv("PICHAT_HISTORY_ARCHIVE")
	if file == "" {
		t.Skip("set PICHAT_HISTORY_ARCHIVE to a local task export")
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal("unreadable history archive")
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal("invalid gzip")
	}
	defer z.Close()
	r := tar.NewReader(io.LimitReader(z, 512<<20))
	data := map[string][]obj{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal("invalid archive")
		}
		if !h.FileInfo().Mode().IsRegular() || path.Base(path.Dir(h.Name)) != "all" {
			continue
		}
		name := path.Base(h.Name)
		switch name {
		case "principals.json", "groups.json", "members.json", "bot_helpers.json", "tasks_full_nested.json", "task_linked_messages.json", "task_events.json", "decisions.json", "jobs.json", "swarm_runs.json", "swarm_links.json", "direct_requests.json":
		default:
			continue
		}
		if h.Size > 128<<20 || data[name] != nil {
			t.Fatal("ambiguous or oversized history table")
		}
		var rows []obj
		if err := json.NewDecoder(r).Decode(&rows); err != nil {
			t.Fatal("invalid table", name)
		}
		data[name] = rows
	}
	tasks := data["tasks_full_nested.json"]
	if len(tasks) == 0 || len(data) < 11 || data["task_events.json"] == nil {
		t.Fatal("missing all/ JSON tables")
	}
	e := newEnv(t)
	tx, err := e.s.db.W.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(sql, args...); err != nil {
			t.Fatalf("import failed for %s (%T)", strings.Fields(sql)[2], err)
		}
	}
	exec("PRAGMA defer_foreign_keys=ON")
	// Column and table names below are constants, not supplied by the archive.
	insert := func(table, source, columns string) {
		keys := strings.Split(columns, ",")
		stmt, err := tx.Prepare("INSERT INTO " + table + " (" + columns + ") VALUES (" + strings.Repeat("?,", len(keys)-1) + "?)")
		if err != nil {
			t.Fatalf("schema error in %s: %v", table, err)
		}
		defer stmt.Close()
		for i, row := range data[source+".json"] {
			args := make([]any, len(keys))
			for j, key := range keys {
				args[j] = row[key]
			}
			if _, err := stmt.Exec(args...); err != nil {
				// SQLite constraint names are static. Omit values in other errors.
				if strings.Contains(err.Error(), "constraint failed:") {
					t.Fatalf("invalid %s row %d (%s)", table, i, strings.Split(err.Error(), "constraint failed:")[0])
				}
				t.Fatalf("invalid %s row %d (%T)", table, i, err)
			}
		}
	}
	for i, p := range data["principals.json"] {
		p["name"] = fmt.Sprintf("fixture%d", i)
		p["display_name"] = p["name"]
	}
	for i, m := range data["members.json"] {
		m["nick"] = fmt.Sprintf("member%d", i)
	}
	for _, g := range data["groups.json"] {
		g["name"] = "fixture"
	}
	insert("principals", "principals", "id,kind,name,display_name,owner_id,disabled,created_at,deleted_at")
	insert("groups", "groups", "id,kind,name,owner_id,last_seq,created_at,work_of")
	insert("members", "members", "group_id,principal_id,nick,role,joined_at")
	insert("bot_helpers", "bot_helpers", "bot_id,helper_id,created_at")
	insert("messages", "task_linked_messages", "group_id,seq,author_id,kind,body,created_at,recalled_at")
	insert("tasks", "tasks_full_nested", "id,group_id,title,note,status,assignee_id,source_seq,created_by,created_at,updated_by,updated_at,done_at,risk,review_rounds,progress,progress_at,blocked_by,block_count,goal,delivery_seq,delivered_by,independent_review,reviewer_id,reviewed_by,lead_id,freeze_reason,scope_version,rejected_seq,depends_on,review_of,rework_of")
	insert("task_events", "task_events", "id,task_id,group_id,at,actor_id,kind,status,assignee_id,title,detail")
	insert("decisions", "decisions", "id,group_id,seq,agent_id,ask_to,question,options,status,created_at,task_id,task_approval")
	insert("swarm_runs", "swarm_runs", "id,group_id,lead_id,origin,source_seq,state,revision,plan,created_at,updated_at,next_check")
	insert("swarm_links", "swarm_links", "task_id,run_id,step,archived")
	for _, j := range data["jobs.json"] {
		exec(`INSERT INTO jobs(id,agent_id,group_id,label,commander,secret_hash,timeout_min,status,started_at,swarm_task)
   VALUES(?,?,?,'fixture',?,zeroblob(32),?,?,?,coalesce(?,''))`, j["id"], j["agent_id"], j["group_id"], j["commander"], j["timeout_min"], j["status"], j["started_at"], j["swarm_task"])
	}
	var linked, retired, orphaned int
	if err := tx.QueryRow(`SELECT count(t.id),count(DISTINCT CASE WHEN t.id IS NULL THEN e.task_id END),sum(t.id IS NULL)
 FROM task_events e LEFT JOIN live_tasks t ON t.id=e.task_id AND t.group_id=e.group_id`).Scan(&linked, &retired, &orphaned); err != nil {
		t.Fatal("invalid history counts")
	}
	if linked+orphaned != len(data["task_events.json"]) {
		t.Fatal("incomplete historical coverage")
	}
	var wakeCount int
	counters := map[string]int{}
	for i, raw := range tasks {
		card, err := e.s.loadTask(tx, raw["id"].(string))
		if err != nil || card.Status != raw["status"] || card.GroupID != raw["group_id"] || card.Title != raw["title"] {
			t.Fatalf("wrong task mapping at row %d", i)
		}
		counters[card.Status]++
		// A routing snapshot, not an instruction to reopen historical work.
		closed := card.Status == "done" || card.Status == "cancelled"
		who, role := card.AssigneeID, "assignee"
		switch {
		case closed:
			counters["closed"]++
		case card.FreezeReason != "" || card.DecisionState == "open":
			counters["hold"]++
		case needsReview(card):
			counters["review"]++
			who, role = card.ReviewerID, "reviewer"
			if who == "" {
				who = fallbackReviewerInGroup(tx, card)
			}
			if who != "" && who == card.DeliveredBy {
				t.Fatalf("self review at row %d", i)
			}
			if who == "" {
				counters["missing_reviewer"]++
			}
		case card.Status == "blocked":
			counters["blocked_check"]++
		case card.DeliverySeq > 0:
			counters["check_delivery"]++
		default:
			counters["check_assignment"]++
		}
		if card.SwarmID != "" {
			counters["swarm"]++
		}
		if who == "" {
			who, role = card.CreatedBy, "supervisor"
		}
		a := &actor{ID: who, RunLabel: card.GroupID, ExecutionID: fmt.Sprintf("private-replay-%d", i), TokenKind: "run"}
		if err := pinDirections(tx, a.ID, a.ExecutionID, a.RunLabel, 0); err != nil {
			t.Fatalf("pin row %d", i)
		}
		h, err := e.s.handoff(tx, a, card, role)
		if err != nil {
			t.Fatalf("failed handoff row %d (%T)", i, err)
		}
		if h["status"] != card.Status || h["title"] != card.Title || h["goal"] != card.Goal || h["deliverySeq"] != card.DeliverySeq || h["scopeVersion"] != card.ScopeVersion || h["taskId"] != card.ID || h["role"] != role {
			t.Fatalf("lost current evidence at row %d", i)
		}
		if closed && h["hold"] != true {
			t.Fatalf("reopened closed task %d", i)
		}
		if card.Status == "blocked" && card.BlockedBy != "" && h["blockedBy"] == "" {
			t.Fatalf("dropped blocker at row %d", i)
		}
		if h["lastRejection"] != nil {
			counters["rejection_context"]++
		}
		if h["sourceSeq"] != nil {
			counters["source"]++
		}
		if h["deliverySeq"].(int64) > 0 {
			counters["delivery"]++
		}
		for _, dep := range h["inputs"].([]inputVersion) {
			var group string
			err = tx.QueryRow("SELECT group_id FROM live_tasks WHERE id=?", dep.Task).Scan(&group)
			if err != nil && err != sql.ErrNoRows {
				t.Fatal("lookup")
			}
			if dep.External && (dep.Task != "" || dep.Scope != 0 || dep.Status != "external") {
				t.Fatalf("exposed private predecessor at row %d", i)
			}
			if group != card.GroupID && (dep.Seq != 0 || dep.Ready) {
				t.Fatalf("invalid upstream at row %d", i)
			}
			counters["dependencies"]++
		}
		if err := checkBrief(tx, a, card); (err != nil) != (h["missingSource"] == true) {
			t.Fatalf("receipt mismatch at row %d", i)
		}
		counters["handoffs"]++
	}
	for _, v := range data["task_events.json"] {
		if v["kind"] == "rejected" {
			counters["rejections"]++
			if text, _ := v["detail"].(string); lessonFor(text) != nil {
				counters["checklist_matches"]++
			}
		}
	}
	// A separate counterfactual opt-in window in the same rollback.
	// A matching phrase by itself never promotes a lesson. Preserve
	// only direct requests whose source and membership are in the export.
	for _, d := range data["direct_requests.json"] {
		exec(`INSERT INTO direct_requests(group_id,seq,agent_id,created_at,owner_direction)
        SELECT ?1,?2,?3,?4,?5 WHERE EXISTS(SELECT 1 FROM messages m JOIN members b ON b.group_id=m.group_id
          WHERE m.group_id=?1 AND m.seq=?2 AND b.principal_id=?3 AND m.recalled_at IS NULL)`,
			d["group_id"], d["seq"], d["agent_id"], d["created_at"], d["owner_direction"])
	}
	var since, at int64
	if err := tx.QueryRow("SELECT coalesce(min(at),0),coalesce(max(at),0) FROM task_events").Scan(&since, &at); err != nil {
		t.Fatal("invalid historical timeline")
	}
	agents, err := scanStrings(tx.Query("SELECT id FROM principals WHERE kind='agent'"))
	if err != nil {
		t.Fatal("agent list")
	}
	for _, agent := range agents {
		if err := e.s.collectLessons(tx, agent, memoryPolicy{Read: true, Extract: true, extractSince: since}, at); err != nil {
			t.Fatalf("lesson replay (%T)", err)
		}
	}
	stats, err := readMemories(tx, "WHERE m.source='agent'")
	if err != nil {
		t.Fatal("replay evidence")
	}
	for _, m := range stats {
		if m.Group == "" || m.Shared || m.Confirmed || m.Source != "agent" || m.status(at) == "active" && (m.Proofs < 2 || m.LessonKey == "") {
			t.Fatal("a draft bypassed its evidence or scope")
		}
		if m.LessonKey != "" {
			counters["checks_"+m.status(at)]++
			counters["verified_proofs"] += m.Proofs
		} else {
			counters["draft_preferences"]++
		}
	}
	if err := tx.QueryRow("SELECT count(*) FROM wakes").Scan(&wakeCount); err != nil || wakeCount != 0 {
		t.Fatal("dry-run emitted a wake")
	}
	noSource, err := countInt(tx, "SELECT count(*) FROM run_task_briefs b LEFT JOIN live_tasks t ON t.id=b.task_id AND t.group_id=b.group_id WHERE t.id IS NULL")
	if err != nil || noSource != 0 || counters["handoffs"] != len(tasks) {
		t.Fatal("unexpected dispatch or unprocessed task")
	}
	t.Logf("local dry run, cards=%d, events=%d, linked=%d, orphan events ignored=%d, absent cards=%d, wakes=%d, counts=%v", len(tasks), linked+orphaned, linked, orphaned, retired, wakeCount, counters)
}
