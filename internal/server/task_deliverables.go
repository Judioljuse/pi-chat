package server

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"pichat/internal/store"
)

const (
	maxTaskDeliverables      = 20
	maxDeliverableTitleRunes = 120
	maxDeliverableQueryIDs   = 100
)

type deliverableInput struct {
	FileID string `json:"fileId"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
}

var validDeliverableKinds = map[string]bool{
	"interactive": true,
	"report":      true,
	"data":        true,
	"chart":       true,
	"evidence":    true,
	"other":       true,
}

var cycleSeqRe = regexp.MustCompile(`(?:#(\d+))`)

func classifyDeliverableKind(name, mime, explicit string) string {
	k := strings.ToLower(strings.TrimSpace(explicit))
	if validDeliverableKinds[k] {
		return k
	}
	low := strings.ToLower(strings.TrimSpace(name))
	base := filepath.Base(low)
	if base == "sha256sums" || base == "checksums" || strings.HasPrefix(base, "sha256") ||
		strings.HasSuffix(base, ".log") || strings.HasSuffix(base, ".diff") ||
		strings.HasSuffix(base, ".patch") || strings.HasSuffix(base, ".sig") ||
		strings.HasSuffix(base, ".sha256") || strings.HasSuffix(base, ".lock") {
		return "evidence"
	}
	if strings.HasSuffix(base, ".html") || strings.HasSuffix(base, ".htm") || strings.Contains(mime, "text/html") {
		return "interactive"
	}
	if strings.HasSuffix(base, ".csv") || strings.HasSuffix(base, ".tsv") ||
		strings.HasSuffix(base, ".xlsx") || strings.HasSuffix(base, ".xls") ||
		strings.HasSuffix(base, ".jsonl") || strings.Contains(mime, "csv") {
		return "data"
	}
	if strings.HasPrefix(mime, "image/") ||
		strings.HasSuffix(base, ".png") || strings.HasSuffix(base, ".jpg") ||
		strings.HasSuffix(base, ".jpeg") || strings.HasSuffix(base, ".webp") ||
		strings.HasSuffix(base, ".gif") || strings.HasSuffix(base, ".svg") {
		return "chart"
	}
	if strings.HasSuffix(base, ".md") || strings.HasSuffix(base, ".markdown") ||
		strings.HasSuffix(base, ".pdf") || strings.HasSuffix(base, ".txt") ||
		strings.HasSuffix(base, ".docx") {
		return "report"
	}
	return "other"
}

func defaultDeliverableTitle(name string) string {
	name = strings.TrimSpace(name)
	ext := filepath.Ext(name)
	if ext != "" && len(ext) < len(name) && len(ext) <= 10 {
		return strings.TrimSuffix(name, ext)
	}
	return name
}

func saveTaskDeliverables(tx *sql.Tx, t *taskRow, actorID string, items []deliverableInput, cycleNo int64) ([]obj, error) {
	if len(items) > maxTaskDeliverables {
		return nil, badRequest("单次最多关联 %d 个交付物", maxTaskDeliverables)
	}
	tsNow := now()
	out := make([]obj, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		fid := strings.TrimSpace(it.FileID)
		if fid == "" {
			return nil, badRequest("交付文件 ID 不能为空")
		}
		if seen[fid] {
			continue
		}
		seen[fid] = true
		var name, mime, fileGroup string
		var size, seq int64
		err := tx.QueryRow(`SELECT f.name, f.mime, f.size, f.seq, coalesce(f.group_id,'')
			FROM files f WHERE f.id=?1 AND (
				(f.group_id=?2 AND (f.seq=0 OR EXISTS(SELECT 1 FROM messages m WHERE m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL)))
				OR EXISTS(SELECT 1 FROM forwarded_files ff WHERE ff.file_id=f.id AND ff.group_id=?2)
			)`, fid, t.GroupID).Scan(&name, &mime, &size, &seq, &fileGroup)
		if err != nil {
			return nil, badRequest("交付文件不存在或不属于当前群：%s", fid)
		}
		title := strings.TrimSpace(it.Title)
		if utf8.RuneCountInString(title) > maxDeliverableTitleRunes {
			title = string([]rune(title)[:maxDeliverableTitleRunes])
		}
		if title == "" {
			title = defaultDeliverableTitle(name)
		}
		kind := classifyDeliverableKind(name, mime, it.Kind)
		if seq == 0 && t.DeliverySeq > 0 {
			seq = t.DeliverySeq
		}
		did := store.NewID("dv_")
		if _, err := tx.Exec(`INSERT INTO task_deliverables(id,task_id,group_id,file_id,title,kind,cycle_no,seq,added_by,created_at,bound_seq)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(task_id,file_id,cycle_no) DO UPDATE SET
				title=excluded.title,
				kind=excluded.kind,
				seq=CASE WHEN excluded.seq>0 THEN excluded.seq ELSE task_deliverables.seq END,
				added_by=excluded.added_by,bound_seq=excluded.bound_seq`,
			did, t.ID, t.GroupID, fid, title, kind, cycleNo, seq, actorID, tsNow, t.DeliverySeq); err != nil {
			return nil, err
		}
		if fileGroup == t.GroupID {
			_, _ = tx.Exec(`UPDATE files SET file_task_id=? WHERE id=? AND group_id=? AND file_task_id=''`, t.ID, fid, t.GroupID)
		}
		out = append(out, obj{
			"fileId":  fid,
			"taskId":  t.ID,
			"groupId": t.GroupID,
			"name":    name,
			"title":   title,
			"kind":    kind,
			"mime":    mime,
			"size":    size,
			"seq":     seq,
		})
	}
	return out, nil
}

func filesForMessage(q querier, groupID string, seq int64) ([]obj, error) {
	if seq <= 0 {
		return []obj{}, nil
	}
	rows, err := q.Query(`SELECT f.id, f.name, f.mime, f.size, f.seq, f.uploader_id, coalesce(p.display_name,''), f.created_at
		FROM files f
		JOIN messages m ON m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL
		LEFT JOIN principals p ON p.id=f.uploader_id
		WHERE f.group_id=? AND f.seq=?
		ORDER BY f.created_at, f.id`, groupID, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var fid, name, mime, uid, uname string
		var size, fseq, created int64
		if err := rows.Scan(&fid, &name, &mime, &size, &fseq, &uid, &uname, &created); err != nil {
			return nil, err
		}
		out = append(out, obj{
			"fileId":       fid,
			"groupId":      groupID,
			"name":         name,
			"title":        defaultDeliverableTitle(name),
			"kind":         classifyDeliverableKind(name, mime, ""),
			"mime":         mime,
			"size":         size,
			"seq":          fseq,
			"uploaderId":   uid,
			"uploaderName": uname,
			"createdAt":    created,
			"explicit":     false,
		})
	}
	return out, rows.Err()
}

func collectTaskDeliverables(q querier, groupID, taskID string, deliverySeq int64) ([]obj, error) {
	byFile := make(map[string]obj)
	merge := func(item obj) {
		fid, _ := item["fileId"].(string)
		if fid == "" {
			return
		}
		if prev, exists := byFile[fid]; exists {
			prevExp, _ := prev["explicit"].(bool)
			curExp, _ := item["explicit"].(bool)
			if prevExp && !curExp {
				return
			}
		}
		byFile[fid] = item
	}

	// 1. Explicitly declared deliverables.
	rows, err := q.Query(`SELECT td.file_id, f.name, f.mime, f.size,
		CASE WHEN td.seq>0 THEN td.seq ELSE f.seq END,
		coalesce(nullif(td.added_by,''), f.uploader_id),
		coalesce(p.display_name,''), td.title, td.kind, td.cycle_no, td.created_at
		FROM task_deliverables td
		JOIN files f ON f.id=td.file_id
		LEFT JOIN principals p ON p.id=coalesce(nullif(td.added_by,''), f.uploader_id)
		WHERE td.task_id=?1 AND td.group_id=?2
		AND (f.group_id<>?2 OR f.seq=0 OR EXISTS(SELECT 1 FROM messages m WHERE m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL))
		ORDER BY td.created_at DESC`, taskID, groupID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var fid, name, mime, uid, uname, title, kind string
		var size, seq, cycleNo, created int64
		if err := rows.Scan(&fid, &name, &mime, &size, &seq, &uid, &uname, &title, &kind, &cycleNo, &created); err != nil {
			rows.Close()
			return nil, err
		}
		if title == "" {
			title = defaultDeliverableTitle(name)
		}
		merge(obj{
			"fileId":       fid,
			"taskId":       taskID,
			"groupId":      groupID,
			"name":         name,
			"title":        title,
			"kind":         classifyDeliverableKind(name, mime, kind),
			"mime":         mime,
			"size":         size,
			"seq":          seq,
			"uploaderId":   uid,
			"uploaderName": uname,
			"cycleNo":      cycleNo,
			"createdAt":    created,
			"explicit":     true,
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 2. Files attached directly to deliverySeq.
	if deliverySeq > 0 {
		msgFiles, err := filesForMessage(q, groupID, deliverySeq)
		if err != nil {
			return nil, err
		}
		for _, f := range msgFiles {
			f["taskId"] = taskID
			f["cycleNo"] = int64(0)
			merge(f)
		}
	}

	// 3. Project files tagged with file_task_id.
	rows2, err := q.Query(`SELECT f.id, f.name, f.mime, f.size, f.seq, f.uploader_id, coalesce(p.display_name,''), f.created_at
		FROM files f
		LEFT JOIN principals p ON p.id=f.uploader_id
		WHERE f.group_id=? AND f.file_task_id=?
		AND (f.seq=0 OR EXISTS(SELECT 1 FROM messages m WHERE m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL))
		ORDER BY f.created_at DESC`, groupID, taskID)
	if err != nil {
		return nil, err
	}
	for rows2.Next() {
		var fid, name, mime, uid, uname string
		var size, seq, created int64
		if err := rows2.Scan(&fid, &name, &mime, &size, &seq, &uid, &uname, &created); err != nil {
			rows2.Close()
			return nil, err
		}
		merge(obj{
			"fileId":       fid,
			"taskId":       taskID,
			"groupId":      groupID,
			"name":         name,
			"title":        defaultDeliverableTitle(name),
			"kind":         classifyDeliverableKind(name, mime, ""),
			"mime":         mime,
			"size":         size,
			"seq":          seq,
			"uploaderId":   uid,
			"uploaderName": uname,
			"cycleNo":      int64(0),
			"createdAt":    created,
			"explicit":     false,
		})
	}
	rows2.Close()
	if err := rows2.Err(); err != nil {
		return nil, err
	}

	out := make([]obj, 0, len(byFile))
	for _, v := range byFile {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		ei := out[i]["kind"] == "evidence"
		ej := out[j]["kind"] == "evidence"
		if ei != ej {
			return !ei
		}
		xi, _ := out[i]["explicit"].(bool)
		xj, _ := out[j]["explicit"].(bool)
		if xi != xj {
			return xi
		}
		ti, _ := out[i]["createdAt"].(int64)
		tj, _ := out[j]["createdAt"].(int64)
		if ti != tj {
			return ti > tj
		}
		fi, _ := out[i]["fileId"].(string)
		fj, _ := out[j]["fileId"].(string)
		return fi < fj
	})
	return out, nil
}

func (s *Server) getTaskDeliverables(c *ctx) (any, error) {
	params := c.r.URL.Query()
	rawIDs := params.Get("ids")
	if rawIDs == "" {
		rawIDs = params.Get("taskId")
	}
	parts := strings.Split(rawIDs, ",")
	ids := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		id := strings.TrimSpace(p)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= maxDeliverableQueryIDs {
			break
		}
	}
	result := make(map[string][]obj, len(ids))
	if len(ids) == 0 {
		return obj{"deliverables": result}, nil
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(ids)+1)
	args = append(args, c.a.ID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.R.Query(`SELECT t.id, t.group_id, t.delivery_seq
		FROM live_tasks t
		JOIN members m ON m.group_id=t.group_id AND m.principal_id=?
		WHERE t.id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	type taskRef struct {
		id          string
		groupID     string
		deliverySeq int64
	}
	var refs []taskRef
	for rows.Next() {
		var r taskRef
		if err := rows.Scan(&r.id, &r.groupID, &r.deliverySeq); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, r := range refs {
		items, err := collectTaskDeliverables(s.db.R, r.groupID, r.id, r.deliverySeq)
		if err != nil {
			return nil, err
		}
		result[r.id] = items
	}
	return obj{"deliverables": result}, nil
}

func (s *Server) getTaskCycles(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	t, err := s.loadTask(s.db.R, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.role(s.db.R, c.a, t.GroupID); err != nil {
		return nil, err
	}
	rows, err := s.db.R.Query(`SELECT cycle_no, status, summary, delivery_seq, deliverables_json, actor_id, completed_at, next_at
		FROM task_cycles
		WHERE task_id=?
		ORDER BY cycle_no DESC, completed_at DESC
		LIMIT 100`, t.ID)
	if err != nil {
		return nil, err
	}
	cycles := []obj{}
	seenCycle := make(map[int64]bool)
	seenTime := make(map[int64]bool)
	for rows.Next() {
		var cycleNo, delivSeq, completedAt, nextAt int64
		var status, summary, delivJSON, actorID string
		if err := rows.Scan(&cycleNo, &status, &summary, &delivSeq, &delivJSON, &actorID, &completedAt, &nextAt); err != nil {
			rows.Close()
			return nil, err
		}
		var delivs []obj
		_ = json.Unmarshal([]byte(delivJSON), &delivs)
		if len(delivs) == 0 && delivSeq > 0 {
			if msgFiles, err := filesForMessage(s.db.R, t.GroupID, delivSeq); err == nil {
				delivs = msgFiles
			}
		}
		if delivs == nil {
			delivs = []obj{}
		}
		seenCycle[cycleNo] = true
		seenTime[completedAt/1000] = true
		cycles = append(cycles, obj{
			"cycleNo":      cycleNo,
			"status":       status,
			"summary":      summary,
			"deliverySeq":  delivSeq,
			"deliverables": delivs,
			"actorId":      actorID,
			"completedAt":  completedAt,
			"nextAt":       nextAt,
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Historical fallback from task_events(kind='cycle_done') created before v1.23.0.
	erows, err := s.db.R.Query(`SELECT detail, actor_id, at
		FROM task_events
		WHERE task_id=? AND kind='cycle_done'
		ORDER BY at DESC
		LIMIT 100`, t.ID)
	if err != nil {
		return nil, err
	}
	nextSynth := int64(len(cycles))
	for erows.Next() {
		var detail, actorID string
		var createdAt int64
		if err := erows.Scan(&detail, &actorID, &createdAt); err != nil {
			erows.Close()
			return nil, err
		}
		if seenTime[createdAt/1000] {
			continue
		}
		var seq int64
		if m := cycleSeqRe.FindStringSubmatch(detail); len(m) == 2 {
			seq, _ = strconv.ParseInt(m[1], 10, 64)
		}
		var delivs []obj
		if seq > 0 {
			if msgFiles, err := filesForMessage(s.db.R, t.GroupID, seq); err == nil {
				delivs = msgFiles
			}
		}
		if delivs == nil {
			delivs = []obj{}
		}
		cycleNo := int64(0)
		for n := int64(t.CycleCount) - nextSynth; n > 0; n-- {
			if !seenCycle[n] {
				cycleNo = n
				break
			}
		}
		nextSynth++
		if cycleNo <= 0 {
			cycleNo = int64(t.CycleCount)
		}
		seenCycle[cycleNo] = true
		cycles = append(cycles, obj{
			"cycleNo":      cycleNo,
			"status":       "done",
			"summary":      detail,
			"deliverySeq":  seq,
			"deliverables": delivs,
			"actorId":      actorID,
			"completedAt":  createdAt,
			"nextAt":       0,
		})
	}
	erows.Close()
	if err := erows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(cycles, func(i, j int) bool {
		ci, _ := cycles[i]["cycleNo"].(int64)
		cj, _ := cycles[j]["cycleNo"].(int64)
		if ci != cj {
			return ci > cj
		}
		ti, _ := cycles[i]["completedAt"].(int64)
		tj, _ := cycles[j]["completedAt"].(int64)
		return ti > tj
	})
	return obj{
		"taskId":     t.ID,
		"recurrence": t.Recurrence,
		"cycleCount": t.CycleCount,
		"notBefore":  t.NotBefore,
		"cycles":     cycles,
	}, nil
}

func recordTaskCycle(tx *sql.Tx, t *taskRow, actorID, summary string, deliverySeq int64, explicitDelivs []obj, completedAt, nextAt int64) error {
	byFile := make(map[string]obj)
	delivs := make([]obj, 0, len(explicitDelivs))
	for _, d := range explicitDelivs {
		fid, _ := d["fileId"].(string)
		if fid != "" && byFile[fid] == nil {
			byFile[fid] = d
			delivs = append(delivs, d)
		}
	}
	if deliverySeq > 0 {
		if msgFiles, err := filesForMessage(tx, t.GroupID, deliverySeq); err == nil {
			for _, f := range msgFiles {
				fid, _ := f["fileId"].(string)
				if fid != "" && byFile[fid] == nil {
					byFile[fid] = f
					delivs = append(delivs, f)
				}
			}
		}
	}
	delivJSON, err := json.Marshal(delivs)
	if err != nil {
		delivJSON = []byte("[]")
	}
	cid := store.NewID("tc_")
	_, err = tx.Exec(`INSERT INTO task_cycles(id,task_id,group_id,cycle_no,status,summary,delivery_seq,deliverables_json,actor_id,completed_at,next_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(task_id,cycle_no) DO UPDATE SET
			status=excluded.status,
			summary=excluded.summary,
			delivery_seq=excluded.delivery_seq,
			deliverables_json=excluded.deliverables_json,
			actor_id=excluded.actor_id,
			completed_at=excluded.completed_at,
			next_at=excluded.next_at`,
		cid, t.ID, t.GroupID, t.CycleCount, "done", summary, deliverySeq, string(delivJSON), actorID, completedAt, nextAt)
	return err
}
