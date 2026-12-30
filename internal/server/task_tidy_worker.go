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
	tidyLeaseMS = 4 * 60 * 1000
	// Explicit single-record mode is for slow local inference. Leave a
	// minute to submit the completed answer before the lease expires.
	tidySingleSeconds = 9 * 60
	tidyMaxConcurrent = 4
	tidyMaxAttempts   = 3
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

func tidyBatch(tx *sql.Tx, job *tidyJob, state, lease string, limit int) ([]tidyItem, map[string]*taskRow, error) {
	query := `SELECT pos,task_id,digest,attempts,candidates,sources FROM task_tidy_items WHERE job_id=? AND state=?`
	args := []any{job.ID, state}
	if lease != "" {
		query += ` AND lease=?`
		args = append(args, lease)
	}
	query += ` ORDER BY pos LIMIT ?`
	args = append(args, limit)
	rows, err := tx.Query(query, args...)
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
		if _, err := tx.Exec(`UPDATE task_tidy_items SET state='queued',lease='',expires=0 WHERE job_id=? AND state='active'`, id); err != nil {
			return err
		}
	} else {
		var more bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_tidy_items WHERE job_id=? AND state IN ('queued','active'))`, id).Scan(&more); err != nil {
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
	if state == "running" {
		var activeLease string
		var activeExp int64
		_ = tx.QueryRow(`SELECT lease,expires FROM task_tidy_items WHERE job_id=? AND state='active' ORDER BY expires DESC LIMIT 1`, id).Scan(&activeLease, &activeExp)
		_, err := tx.Exec(`UPDATE task_tidy SET state=?,error='',lease=?,expires=?,updated_at=? WHERE id=?`, state, activeLease, activeExp, now(), id)
		return err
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
	concurrent := c.r.URL.Query().Get("concurrent") == "1"
	leaseMS := int64(tidyLeaseMS)
	if limit == 1 {
		leaseMS = (tidySingleSeconds + 60) * 1000
	}
	runeCap := 14000
	if concurrent {
		runeCap = 10000
	}
	out := obj{}
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		j, err := s.workerTidy(tx, c.a)
		if err != nil || j == nil {
			return err
		}
		at := now()
		if concurrent {
			if _, err = tx.Exec(`UPDATE task_tidy_items SET state='queued',lease='',expires=0 WHERE job_id=? AND state='active' AND expires>0 AND expires<=?`, j.ID, at); err != nil {
				return err
			}
			var activeLeases int
			if err = tx.QueryRow(`SELECT count(DISTINCT lease) FROM task_tidy_items WHERE job_id=? AND state='active' AND lease<>'' AND expires>?`, j.ID, at).Scan(&activeLeases); err != nil {
				return err
			}
			if activeLeases >= tidyMaxConcurrent {
				out["pending"] = true
				return nil
			}
		} else {
			if j.Expires > at {
				out["pending"] = true
				return nil
			}
			if j.Lease != "" {
				if _, err = tx.Exec(`UPDATE task_tidy_items SET state='queued',lease='',expires=0 WHERE job_id=? AND state='active'`, j.ID); err != nil {
					return err
				}
			}
		}
		s.tidySignal(after, j.Owner, "task_tidy_progress")
		group := ""
		size := 0
		payload := []obj{}
		var positions []int
		for len(payload) == 0 {
			items, index, err := tidyBatch(tx, j, "queued", "", limit)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				if concurrent {
					var active bool
					if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_tidy_items WHERE job_id=? AND state='active' AND expires>?)`, j.ID, at).Scan(&active); err != nil {
						return err
					}
					if active {
						out["pending"] = true
						return nil
					}
				}
				return finishTidyBatch(tx, j.ID, "")
			}
			for _, item := range items {
				t := index[item.id]
				if t == nil || taskDigest(t) != item.digest {
					if _, err = tx.Exec(`UPDATE task_tidy_items SET state='skipped',lease='',expires=0 WHERE job_id=? AND pos=?`, j.ID, item.pos); err != nil {
						return err
					}
					continue
				}
				if group != "" && group != t.GroupID {
					break
				}
				if !concurrent && item.attempts >= 2 {
					return finishTidyBatch(tx, j.ID, "expired")
				}
				if concurrent && item.attempts >= tidyMaxAttempts {
					if _, err = tx.Exec(`UPDATE task_tidy_items SET state='failed',lease='',expires=0 WHERE job_id=? AND pos=?`, j.ID, item.pos); err != nil {
						return err
					}
					continue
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
				if size > 0 && size+n > runeCap {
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
		exp := at + leaseMS
		if _, err = tx.Exec(`UPDATE task_tidy_items SET state='active',attempts=attempts+1,lease=?,expires=?
    WHERE job_id=? AND pos IN(SELECT value FROM json_each(?))`, lease, exp, j.ID, mustJSON(positions)); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE task_tidy SET lease=?,expires=?,updated_at=? WHERE id=?`, lease, exp, at, j.ID); err != nil {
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
		Recoverable      bool
		Items            []tidySuggestion
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if len(req.Items) > 8 {
		return nil, badRequest("请求参数无效")
	}
	var more, shrink bool
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		j, err := s.workerTidy(tx, c.a)
		if err != nil {
			return err
		}
		at := now()
		if j == nil || req.ID != j.ID || req.Lease == "" {
			return historyChanged()
		}
		// Preserve compatibility with direct expiry of task_tidy.expires on single-lease jobs.
		if j.Lease == req.Lease && j.Expires <= at {
			return historyChanged()
		}
		var leaseExpires int64
		err = tx.QueryRow(`SELECT COALESCE(MAX(expires),0) FROM task_tidy_items WHERE job_id=? AND state='active' AND lease=?`, j.ID, req.Lease).Scan(&leaseExpires)
		if err != nil {
			return err
		}
		if leaseExpires <= at {
			return historyChanged()
		}
		items, index, err := tidyBatch(tx, j, "active", req.Lease, 8)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return historyChanged()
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
		// Adaptive batch shrinking: if a multi-item batch times out or returns
		// malformed JSON, re-queue its items so the listener halves batch size
		// instead of halting the whole job.
		if req.Recoverable && (problem == "timeout" || problem == "invalid") && len(items) > 1 {
			requeued := 0
			for _, item := range items {
				nextState := "queued"
				if item.attempts >= tidyMaxAttempts {
					nextState = "failed"
				} else {
					requeued++
				}
				if _, err = tx.Exec(`UPDATE task_tidy_items SET state=?,lease='',expires=0 WHERE job_id=? AND pos=?`, nextState, j.ID, item.pos); err != nil {
					return err
				}
			}
			shrink = requeued > 0
			nextProblem := ""
			if requeued == 0 {
				var readyCount, failCount int
				_ = tx.QueryRow(`SELECT
 (SELECT count(*) FROM task_tidy_items WHERE job_id=? AND state='ready'),
 (SELECT count(*) FROM task_tidy_items WHERE job_id=? AND state='failed')`, j.ID, j.ID).Scan(&readyCount, &failCount)
				if readyCount == 0 && failCount >= 5 {
					nextProblem = problem
				}
			}
			if err = finishTidyBatch(tx, j.ID, nextProblem); err != nil {
				return err
			}
			s.tidySignal(after, j.Owner, "task_tidy_progress")
			return tx.QueryRow(`SELECT state='running' FROM task_tidy WHERE id=?`, j.ID).Scan(&more)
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
			if _, err = tx.Exec(`UPDATE task_tidy_items SET state=?,content=?,reason=?,lease='',expires=0 WHERE job_id=? AND pos=?`, state, content, reason, j.ID, item.pos); err != nil {
				return err
			}
		}
		// Do not keep spending tokens if the selected provider is returning
		// an incompatible response. For recoverable single-item failures, skip
		// the isolated item unless the model fails 5+ items with zero successes.
		if len(items) > 0 && failed == len(items) && problem == "" {
			problem = "invalid"
		}
		if req.Recoverable && (problem == "timeout" || problem == "invalid") && len(items) == 1 {
			var readyCount, failCount int
			_ = tx.QueryRow(`SELECT
 (SELECT count(*) FROM task_tidy_items WHERE job_id=? AND state='ready'),
 (SELECT count(*) FROM task_tidy_items WHERE job_id=? AND state='failed')`, j.ID, j.ID).Scan(&readyCount, &failCount)
			if readyCount > 0 || failCount < 5 {
				problem = ""
			}
		}
		if err = finishTidyBatch(tx, j.ID, problem); err != nil {
			return err
		}
		s.tidySignal(after, j.Owner, "task_tidy_progress")
		return tx.QueryRow(`SELECT state='running' FROM task_tidy WHERE id=?`, j.ID).Scan(&more)
	})
	return obj{"more": more, "shrink": shrink}, err
}
