package server

import "database/sql"

// source_seq is always local (e.g. the actual delegation or delivery
// boundary). The original instruction may have the same number in a
// different group. Keep it out of shared notes, SSE and agent snapshots.
type taskOrigin struct {
	Group string `json:"groupId"`
	Seq   int64  `json:"seq"`
}

func (s *Server) bindTaskOrigin(tx *sql.Tx, a *actor, id string, origin taskOrigin) error {
	if origin.Group == "" && origin.Seq == 0 {
		return nil
	}
	if origin.Group == "" || origin.Seq < 1 {
		return badRequest("跨群来源必须同时指定有效的来源群和消息序号")
	}
	// Allow inheriting an origin already recorded on the actor's dispatched parent task.
	inherited := false
	if a.TokenKind == "run" && origin.Group != a.RunLabel {
		if a.DispatchTaskID != "" {
			tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_origins WHERE task_id=? AND group_id=? AND seq=?)`, a.DispatchTaskID, origin.Group, origin.Seq).Scan(&inherited)
		}
		if !inherited {
			return badRequest("跨群来源必须同时指定有效的来源群和消息序号")
		}
	}
	if !inherited {
		if _, err := s.role(tx, a, origin.Group); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`INSERT INTO task_origins(task_id,group_id,seq)
	 SELECT ?,group_id,seq FROM messages WHERE group_id=? AND seq=? AND recalled_at IS NULL`, id, origin.Group, origin.Seq)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return badRequest("跨群来源必须同时指定有效的来源群和消息序号")
	}
	return nil
}

// Resolve all visible links with one query. A different viewer, a recalled
// message, or loss of membership must not reveal a private group ID.
func visibleTaskOrigins(q querier, viewer string, list []obj) {
	if viewer == "" || len(list) == 0 {
		return
	}
	ids := make([]string, 0, len(list))
	byID := make(map[string]obj, len(list))
	for _, item := range list {
		id := item["id"].(string)
		ids = append(ids, id)
		byID[id] = item
	}
	rows, err := q.Query(`SELECT o.task_id,o.group_id,o.seq FROM json_each(?1) x
	 JOIN task_origins o ON o.task_id=x.value JOIN tasks t ON t.id=o.task_id
	 JOIN messages m ON m.group_id=o.group_id AND m.seq=o.seq AND m.recalled_at IS NULL
	 JOIN members a ON a.group_id=t.group_id AND a.principal_id=?2
	 JOIN members b ON b.group_id=o.group_id AND b.principal_id=?2
	 JOIN principals p ON p.id=?2 AND p.kind='human'`, mustJSON(ids), viewer)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ref taskOrigin
		if rows.Scan(&id, &ref.Group, &ref.Seq) == nil {
			byID[id]["origin"] = ref
		}
	}
}
