package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// The library contains original posts. A forwarded file can also be fetched
// by ID in its destination, without revealing the source task or receipts.
func (s *Server) projectFiles(c *ctx) (any, error) {
	params := c.r.URL.Query()
	gid, task, search := params.Get("groupId"), params.Get("taskId"), strings.TrimSpace(params.Get("q"))
	if gid != "" {
		if err := s.transferAccess(s.db.R, c.a, gid, false); err != nil {
			return nil, err
		}
	} else if !c.a.isHuman() {
		return nil, errForbidden()
	}
	version, _, err := qInt(c, "version")
	if err != nil {
		return nil, err
	}
	query := `SELECT f.id,f.group_id,g.name,f.seq,f.name,f.size,f.sha256,f.created_at,f.uploader_id,p.display_name,
 f.file_task_id,coalesce(t.title,''),f.series,f.version,
 (SELECT json_group_array(json_object('id',r.principal_id,'name',who.display_name,'downloadedAt',r.downloaded_at,'verifiedAt',r.verified_at,'usedAt',r.used_at))
 FROM file_receipts r JOIN principals who ON who.id=r.principal_id WHERE r.file_id=f.id AND r.group_id=f.group_id)
 FROM files f JOIN members m ON m.group_id=f.group_id AND m.principal_id=?
 JOIN groups g ON g.id=f.group_id JOIN messages msg ON msg.group_id=f.group_id AND msg.seq=f.seq AND msg.recalled_at IS NULL
 JOIN principals p ON p.id=f.uploader_id
 LEFT JOIN live_tasks t ON t.id=f.file_task_id AND t.group_id=f.group_id
 WHERE f.group_id IS NOT NULL`
	args := []any{c.a.ID}
	if gid != "" {
		query += " AND f.group_id=?"
		args = append(args, gid)
	}
	if task != "" {
		query += " AND f.file_task_id=?"
		args = append(args, task)
	}
	if version > 0 {
		query += " AND f.version=?"
		args = append(args, version)
	}
	if search != "" {
		query += ` AND instr(lower(f.name||' '||f.series||' '||coalesce(t.title,'')||' '||f.file_task_id||' '||p.display_name||' '||g.name||' '||f.id),lower(?))>0`
		args = append(args, search)
	}
	if before := params.Get("before"); before != "" {
		at, id, ok := strings.Cut(before, ":")
		num, err := strconv.ParseInt(at, 10, 64)
		if err != nil || !ok || id == "" {
			return nil, badRequest("分页位置无效")
		}
		query += " AND (f.created_at,f.id)<(?,?)"
		args = append(args, num, id)
	}
	rows, err := s.db.R.Query(query+" ORDER BY f.created_at DESC,f.id DESC LIMIT 51", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []obj{}
	next := ""
	for rows.Next() {
		if len(files) == 50 {
			last := files[49]
			next = fmt.Sprintf("%d:%s", last["createdAt"], last["id"])
			break
		}
		var id, group, groupName, name, sum, author, authorName, taskID, title, series, receipts string
		var seq, size, ts, v int64
		if err := rows.Scan(&id, &group, &groupName, &seq, &name, &size, &sum, &ts, &author, &authorName, &taskID, &title, &series, &v, &receipts); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(receipts)) {
			return nil, fmt.Errorf("invalid file receipts")
		}
		files = append(files, obj{"id": id, "groupId": group, "groupName": groupName, "seq": seq, "name": name, "size": size, "sha256": sum, "createdAt": ts, "uploaderId": author, "uploaderName": authorName, "taskId": taskID, "taskTitle": title, "series": series, "version": v, "receipts": json.RawMessage(receipts)})
	}
	return obj{"files": files, "next": next}, rows.Err()
}

type transferFile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (s *Server) visibleFile(q querier, c *ctx) (transferFile, error) {
	gid := c.r.PathValue("id")
	var f transferFile
	if err := s.transferAccess(q, c.a, gid, false); err != nil {
		return f, err
	}
	err := q.QueryRow(`SELECT id,name,size,sha256 FROM files f WHERE id=?1 AND
 ((group_id=?2 AND EXISTS(SELECT 1 FROM messages m WHERE m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL))
 OR EXISTS(SELECT 1 FROM forwarded_files ff WHERE ff.file_id=f.id AND ff.group_id=?2))`, c.r.PathValue("file"), gid).Scan(&f.ID, &f.Name, &f.Size, &f.SHA256)
	return f, notFoundIf(err)
}

func (s *Server) fileInfo(c *ctx) (any, error) {
	f, err := s.visibleFile(s.db.R, c)
	return obj{"file": f}, err
}

func (s *Server) fileContent(c *ctx) (any, error) {
	f, err := s.visibleFile(s.db.R, c)
	if err != nil {
		return nil, err
	}
	src, err := os.Open(s.blobPath(f.SHA256))
	if err != nil {
		return nil, errNotFound()
	}
	defer src.Close()
	h := c.w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", `"`+f.SHA256+`"`)
	http.ServeContent(c.w, c.r, "", fileModTime(src), src)
	return nil, nil
}

// Each principal can attest only to its own actions. Receiving a file never
// implies using it, accepting the underlying task, or approving the result.
func (s *Server) fileReceipt(c *ctx) (any, error) {
	var in struct{ State, SHA256 string }
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	gid := c.r.PathValue("id")
	err := s.tx(func(tx *sql.Tx, _ *[]func()) error {
		f, err := s.visibleFile(tx, c)
		if err != nil {
			return err
		}
		if in.State != "downloaded" && in.SHA256 != f.SHA256 {
			return errf(409, "checksum", "文件摘要不符")
		}
		at := now()
		switch in.State {
		case "downloaded":
			_, err = tx.Exec(`INSERT INTO file_receipts(file_id,group_id,principal_id,downloaded_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, f.ID, gid, c.a.ID, at)
		case "verified", "used":
			stmt := "UPDATE file_receipts SET verified_at=coalesce(verified_at,?) WHERE file_id=? AND group_id=? AND principal_id=?"
			if in.State == "used" {
				stmt = "UPDATE file_receipts SET used_at=coalesce(used_at,?) WHERE file_id=? AND group_id=? AND principal_id=? AND verified_at IS NOT NULL"
			}
			res, e := tx.Exec(stmt, at, f.ID, gid, c.a.ID)
			if e != nil {
				return e
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return errf(409, "receipt_order", "请先下载并校验此文件")
			}
		default:
			return badRequest("文件回执状态无效")
		}
		if err != nil {
			return err
		}
		return recordEffect(tx, c.a, "file_"+in.State, f.ID)
	})
	return obj{"state": in.State}, err
}
