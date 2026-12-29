package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"unicode/utf8"

	"pichat/internal/store"
)

// A single claim is a short, read-only inference in one group. The listener
// keeps its normal conversations, tools, credentials and workspace out of it.
const (
	tidyLeaseMS = 3 * 60 * 1000
	// Explicit single-record mode is for slow local inference. Leave a
	// minute to submit the completed answer before the lease expires.
	tidySingleSeconds = 9 * 60
)

func (s *Server) workerTidy(tx *sql.Tx, a *actor) (*tidyJob, error) {
	if err := currentActor(tx, a); err != nil {
		return nil, err
	}
	var owner string
	err := tx.QueryRow(`SELECT j.owner FROM task_tidy j
 JOIN principals p ON p.id=j.agent AND p.owner_id=j.owner AND p.handoff_note_seq=j.epoch
 JOIN principals u ON u.id=j.owner AND u.kind='human' AND u.disabled=0 AND u.deleted_at IS NULL
 WHERE j.agent=? AND j.state='running' AND p.successor_id IS NULL AND p.deleted_at IS NULL AND p.disabled=0`, a.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.loadTidy(tx, owner)
}

type tidyItem struct {
	pos, attempts int
	sources       string
	id, digest    string
	refs          []tidyRef
	peers         []tidyPeer
}

func (a tidyItem) sourceIDs() string {
	ids := make([]string, 0, len(a.peers))
	for _, p := range a.peers {
		ids = append(ids, p.id)
	}
	return mustJSON(ids)
}

func tidyBatch(tx *sql.Tx, job *tidyJob, state string, limit int) ([]tidyItem, map[string]*taskRow, error) {
	rows, err := tx.Query(`SELECT pos,task_id,digest,attempts,candidates,sources FROM task_tidy_items WHERE job_id=? AND state=? ORDER BY pos LIMIT ?`, job.ID, state, limit)
	if err != nil {
		return nil, nil, err
	}
	items := []tidyItem{}
	ids := []string{}
	for rows.Next() {
		var a tidyItem
		var refs string
		if err = rows.Scan(&a.pos, &a.id, &a.digest, &a.attempts, &refs, &a.sources); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if err = json.Unmarshal([]byte(refs), &a.refs); err != nil {
			rows.Close()
			return nil, nil, err
		}
		items = append(items, a)
		ids = append(ids, a.id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	index := map[string]*taskRow{}
	if len(items) > 0 {
		ts, err := scanTasks(tx.Query(taskSelect+tidyVisible+` AND t.id IN(SELECT value FROM json_each(?2))`, job.Owner, mustJSON(ids)))
		if err != nil {
			return nil, nil, err
		}
		for i := range ts {
			index[ts[i].ID] = &ts[i]
		}
	}
	return items, index, loadTidyPeers(tx, job, items, index)
}

func finishTidyBatch(tx *sql.Tx, id, problem string) error {
	state := "running"
	if problem != "" {
		state = "paused"
	} else {
		var more bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_tidy_items WHERE job_id=? AND state='queued')`, id).Scan(&more); err != nil {
			return err
		}
		if !more {
			state = "review"
		}
	}
	if state != "running" {
		if err := reconcileTidy(tx, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`UPDATE task_tidy SET state=?,error=?,lease='',expires=0,updated_at=? WHERE id=?`, state, problem, now(), id)
	return err
}

// Only offer shared labels if every item is actually connected to a
// source for that label. Recency alone can anchor an unrelated task to the
// previous batch's subject, especially with small local models.
func tidyTopics(items []obj) []string {
	var common []string
	for i, item := range items {
		peers, _ := item["peers"].([]tidyPeer)
		var labels []string
		for _, p := range peers {
			if p.Topic != "" && (i == 0 || slices.Contains(common, p.Topic)) && !slices.Contains(labels, p.Topic) {
				labels = append(labels, p.Topic)
			}
		}
		common = labels
		if len(common) == 0 {
			return nil
		}
	}
	return common
}

func (s *Server) tidyClaim(c *ctx) (any, error) {
	limit, _ := strconv.Atoi(c.r.URL.Query().Get("limit"))
	if limit < 1 || limit > 8 {
		limit = 8
	}
	leaseMS := int64(tidyLeaseMS)
	if limit == 1 {
		leaseMS = (tidySingleSeconds + 60) * 1000
	}
	out := obj{}
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		j, err := s.workerTidy(tx, c.a)
		if err != nil || j == nil {
			return err
		}
		if j.Expires > now() {
			out["pending"] = true
			return nil
		}
		s.tidySignal(after, j.Owner, "task_tidy_progress")
		if j.Lease != "" {
			if _, err = tx.Exec(`UPDATE task_tidy_items SET state='queued' WHERE job_id=? AND state='active'`, j.ID); err != nil {
				return err
			}
		}
		group := ""
		size := 0
		payload := []obj{}
		var positions []int
		for len(payload) == 0 {
			items, index, err := tidyBatch(tx, j, "queued", limit)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				return finishTidyBatch(tx, j.ID, "")
			}
			for _, item := range items {
				t := index[item.id]
				if t == nil || taskDigest(t) != item.digest {
					if _, err = tx.Exec(`UPDATE task_tidy_items SET state='skipped' WHERE job_id=? AND pos=?`, j.ID, item.pos); err != nil {
						return err
					}
					continue
				}
				if group != "" && group != t.GroupID {
					break
				}
				if item.attempts >= 2 {
					return finishTidyBatch(tx, j.ID, "expired")
				}
				x, err := readTaskExcerpts(tx, t)
				if err != nil {
					return err
				}
				input := tidySource(t, item.pos, x)
				if len(item.peers) > 0 {
					input["peers"] = item.peers
				}
				n := utf8.RuneCountInString(mustJSON(input))
				if size > 0 && size+n > 14000 {
					break
				}
				group = t.GroupID
				size += n
				payload = append(payload, input)
				positions = append(positions, item.pos)
				if _, err = tx.Exec(`UPDATE task_tidy_items SET sources=? WHERE job_id=? AND pos=?`, item.sourceIDs(), j.ID, item.pos); err != nil {
					return err
				}
			}
		}
		lease := store.RandString(24)
		at := now()
		if _, err = tx.Exec(`UPDATE task_tidy_items SET state='active',attempts=attempts+1
    WHERE job_id=? AND pos IN(SELECT value FROM json_each(?))`, j.ID, mustJSON(positions)); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE task_tidy SET lease=?,expires=?,updated_at=? WHERE id=?`, lease, at+leaseMS, at, j.ID); err != nil {
			return err
		}
		out = obj{"id": j.ID, "lease": lease, "model": j.Model, "instruction": maskTidySecrets(j.Instruction), "lang": j.Lang, "items": payload, "topics": tidyTopics(payload), "now": j.Created}
		if limit == 1 {
			out["timeoutSeconds"] = tidySingleSeconds
		}
		return nil
	})
	return out, err
}

func (s *Server) tidyResult(c *ctx) (any, error) {
	var req struct {
		ID, Lease, Error string
		Items            []tidySuggestion
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if len(req.Items) > 8 {
		return nil, badRequest("请求参数无效")
	}
	var more bool
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		j, err := s.workerTidy(tx, c.a)
		if err != nil {
			return err
		}
		if j == nil || req.ID != j.ID || j.Lease == "" || req.Lease != j.Lease || j.Expires <= now() {
			return historyChanged()
		}
		items, index, err := tidyBatch(tx, j, "active", 8)
		if err != nil {
			return err
		}
		problem := req.Error
		switch problem {
		case "", "invalid", "provider", "timeout", "quota", "unavailable":
		default:
			problem = "provider"
		}
		results := map[int]tidySuggestion{}
		for _, r := range req.Items {
			if _, dup := results[r.Pos]; dup {
				problem = "invalid"
			}
			results[r.Pos] = r
		}
		failed := 0
		for _, item := range items {
			t := index[item.id]
			state, content, reason := "failed", "", ""
			if t == nil || taskDigest(t) != item.digest || item.sources != item.sourceIDs() {
				state = "skipped"
			} else if r, ok := results[item.pos]; ok && problem == "" {
				x, err := readTaskExcerpts(tx, t)
				if err != nil {
					return err
				}
				if reading, quote, valid := r.validate(t, x); valid {
					reading.keepDistinctTitle(t, item.peers)
					reading.restrictSparseInference(t, x)
					reading.Related = r.comparison(t, item.peers)
					reading.checkPendingReply(t, item.peers)
					reading.checkHandoff(t, item.peers)
					if link := reading.Related; link != nil {
						if link.Kind == "conflict" || link.Kind == "checkReceipt" {
							// A separate access issue, missing evidence or a
							// rejection still deserves its specific label.
							hint := reading.hint(t)
							if link.Kind == "conflict" || (!quietCategory(hint) && hint != "access" && hint != "evidence" && hint != "rework") {
								reading.keepVisible(t)
							}
							quote = ""
						}
					}
					state, content, reason = "ready", mustJSON(reading), quote
				}
			}
			if state == "failed" {
				failed++
			}
			if _, err = tx.Exec(`UPDATE task_tidy_items SET state=?,content=?,reason=? WHERE job_id=? AND pos=?`, state, content, reason, j.ID, item.pos); err != nil {
				return err
			}
		}
		// Do not keep spending tokens if the selected provider is returning
		// an incompatible response. Partial successes stay available to review.
		if len(items) > 0 && failed == len(items) && problem == "" {
			problem = "invalid"
		}
		if err = finishTidyBatch(tx, j.ID, problem); err != nil {
			return err
		}
		s.tidySignal(after, j.Owner, "task_tidy_progress")
		return tx.QueryRow(`SELECT state='running' FROM task_tidy WHERE id=?`, j.ID).Scan(&more)
	})
	return obj{"more": more}, err
}
