package server

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"pichat/internal/store"
)

// The task itself remains the authority for approvals, evidence and assignment.
// A presentation or a preview cannot follow an edit, even two edits in one ms.
func taskDigest(t *taskRow) string {
	return taskContentDigest(t, false)
}

// v1.20 included scheduling details but did not have human summaries.
// Only accept an exact match of the old record, including its scheduling
// fields. Never let an old digest mask a newly added human summary.
func matchesTaskDigest(t *taskRow, digest string) bool {
	if t == nil || digest == "" {
		return false
	}
	return taskDigest(t) == digest || (t.HumanSummary == "" && taskContentDigest(t, true) == digest)
}

func taskContentDigest(t *taskRow, legacy bool) string {
	fields := []any{
		t.ID, t.GroupID, t.Title, t.Goal, t.Note, t.Status, t.UpdatedAt, t.CreatedAt, t.DoneAt, t.UpdatedBy,
		t.SourceSeq, t.DeliverySeq, t.DeliveredBy, t.ReviewedBy, t.ReviewerID, t.AssigneeID,
		t.Risk, t.IndependentReview, t.LeadID, t.ApprovalID, t.FreezeReason, t.ScopeVersion, t.Rounds,
		t.DecisionState, t.RejectedSeq, t.Progress, t.ProgressAt,
	}
	if legacy {
		fields = append(fields, t.BlockedBy, t.BlockedAt, t.BlockCount, t.NextCheckAt)
	} else {
		fields = append(fields, t.HumanSummary, t.BlockedBy, t.BlockedAt)
	}
	fields = append(fields, t.taskDependencies, t.SwarmID, t.SwarmStep)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(mustJSON(fields))))
}

func historyChanged() error {
	return errf(409, "history_changed", "任务或权限有变化，请重新核对清单")
}

func historyIDs(ts []taskRow) []string {
	ids := make([]string, len(ts))
	for i := range ts {
		ids[i] = ts[i].ID
	}
	return ids
}

// Evaluate permissions, open decisions, active processes and the *whole*
// dependency graph in the same snapshot. A protected leaf protects all its
// ancestors. References within a removable line are allowed.
func removalIssues(tx *sql.Tx, viewer string, ts []taskRow, automatic bool) (map[string]string, error) {
	issues := map[string]string{}
	if len(ts) == 0 {
		return issues, nil
	}
	ids := historyIDs(ts)
	set := map[string]bool{}
	for i := range ts {
		t := &ts[i]
		set[t.ID] = true
		switch {
		case t.FreezeReason != "":
			issues[t.ID] = "frozen"
		case automatic && (t.Status == "doing" || t.Risk == "high" || t.DeliverySeq > 0 || t.IndependentReview || t.SwarmID != "" || t.NextCheckAt > 0):
			issues[t.ID] = "protected"
		}
	}
	rows, err := tx.Query(`SELECT t.id,
   CASE
    WHEN m.role IS NULL OR (m.role NOT IN ('owner','admin') AND t.created_by<>?2) THEN 'permission'
    WHEN r.state IS NOT NULL AND r.state NOT IN ('completed','cancelled') THEN 'swarm'
    WHEN EXISTS(SELECT 1 FROM decisions d WHERE d.task_id=t.id AND d.status='open') THEN 'decision'
    WHEN EXISTS(SELECT 1 FROM jobs j WHERE (j.swarm_task=t.id OR j.task_id=t.id) AND (j.status='running' OR (j.queued=0 AND j.exit_code IS NULL)))
     OR EXISTS(SELECT 1 FROM swarm_helpers h WHERE h.task_id=t.id AND (h.state IN ('running','queued','stopping')
      OR (h.started_at>0 AND h.reported_exit_at=0 AND h.state NOT IN ('done','failed')))) THEN 'running'
    ELSE '' END
   FROM json_each(?1) x JOIN live_tasks t ON t.id=x.value
   LEFT JOIN members m ON m.group_id=t.group_id AND m.principal_id=?2
   LEFT JOIN swarm_links l ON l.task_id=t.id LEFT JOIN swarm_runs r ON r.id=l.run_id`, mustJSON(ids), viewer)
	if err != nil {
		return nil, err
	}
	found := 0
	for rows.Next() {
		var id, reason string
		if err = rows.Scan(&id, &reason); err != nil {
			rows.Close()
			return nil, err
		}
		found++
		if reason != "" {
			issues[id] = reason
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if found != len(ts) {
		return nil, historyChanged()
	}

	// Ignore retired Swarm cards. Their immutable links are kept for audit.
	rows, err = tx.Query(`SELECT t.id,d.value FROM live_tasks t, json_each(t.depends_on) d
    WHERE (t.group_id IN (SELECT t2.group_id FROM json_each(?1) x JOIN tasks t2 ON t2.id=x.value)
      OR EXISTS(SELECT 1 FROM groups g WHERE g.id=t.group_id AND g.work_of IS NOT NULL))
    AND NOT EXISTS(SELECT 1 FROM swarm_links l WHERE l.task_id=t.id AND l.archived=1)`, mustJSON(ids))
	if err != nil {
		return nil, err
	}
	upstream := map[string][]string{}
	var queue []string
	for rows.Next() {
		var child, parent string
		if err = rows.Scan(&child, &parent); err != nil {
			rows.Close()
			return nil, err
		}
		if !set[parent] {
			continue
		}
		if !set[child] || issues[child] != "" {
			queue = append(queue, parent)
		}
		upstream[child] = append(upstream[child], parent)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if issues[id] != "" {
			continue
		}
		issues[id] = "dependency"
		queue = append(queue, upstream[id]...)
	}
	return issues, nil
}

// One event per group even if an entire line (thousands of tasks) was moved.
// No task descriptions or private previews go on the shared event stream.
func (s *Server) historyReset(tx *sql.Tx, after *[]func(), groups map[string]bool) error {
	for gid := range groups {
		if err := s.emit(tx, after, gid, "task_reset", obj{"groupId": gid}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) moveToTrash(tx *sql.Tx, after *[]func(), viewer, label string, ts []taskRow) (string, error) {
	if len(ts) == 0 {
		return "", nil
	}
	batch := store.NewID("bin_")
	ids := mustJSON(historyIDs(ts))
	if _, err := tx.Exec(`INSERT INTO task_trash(task_id,actor,batch,label,removed_at)
   SELECT value,?,?,?,? FROM json_each(?)`, viewer, batch, label, now(), ids); err != nil {
		return "", err
	}
	// Old follow-ups should never wake workers, including after a restore.
	if _, err := tx.Exec(`DELETE FROM alarms WHERE task_id IN (SELECT value FROM json_each(?))`, ids); err != nil {
		return "", err
	}
	groups := map[string]bool{}
	for i := range ts {
		groups[ts[i].GroupID] = true
	}
	return batch, s.historyReset(tx, after, groups)
}

// POST /task-history/clear. With no signature this is a preview only. Resolve
// exact prefixes server-side before any display, search or pagination limits.
func (s *Server) clearTaskHistory(c *ctx) (any, error) {
	var req struct{ GroupID, TaskID, Line, Confirm string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.GroupID == "" || (req.TaskID == "") == (req.Line == "") {
		return nil, badRequest("请求参数无效")
	}
	var out obj
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if _, err := s.role(tx, c.a, req.GroupID); err != nil {
			return err
		}
		query := taskSelect + ` WHERE t.group_id=? AND coalesce(sl.archived,0)=0 AND `
		args := []any{req.GroupID}
		if req.TaskID != "" {
			query += "t.id=?"
			args = append(args, req.TaskID)
		} else {
			query += prefixedTitleCond
		}
		ts, err := scanTasks(tx.Query(query+" ORDER BY t.created_at,t.id", args...))
		if err != nil {
			return err
		}
		if req.Line != "" {
			ts = slices.DeleteFunc(ts, func(t taskRow) bool { name, depth := workstreamPrefix(t.Title); return depth == 0 || name != req.Line })
			// As in the overview, a bare ASCII [tag] only becomes a line
			// with at least one child in this group.
			if !slices.ContainsFunc(ts, func(t taskRow) bool { _, depth := workstreamPrefix(t.Title); return depth > 1 }) {
				ts = slices.DeleteFunc(ts, func(t taskRow) bool { return strings.HasPrefix(t.Title, "[") })
			}
		}
		if len(ts) == 0 {
			return errf(404, "not_found", "任务不存在或你看不到它")
		}
		issues, err := removalIssues(tx, c.a.ID, ts, false)
		if err != nil {
			return err
		}
		label := req.Line
		if label == "" {
			label = ts[0].Title
		}
		h := sha256.New()
		fmt.Fprintln(h, mustJSON([]string{c.a.ID, req.GroupID, req.TaskID, req.Line}))
		var eligible []taskRow
		list := make([]obj, 0, len(ts))
		checks := 0
		for i := range ts {
			t := &ts[i]
			fmt.Fprintln(h, taskDigest(t), issues[t.ID], t.NextCheckAt)
			list = append(list, obj{"id": t.ID, "title": t.Title, "status": t.Status, "updatedAt": t.UpdatedAt, "protected": issues[t.ID]})
			if issues[t.ID] == "" {
				eligible = append(eligible, *t)
				if t.NextCheckAt > 0 {
					checks++
				}
			}
		}
		// Confirm the same human-readable titles the owner saw alongside
		// the originals. A personal rewrite never changes the deletion scope.
		attachTaskReadings(tx, c.a.ID, ts, list)
		for _, entry := range list {
			if r, ok := entry["reading"].(taskReading); ok {
				delete(entry, "reading")
				entry["displayTitle"] = r.Title
				fmt.Fprintln(h, entry["id"], mustJSON(r.Title))
			}
		}
		signature := fmt.Sprintf("%x", h.Sum(nil))
		if req.Confirm == "" {
			out = obj{"confirm": signature, "entries": list, "count": len(eligible), "checks": checks}
			return nil
		}
		if req.Confirm != signature || len(eligible) == 0 {
			return historyChanged()
		}
		batch, err := s.moveToTrash(tx, after, c.a.ID, label, eligible)
		out = obj{"batch": batch, "count": len(eligible)}
		return err
	})
	return out, err
}

func (s *Server) taskTrash(c *ctx) (any, error) {
	rows, err := s.db.R.Query(`SELECT b.batch,t.group_id,b.label,b.removed_at,count(*),
   CASE WHEN g.kind='dm' THEN COALESCE((SELECT p.display_name FROM members m2 JOIN principals p ON p.id=m2.principal_id WHERE m2.group_id=g.id AND p.id<>?1 LIMIT 1),'') ELSE g.name END,
   group_concat(substr(t.title,1,64),' · ') FILTER(WHERE rn<=3)
   FROM (SELECT t.id,t.group_id,t.title,b.batch,row_number() OVER(PARTITION BY b.batch,t.group_id ORDER BY t.id) rn FROM tasks t JOIN task_trash b ON t.id=b.task_id WHERE b.actor=?1) t
   JOIN task_trash b ON t.id=b.task_id JOIN groups g ON g.id=t.group_id JOIN members m ON m.group_id=t.group_id AND m.principal_id=?1
   GROUP BY b.batch,t.group_id ORDER BY b.removed_at DESC,b.batch,t.group_id`, c.a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []obj{}
	for rows.Next() {
		var batch, gid, label, name, sample string
		var at int64
		var n int
		if err := rows.Scan(&batch, &gid, &label, &at, &n, &name, &sample); err != nil {
			return nil, err
		}
		items = append(items, obj{"batch": batch, "groupId": gid, "label": label, "groupName": name, "at": at, "count": n, "sample": sample})
	}
	return obj{"batches": items}, rows.Err()
}

func (s *Server) restoreTaskHistory(c *ctx) (any, error) {
	var req struct{ GroupID, Batch string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	var count int
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, req.GroupID)
		if err != nil {
			return err
		}
		ids, err := scanStrings(tx.Query(`SELECT t.id FROM task_trash b JOIN tasks t ON t.id=b.task_id
      WHERE b.actor=? AND b.batch=? AND t.group_id=?`, c.a.ID, req.Batch, req.GroupID))
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return historyChanged()
		}
		raw := mustJSON(ids)
		if !isManager(role) {
			n, err := countInt(tx, `SELECT count(*) FROM tasks WHERE created_by<>? AND id IN (SELECT value FROM json_each(?))`, c.a.ID, raw)
			if err != nil {
				return err
			}
			if n > 0 {
				return errForbidden()
			}
		}
		if _, err = tx.Exec(`DELETE FROM task_trash WHERE task_id IN (SELECT value FROM json_each(?))`, raw); err != nil {
			return err
		}
		var missing bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM json_each(?) x JOIN tasks t ON t.id=x.value JOIN json_each(t.depends_on) d
     WHERE NOT EXISTS(SELECT 1 FROM live_tasks p WHERE p.id=d.value AND p.group_id=t.group_id))`, raw).Scan(&missing); err != nil {
			return err
		}
		if missing {
			return errf(409, "predecessor_missing", "请先恢复这些任务依赖的前置任务")
		}
		count = len(ids)
		return s.historyReset(tx, after, map[string]bool{req.GroupID: true})
	})
	return obj{"count": count}, err
}
