package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

type tidyProposal struct {
	reading                              taskReading
	id, digest, reason, content, sources string
	pos                                  int
}

// A review sees only current membership, and never gets a snapshot of raw
// data that has since changed. Read large jobs page by page.
func tidyProposals(tx *sql.Tx, j *tidyJob, after, limit int, onlyRemoval bool) ([]tidyProposal, map[string]*taskRow, error) {
	rows, err := tx.Query(`SELECT i.pos,i.task_id,i.digest,i.reason,i.content,i.sources FROM task_tidy_items i
 JOIN live_tasks t ON t.id=i.task_id JOIN members m ON m.group_id=t.group_id AND m.principal_id=?1
 WHERE i.job_id=?2 AND i.state='ready' AND i.pos>?3 AND (?4=0 OR i.reason<>'') ORDER BY i.pos LIMIT ?5`, j.Owner, j.ID, after, onlyRemoval, limit)
	if err != nil {
		return nil, nil, err
	}
	var proposals []tidyProposal
	var ids []string
	for rows.Next() {
		var a tidyProposal
		if err = rows.Scan(&a.pos, &a.id, &a.digest, &a.reason, &a.content, &a.sources); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if err = json.Unmarshal([]byte(a.content), &a.reading); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if peer := a.reading.Related; peer != nil {
			ids = append(ids, peer.ID)
		}
		proposals = append(proposals, a)
		ids = append(ids, a.id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	tasks := map[string]*taskRow{}
	if len(ids) > 0 {
		ts, err := scanTasks(tx.Query(taskSelect+tidyVisible+` AND t.id IN (SELECT value FROM json_each(?2))`, j.Owner, mustJSON(ids)))
		if err != nil {
			return nil, nil, err
		}
		for i := range ts {
			tasks[ts[i].ID] = &ts[i]
		}
	}
	return proposals, tasks, nil
}

// Revalidate a proposed deletion against today's permissions and dependency
// graph. Excluding a dependent in review must also preserve its prerequisites.
func tidyRemovals(tx *sql.Tx, j *tidyJob, selected map[string]bool) ([]taskRow, map[string]string, error) {
	proposals, tasks, err := tidyProposals(tx, j, 0, -1, true)
	if err != nil {
		return nil, nil, err
	}
	var candidates []taskRow
	for _, a := range proposals {
		if selected != nil && !selected[a.id] {
			continue
		}
		if t := tasks[a.id]; matchesTaskDigest(t, a.digest) && a.reading.current(t, tasks) && a.reason != "" && a.reason == t.removalProof() {
			candidates = append(candidates, *t)
		}
	}
	issues, err := removalIssues(tx, j.Owner, candidates, true)
	if err != nil {
		return nil, nil, err
	}
	kept := slices.DeleteFunc(candidates, func(t taskRow) bool { return issues[t.ID] != "" })
	return kept, issues, nil
}

func (s *Server) tidyPreview(c *ctx) (any, error) {
	after, _, err := qInt(c, "after")
	if err != nil {
		return nil, err
	}
	if after < 0 {
		return nil, badRequest("请求参数无效")
	}
	onlyRemoval := c.r.URL.Query().Get("filter") == "remove"
	txCtx, txCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer txCancel()
	tx, err := s.db.R.BeginTx(txCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	user := c.a.ID
	gids, err := scanStrings(tx.Query(workstreamGroups, user))
	if err != nil {
		return nil, err
	}
	j, err := s.loadTidy(tx, user)
	if err != nil {
		return nil, err
	}
	if j == nil || j.ID != c.r.URL.Query().Get("id") || j.State != "review" && j.State != "paused" {
		return nil, historyChanged()
	}
	candidates, issues, err := tidyRemovals(tx, j, nil)
	if err != nil {
		return nil, err
	}
	const pageSize = 30
	proposals, tasks, err := tidyProposals(tx, j, int(after), pageSize+1, onlyRemoval)
	if err != nil {
		return nil, err
	}
	next := 0
	if len(proposals) > pageSize {
		next = proposals[pageSize-1].pos
		proposals = proposals[:pageSize]
	}
	entries := []obj{}
	for _, a := range proposals {
		t := tasks[a.id]
		if !matchesTaskDigest(t, a.digest) || !a.reading.current(t, tasks) {
			entries = append(entries, obj{"id": a.id, "stale": true})
			continue
		}
		reading := a.reading.public()
		if t.GroupKind == "dm" {
			t.GroupName = ""
		}
		entries = append(entries, obj{"id": t.ID, "title": t.Title, "groupId": t.GroupID, "groupName": t.GroupName, "note": t.Note,
			"goal": t.Goal, "progress": t.Progress, "blockedBy": t.BlockedBy, "historyHint": reading.hint(t), "blockedAt": t.BlockedAt, "deliverySeq": t.DeliverySeq, "updatedAt": t.UpdatedAt, "status": t.Status,
			"reading": reading, "reason": a.reason, "protected": issues[t.ID]})
	}
	if err := c.r.Context().Err(); err != nil {
		return nil, err
	}
	if err = s.finishWorkstreamRead(tx, user, gids); err != nil {
		return nil, err
	}
	return obj{"entries": entries, "next": next, "removable": historyIDs(candidates)}, nil
}

func (s *Server) applyTidy(tx *sql.Tx, after *[]func(), job *tidyJob, ids []string) error {
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	var remove []taskRow
	if len(ids) > 0 {
		var err error
		remove, _, err = tidyRemovals(tx, job, selected)
		if err != nil {
			return err
		}
	}
	deleted := map[string]bool{}
	for i := range remove {
		deleted[remove[i].ID] = true
	}
	stmt, err := tx.Prepare(`INSERT INTO task_readings(user_id,task_id,digest,content,job_id,sources)
 VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,task_id) DO UPDATE SET digest=excluded.digest,content=excluded.content,job_id=excluded.job_id,sources=excluded.sources`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	updated, pos := 0, 0
	for {
		proposals, tasks, err := tidyProposals(tx, job, pos, 300, false)
		if err != nil {
			return err
		}
		for _, a := range proposals {
			pos = a.pos
			t := tasks[a.id]
			if !matchesTaskDigest(t, a.digest) || deleted[a.id] || !a.reading.current(t, tasks) || (a.reading.Related != nil && deleted[a.reading.Related.ID]) {
				continue
			}
			if _, err = stmt.Exec(job.Owner, a.id, taskDigest(t), a.content, job.ID, a.sources); err != nil {
				return err
			}
			updated++
		}
		if len(proposals) < 300 {
			break
		}
	}
	if _, err = s.moveToTrash(tx, after, job.Owner, "", remove); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE task_tidy SET state='applied',updated_at=?,applied=?,removed=?,error='',instruction='',lease='',expires=0 WHERE id=?`, now(), updated, len(remove), job.ID); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM task_tidy_items WHERE job_id=?`, job.ID)
	return err
}
