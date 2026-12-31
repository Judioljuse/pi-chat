package server

import (
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"pichat/internal/store"
)

const (
	maxWorkstreamTitle   = 120
	maxWorkstreamSummary = 500
	maxWorkstreamBatch   = 100
)

type workstreamRow struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Status    string `json:"status"`
	CreatedBy string `json:"createdBy"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

func (s *Server) ownerOfActor(q querier, a *actor) string {
	if a == nil {
		return ""
	}
	if a.isHuman() {
		return a.ID
	}
	var owner string
	q.QueryRow(`SELECT coalesce(owner_id,'') FROM principals WHERE id=?`, a.ID).Scan(&owner)
	return owner
}

func validWorkstreamStatus(st string) bool {
	return st == "active" || st == "done" || st == "archived"
}

func (s *Server) checkWorkstreamOwner(q querier, ownerID, wsID string) error {
	if wsID == "" {
		return nil
	}
	var actual string
	if err := q.QueryRow(`SELECT owner_id FROM workstreams WHERE id=?`, wsID).Scan(&actual); err != nil {
		return badRequest("主线不存在：%s", wsID)
	}
	if ownerID == "" || actual != ownerID {
		return errForbidden()
	}
	return nil
}

func (s *Server) listWorkstreamsForOwner(q querier, ownerID string) ([]workstreamRow, error) {
	if ownerID == "" {
		return []workstreamRow{}, nil
	}
	rows, err := q.Query(`SELECT id, owner_id, title, summary, status, created_by, created_at, updated_at
		FROM workstreams
		WHERE owner_id=?
		ORDER BY status='active' DESC, updated_at DESC, id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workstreamRow{}
	for rows.Next() {
		var w workstreamRow
		if err := rows.Scan(&w.ID, &w.OwnerID, &w.Title, &w.Summary, &w.Status, &w.CreatedBy, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func loadWorkstream(q querier, id string) (*workstreamRow, error) {
	var w workstreamRow
	err := q.QueryRow(`SELECT id, owner_id, title, summary, status, created_by, created_at, updated_at
		FROM workstreams WHERE id=?`, id).Scan(&w.ID, &w.OwnerID, &w.Title, &w.Summary, &w.Status, &w.CreatedBy, &w.CreatedAt, &w.UpdatedAt)
	return &w, notFoundIf(err)
}

func (s *Server) attachWorkstreamTx(tx *sql.Tx, after *[]func(), a *actor, ownerID, wsID string, taskIDs, swarmIDs []string, remove bool) error {
	if len(taskIDs) > maxWorkstreamBatch || len(swarmIDs) > maxWorkstreamBatch {
		return badRequest("单次最多关联 %d 项", maxWorkstreamBatch)
	}
	targetWS := wsID
	if remove {
		targetWS = ""
	}
	tsNow := now()
	// Verify every task belongs to a group this actor is in (and same owner) before updating.
	for _, rawID := range taskIDs {
		tid := strings.TrimSpace(rawID)
		if tid == "" {
			continue
		}
		t, err := s.loadTask(tx, tid)
		if err != nil {
			return err
		}
		if _, err := s.role(tx, a, t.GroupID); err != nil {
			return err
		}
		if remove && t.WorkstreamID != wsID {
			continue
		}
		if _, err := tx.Exec(`UPDATE tasks SET workstream_id=?, updated_at=? WHERE id=?`, targetWS, tsNow, tid); err != nil {
			return err
		}
		if updated, err := s.loadTask(tx, tid); err == nil {
			_ = s.emitTask(tx, after, updated, false)
		}
	}

	// Propagate recursively across a Swarm, all its child Swarms, and all linked tasks.
	visited := make(map[string]bool)
	var attachSwarm func(rid string) error
	attachSwarm = func(rid string) error {
		rid = strings.TrimSpace(rid)
		if rid == "" || visited[rid] {
			return nil
		}
		visited[rid] = true
		r, err := swarmLoad(tx, rid)
		if err != nil {
			return err
		}
		if r.Owner != ownerID {
			return errForbidden()
		}
		if !s.swarmCanRead(tx, r, a) {
			return swarmMissing()
		}
		if !remove || r.WorkstreamID == wsID {
			r.WorkstreamID = targetWS
			if err := s.swarmSave(tx, after, r); err != nil {
				return err
			}
		}
		linkedIDs, err := scanStrings(tx.Query(`SELECT task_id FROM swarm_links WHERE run_id=?`, r.ID))
		if err != nil {
			return err
		}
		for _, tid := range linkedIDs {
			if remove {
				if _, err := tx.Exec(`UPDATE tasks SET workstream_id=?, updated_at=? WHERE id=? AND workstream_id=?`, "", tsNow, tid, wsID); err != nil {
					return err
				}
			} else {
				if _, err := tx.Exec(`UPDATE tasks SET workstream_id=?, updated_at=? WHERE id=?`, wsID, tsNow, tid); err != nil {
					return err
				}
			}
			if updated, err := s.loadTask(tx, tid); err == nil {
				_ = s.emitTask(tx, after, updated, false)
			}
		}
		for _, st := range r.Steps {
			childIDs := append([]string{}, st.Children...)
			if st.Child != "" {
				childIDs = append(childIDs, st.Child)
			}
			for _, cid := range childIDs {
				if err := attachSwarm(cid); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, rid := range swarmIDs {
		if err := attachSwarm(rid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) listWorkstreams(c *ctx) (any, error) {
	ownerID := s.ownerOfActor(s.db.R, c.a)
	list, err := s.listWorkstreamsForOwner(s.db.R, ownerID)
	if err != nil {
		return nil, err
	}
	return obj{"workstreams": list}, nil
}

func (s *Server) createWorkstream(c *ctx) (any, error) {
	if taskReadOnly(c.a) {
		return nil, errf(403, "forbidden", "这次运行只能查看主线，不能创建或修改")
	}
	var req struct {
		Title    string   `json:"title"`
		Summary  string   `json:"summary"`
		TaskIDs  []string `json:"taskIds"`
		SwarmIDs []string `json:"swarmIds"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	w, err := s.createWorkstreamInternal(c.a, req.Title, req.Summary, req.TaskIDs, req.SwarmIDs)
	if err != nil {
		return nil, err
	}
	return obj{"workstream": w}, nil
}

func (s *Server) createWorkstreamInternal(a *actor, title, summary string, taskIDs, swarmIDs []string) (*workstreamRow, error) {
	title = strings.TrimSpace(title)
	summary = strings.TrimSpace(summary)
	if title == "" || utf8.RuneCountInString(title) > maxWorkstreamTitle {
		return nil, badRequest("主线标题 1 到 %d 字", maxWorkstreamTitle)
	}
	if utf8.RuneCountInString(summary) > maxWorkstreamSummary {
		return nil, badRequest("主线摘要最多 %d 字", maxWorkstreamSummary)
	}
	var out *workstreamRow
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		ownerID := s.ownerOfActor(tx, a)
		if ownerID == "" {
			return errForbidden()
		}
		tsNow := now()
		id := store.NewID("ws_")
		if _, err := tx.Exec(`INSERT INTO workstreams(id,owner_id,title,summary,status,created_by,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?)`, id, ownerID, title, summary, "active", a.ID, tsNow, tsNow); err != nil {
			return err
		}
		if err := s.attachWorkstreamTx(tx, after, a, ownerID, id, taskIDs, swarmIDs, false); err != nil {
			return err
		}
		var err error
		out, err = loadWorkstream(tx, id)
		return err
	})
	return out, err
}

func (s *Server) patchWorkstream(c *ctx) (any, error) {
	if taskReadOnly(c.a) {
		return nil, errf(403, "forbidden", "这次运行只能查看主线，不能创建或修改")
	}
	id := c.r.PathValue("id")
	var req struct {
		Title          *string  `json:"title"`
		Summary        *string  `json:"summary"`
		Status         *string  `json:"status"`
		AddTaskIDs     []string `json:"addTaskIds"`
		RemoveTaskIDs  []string `json:"removeTaskIds"`
		AddSwarmIDs    []string `json:"addSwarmIds"`
		RemoveSwarmIDs []string `json:"removeSwarmIds"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	w, err := s.patchWorkstreamInternal(c.a, id, req.Title, req.Summary, req.Status, req.AddTaskIDs, req.RemoveTaskIDs, req.AddSwarmIDs, req.RemoveSwarmIDs)
	if err != nil {
		return nil, err
	}
	return obj{"workstream": w}, nil
}

func (s *Server) patchWorkstreamInternal(a *actor, id string, title, summary, status *string, addTasks, remTasks, addSwarms, remSwarms []string) (*workstreamRow, error) {
	var out *workstreamRow
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		ownerID := s.ownerOfActor(tx, a)
		w, err := loadWorkstream(tx, id)
		if err != nil {
			return err
		}
		if ownerID == "" || w.OwnerID != ownerID {
			return errForbidden()
		}
		newTitle, newSummary, newStatus := w.Title, w.Summary, w.Status
		if title != nil {
			newTitle = strings.TrimSpace(*title)
			if newTitle == "" || utf8.RuneCountInString(newTitle) > maxWorkstreamTitle {
				return badRequest("主线标题 1 到 %d 字", maxWorkstreamTitle)
			}
		}
		if summary != nil {
			newSummary = strings.TrimSpace(*summary)
			if utf8.RuneCountInString(newSummary) > maxWorkstreamSummary {
				return badRequest("主线摘要最多 %d 字", maxWorkstreamSummary)
			}
		}
		if status != nil {
			newStatus = strings.TrimSpace(*status)
			if !validWorkstreamStatus(newStatus) {
				return badRequest("主线状态只能是 active、done 或 archived")
			}
		}
		if _, err := tx.Exec(`UPDATE workstreams SET title=?, summary=?, status=?, updated_at=? WHERE id=?`,
			newTitle, newSummary, newStatus, now(), id); err != nil {
			return err
		}
		if len(addTasks) > 0 || len(addSwarms) > 0 {
			if err := s.attachWorkstreamTx(tx, after, a, ownerID, id, addTasks, addSwarms, false); err != nil {
				return err
			}
		}
		if len(remTasks) > 0 || len(remSwarms) > 0 {
			if err := s.attachWorkstreamTx(tx, after, a, ownerID, id, remTasks, remSwarms, true); err != nil {
				return err
			}
		}
		out, err = loadWorkstream(tx, id)
		return err
	})
	return out, err
}

func (s *Server) toolWorkstream(a *actor, args toolArgs) obj {
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		action = "list"
	}
	if action == "list" {
		ownerID := s.ownerOfActor(s.db.R, a)
		list, err := s.listWorkstreamsForOwner(s.db.R, ownerID)
		if err != nil {
			return toolErrFrom(s.actorLang(a), err)
		}
		b, _ := json.Marshal(obj{"workstreams": list})
		return toolText(string(b))
	}
	if taskReadOnly(a) {
		return toolErr(s.ta(a, "这次运行只能查看主线，不能创建或修改"))
	}
	switch action {
	case "create":
		title := ""
		if args.Title != nil {
			title = *args.Title
		}
		summary := ""
		if args.Summary != nil {
			summary = *args.Summary
		}
		w, err := s.createWorkstreamInternal(a, title, summary, args.TaskIDs, args.SwarmIDs)
		if err != nil {
			return toolErrFrom(s.actorLang(a), err)
		}
		b, _ := json.Marshal(obj{"workstream": w})
		return toolText(string(b))
	case "attach":
		wsID := strings.TrimSpace(args.WorkstreamID)
		if wsID == "" {
			return toolErr(s.ta(a, "缺少 workstreamId"))
		}
		w, err := s.patchWorkstreamInternal(a, wsID, nil, nil, nil, args.TaskIDs, nil, args.SwarmIDs, nil)
		if err != nil {
			return toolErrFrom(s.actorLang(a), err)
		}
		b, _ := json.Marshal(obj{"workstream": w})
		return toolText(string(b))
	case "update":
		wsID := strings.TrimSpace(args.WorkstreamID)
		if wsID == "" {
			return toolErr(s.ta(a, "缺少 workstreamId"))
		}
		var st *string
		if s := strings.TrimSpace(args.Status); s != "" {
			st = &s
		}
		w, err := s.patchWorkstreamInternal(a, wsID, args.Title, args.Summary, st, args.TaskIDs, nil, args.SwarmIDs, nil)
		if err != nil {
			return toolErrFrom(s.actorLang(a), err)
		}
		b, _ := json.Marshal(obj{"workstream": w})
		return toolText(string(b))
	default:
		return toolErr(s.ta(a, "action 只能是 list、create、attach 或 update"))
	}
}
