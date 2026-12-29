package server

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"pichat/internal/store"
)

const (
	maxTransfer = 256 << 20
	chunkSize   = 4 << 20
)

var shaPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func (s *Server) transferAccess(q querier, a *actor, gid string, write bool) error {
	if a.TokenKind == "run" && (a.RunLabel != gid || !a.Commander) {
		return errForbidden()
	}
	if _, err := s.role(q, a, gid); err != nil {
		return err
	}
	if a.isAgent() {
		tool := "view_attachment"
		if write {
			tool = "send_message"
		}
		if !s.builtinFor(a, tool) {
			return errForbidden()
		}
	}
	// Upload stages are not a place to stop: a file already uploaded belongs to
	// the same turn as an ordinary reply (which does not re-check direction), and
	// rejecting here leaves staged files that expire after 24 hours. The
	// message post keeps its own direction rule.
	return nil
}

// Re-uploading after a lost receipt can produce new staging IDs. Only
// acknowledge the earlier post if the attachment contents and context match.
func verifyAttachmentReplay(tx *sql.Tx, a *actor, gid string, seq int64, req sendReq, msg obj) error {
	changed := errf(409, "attachment_changed", "同一发送请求的附件、说明或关联任务已变化，或消息已撤回。请核对群内记录")
	var reply any
	if req.ReplyTo != nil {
		reply = *req.ReplyTo
	}
	meta, _ := msg["meta"].(obj)
	if msg["recalled"] == true || msg["text"] != req.Text || msg["replyTo"] != reply || meta["sourceDigest"] != req.meta["sourceDigest"] || len(req.Files) == 0 || len(req.Files) != len(msg["files"].([]fileJSON)) {
		return changed
	}
	expected, err := scanStrings(tx.Query(`SELECT json_array(name,size,sha256,coalesce(nullif(?,''),name)) AS item
		FROM files WHERE uploader_id=? AND id IN (SELECT value FROM json_each(?))
		AND ((group_id=? AND seq=?) OR (group_id IS NULL AND upload_group IN ('',?))) ORDER BY item`,
		req.FileSeries, a.ID, mustJSON(req.Files), gid, seq, gid))
	if err != nil {
		return err
	}
	actual, err := scanStrings(tx.Query(`SELECT json_array(name,size,sha256,series) AS item
		FROM files WHERE group_id=? AND seq=? AND file_task_id=? ORDER BY item`, gid, seq, req.FileTaskID))
	if err != nil {
		return err
	}
	if len(expected) != len(req.Files) || !slices.Equal(expected, actual) {
		return changed
	}
	return nil
}

func (s *Server) validateFilePost(tx *sql.Tx, a *actor, gid string, req sendReq, scoped bool) error {
	if req.FileSeries != "" && (len(req.Files) != 1 || strings.TrimSpace(req.FileSeries) == "" || utf8.RuneCountInString(req.FileSeries) > 200 || strings.IndexFunc(req.FileSeries, unicode.IsControl) >= 0) {
		return badRequest("文件系列名仅用于单个附件，最多 200 字")
	}
	if scoped || req.FileTaskID != "" || req.FileSeries != "" {
		if err := s.transferAccess(tx, a, gid, true); err != nil {
			return err
		}
	}
	if req.FileTaskID != "" {
		t, err := s.loadTask(tx, req.FileTaskID)
		if err != nil {
			return notFoundIf(err)
		}
		if t.GroupID != gid || !canEditTask(a, t) {
			return errForbidden()
		}
		if t.Status == "done" || t.FreezeReason != "" {
			return errf(409, "closed_task", "已完成或已冻结的任务不能追加文件")
		}
	}
	return nil
}

type transfer struct {
	ID, Name, SHA256, FileID, GID string
	Size                          int64
}

func (s *Server) partialPath(id string) string {
	return filepath.Join(s.cfg.Data, "files", ".resume-"+id)
}

func (s *Server) beginUpload(c *ctx) (any, error) {
	var in struct {
		Name, SHA256 string
		Size         int64
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if in.Size <= 0 || in.Size > maxTransfer || !shaPattern.MatchString(in.SHA256) ||
		strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) > 200 || strings.ContainsAny(in.Name, "/\\") || in.Name == "." || in.Name == ".." || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
		return nil, badRequest("请提供有效文件名、SHA-256 和文件大小（最多 256 MB）")
	}
	gid := c.r.PathValue("id")
	var id, file string
	err := s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if err := s.transferAccess(tx, c.a, gid, true); err != nil {
			return err
		}
		err := tx.QueryRow(`SELECT id,coalesce(file_id,'') FROM file_uploads WHERE uploader_id=? AND group_id=? AND name=? AND size=? AND sha256=?`, c.a.ID, gid, in.Name, in.Size, in.SHA256).Scan(&id, &file)
		if err == nil {
			_, err = tx.Exec("UPDATE file_uploads SET touched_at=? WHERE id=?", now(), id)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var n, total int64
		if err := tx.QueryRow("SELECT count(*),coalesce(sum(size),0) FROM file_uploads WHERE uploader_id=?", c.a.ID).Scan(&n, &total); err != nil {
			return err
		}
		if n >= 32 || total+in.Size > 8*maxTransfer {
			return errf(429, "pending_uploads", "待发送的文件过多，请先完成已有传输")
		}
		id = store.NewID("up_")
		_, err = tx.Exec(`INSERT INTO file_uploads(id,uploader_id,group_id,name,size,sha256,touched_at) VALUES(?,?,?,?,?,?,?)`, id, c.a.ID, gid, in.Name, in.Size, in.SHA256, now())
		return err
	})
	if err != nil {
		return nil, err
	}
	var offset int64
	if file != "" {
		offset = in.Size
	} else if st, err := os.Stat(s.partialPath(id)); err == nil {
		offset = st.Size()
	} else if !os.IsNotExist(err) {
		return nil, s.storeErr(c, "stat partial", err)
	}
	return obj{"uploadId": id, "offset": offset, "chunkBytes": chunkSize, "fileId": file, "sha256": in.SHA256}, nil
}

// The accepted offset is the physical length, including after a restart.
// A repeated begin returns the current offset or the committed file ID.
// A zero-length PUT at size retries finalisation after a crash.
func (s *Server) putChunk(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	offset, present, err := qInt(c, "offset")
	if err != nil {
		return nil, err
	}
	digest := c.r.Header.Get("X-Pichat-Chunk")
	if !present || !shaPattern.MatchString(digest) {
		return nil, badRequest("缺少分块位置或摘要")
	}
	var u transfer
	load := func() error {
		err := s.db.R.QueryRow(`SELECT id,group_id,name,size,sha256,coalesce(file_id,'') FROM file_uploads WHERE id=? AND uploader_id=?`, id, c.a.ID).Scan(&u.ID, &u.GID, &u.Name, &u.Size, &u.SHA256, &u.FileID)
		if err != nil {
			return notFoundIf(err)
		}
		return s.transferAccess(s.db.R, c.a, u.GID, true)
	}
	if err := load(); err != nil {
		return nil, err
	}
	if c.r.ContentLength > chunkSize {
		return nil, badRequest("单个分块最大 4 MB")
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, chunkSize))
	if err != nil {
		return nil, badRequest("分块读取失败")
	}
	h := sha256.Sum256(data)
	if hex.EncodeToString(h[:]) != digest {
		return nil, badRequest("分块校验失败")
	}
	mu := &s.transferMu[sha256.Sum256([]byte(id))[0]%32]
	mu.Lock()
	defer mu.Unlock()
	if err := load(); err != nil {
		return nil, err
	}
	if u.FileID != "" {
		return obj{"offset": u.Size, "fileId": u.FileID, "sha256": u.SHA256}, nil
	}
	path := s.partialPath(u.ID)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, s.storeErr(c, "create partial", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, s.storeErr(c, "stat partial", err)
	}
	next := offset + int64(len(data))
	if offset != st.Size() || next > u.Size || len(data) == 0 && next != u.Size {
		return nil, errf(409, "offset", "分块位置已变化，请重新查询断点").with("offset", st.Size())
	}
	if _, err = f.WriteAt(data, offset); err != nil {
		_ = f.Truncate(offset)
		return nil, s.storeErr(c, "write partial", err)
	}
	if _, err = s.db.W.Exec("UPDATE file_uploads SET touched_at=? WHERE id=?", now(), id); err != nil {
		return nil, err
	}
	if next < u.Size {
		return obj{"offset": next}, nil
	}
	// WriteAt leaves the read offset at zero. Verify the actual stored bytes.
	head := make([]byte, min(int64(512), u.Size))
	if _, err = io.ReadFull(f, head); err != nil {
		return nil, s.storeErr(c, "read partial", err)
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, io.MultiReader(bytes.NewReader(head), f)); err != nil {
		return nil, s.storeErr(c, "hash partial", err)
	}
	if err := f.Close(); err != nil {
		return nil, s.storeErr(c, "close partial", err)
	}
	mt := uploadType(u.Name, head, path, u.Size)
	if hex.EncodeToString(hash.Sum(nil)) != u.SHA256 || mt == "" || rejectedMime(mt) {
		os.Remove(path)
		_, _ = s.db.W.Exec("DELETE FROM file_uploads WHERE id=?", id)
		if mt == "" {
			return nil, badRequest("NPZ 只接受有效的基础类型数组，最多 256 个，展开后合计不超过 256 MiB")
		}
		if rejectedMime(mt) {
			return nil, badRequest("不支持压缩包、音频和这种视频格式（%s）；视频请用 mp4 或 webm", mt)
		}
		return nil, errf(409, "checksum", "文件 SHA-256 不一致，已丢弃损坏的分块")
	}
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	u.FileID = store.NewID("f_")
	err = s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if err := s.transferAccess(tx, c.a, u.GID, true); err != nil {
			return err
		}
		if err := s.placeBlob(c, path, u.SHA256); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO files(id,uploader_id,name,mime,size,sha256,created_at,upload_group) VALUES(?,?,?,?,?,?,?,?)`, u.FileID, c.a.ID, u.Name, mt, u.Size, u.SHA256, now(), u.GID); err != nil {
			return err
		}
		res, err := tx.Exec("UPDATE file_uploads SET file_id=? WHERE id=?", u.FileID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errNotFound()
		}
		return recordEffect(tx, c.a, "upload", u.FileID)
	})
	if err != nil {
		return nil, err
	}
	os.Remove(path) // duplicate content uses the original blob
	return obj{"offset": u.Size, "fileId": u.FileID, "sha256": u.SHA256}, nil
}
