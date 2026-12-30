package server

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"pichat/internal/update"
	pversion "pichat/internal/version"
)

// version is the running server's version (internal/version/VERSION, overridable at build time).
var version = pversion.Version

// listenerSHA is the sha256 (hex) of the embedded listener script.
func (s *Server) listenerSHA() string {
	s.listenerOnce.Do(func() {
		sum := sha256.Sum256(s.assets.Listener)
		s.listenerSum = hex.EncodeToString(sum[:])
	})
	return s.listenerSum
}

// listenerInfo is sent to agents in the SSE hello so listeners can update themselves.
func (s *Server) listenerInfo() obj {
	return obj{"sha256": s.listenerSHA(), "version": version}
}

// updater returns the configured updater, or a disabled one.
func (s *Server) updater() *update.Updater {
	s.updOnce.Do(func() {
		if s.upd == nil {
			s.upd = update.New(update.Config{Enabled: false, Data: s.cfg.Data, Self: update.Detect(version), Log: s.log})
		}
		s.upd.SetRestart(s.restartInto)
	})
	return s.upd
}

// updateLoop runs the background release check (every 12 h).
func (s *Server) updateLoop(ctx context.Context) {
	s.updater().Loop(ctx, func(r *update.Release) {
		admins, err := scanStrings(s.db.R.Query(`SELECT id FROM principals WHERE kind='human' AND is_admin=1 AND disabled=0`))
		if err != nil {
			s.log.Error("update notify", "err", err)
			return
		}
		f := encodeEvent(0, "update", obj{"available": true, "latest": r.Tag})
		for _, id := range admins {
			s.hub.sendHumans(id, f)
		}
	})
}

// checkPassword verifies the caller's password with the same rate limiting as PATCH /me.
func (s *Server) checkPassword(c *ctx, pw string) error {
	if c.a.TokenKind != "session" {
		return errForbidden()
	}
	if err := s.limited(c, "login"); err != nil {
		return err
	}
	var cur sql.NullString
	s.db.R.QueryRow(`SELECT password_hash FROM principals WHERE id=?`, c.a.ID).Scan(&cur)
	if pw == "" || bcrypt.CompareHashAndPassword([]byte(cur.String), []byte(pw)) != nil {
		s.failed(c, "login")
		return errf(403, "forbidden", "密码不对")
	}
	return nil
}

func (s *Server) getUpdate(c *ctx) (any, error) {
	ctx, cancel := context.WithTimeout(c.r.Context(), 20*time.Second)
	defer cancel()
	return s.updater().StatusIn(c.lang, ctx, c.r.URL.Query().Get("refresh") == "1"), nil
}

func (s *Server) postUpdate(c *ctx) (any, error) {
	var req struct{ Tag, Password string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.checkPassword(c, req.Password); err != nil {
		return nil, err
	}
	u := s.updater()
	if !u.Enabled() {
		return nil, errf(409, "update_disabled", "%s", u.StatusIn(c.lang, c.r.Context(), false).DisabledReason)
	}
	if err := u.Install(strings.TrimSpace(req.Tag)); err != nil {
		if errors.Is(err, update.ErrBusy) {
			return nil, errf(409, "busy", "%s", update.Text(c.lang, err))
		}
		return nil, badRequest("%s", update.Text(c.lang, err))
	}
	s.log.Info("管理员开始在线更新", "by", c.a.Name, "tag", req.Tag)
	writeJSON(c.w, 202, u.StatusIn(c.lang, c.r.Context(), false))
	return nil, nil
}

func (s *Server) postRollback(c *ctx) (any, error) {
	var req struct{ Password string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.checkPassword(c, req.Password); err != nil {
		return nil, err
	}
	path, err := s.updater().Rollback()
	if err != nil {
		if errors.Is(err, update.ErrBusy) {
			return nil, errf(409, "busy", "%s", update.Text(c.lang, err))
		}
		return nil, badRequest("%s", update.Text(c.lang, err))
	}
	if path == "" {
		s.log.Info("管理员清除了没有运行的已安装版本", "by", c.a.Name)
		return obj{"ok": true, "cleared": true}, nil
	}
	s.log.Info("管理员恢复内置版本", "by", c.a.Name, "path", path)
	go s.restartInto(path, "")
	writeJSON(c.w, 202, obj{"ok": true})
	return nil, nil
}

// restartInto restarts the server as path. boot is the installed version it runs as ("" = builtin).
func (s *Server) restartInto(path, boot string) {
	if s.Restart != nil {
		s.Restart(path, boot)
		return
	}
	s.restarting.Store(true)
	ver := boot
	if ver == "" {
		ver = "builtin"
	}
	s.hub.sendAll(encodeEvent(0, "restarting", obj{"version": ver}))
	time.Sleep(300 * time.Millisecond)
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.Close()
	if srv := s.httpSrv; srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := srv.Shutdown(ctx); err != nil {
			s.log.Warn("关闭 HTTP 服务超时", "err", err)
		}
		cancel()
	}
	s.waitBG(5 * time.Second)
	s.db.W.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if boot != "" {
		s.snapshotDB(boot)
	}
	if err := s.db.Close(); err != nil {
		s.log.Warn("关闭数据库", "err", err)
	}
	s.log.Info("重启", "path", path, "version", ver)
	if err := update.ExecRestart(path, boot, update.Detect(version)); err != nil {
		s.log.Error("重启失败，退出（由 supervisor 重新启动）", "path", path, "err", err)
		os.Exit(1)
	}
}

// snapshotDB keeps the previous backup until a complete replacement has been published.
func (s *Server) snapshotDB(ver string) {
	dir := filepath.Join(s.cfg.Data, "bin")
	out := "pre-" + ver + ".db.gz"
	if err := s.writeSnapshot(dir, out); err != nil {
		s.log.Warn("更新前备份数据库失败（继续更新）", "path", filepath.Join(dir, out), "err", err)
		return
	}
	s.log.Info("更新前已备份数据库", "path", filepath.Join(dir, out))
	files, err := os.ReadDir(dir)
	if err != nil {
		s.log.Warn("列出旧备份失败", "err", err)
		return
	}
	for _, file := range files {
		name := file.Name()
		if name == out || !file.Type().IsRegular() || !strings.HasPrefix(name, "pre-") || !(strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".db.gz")) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			s.log.Warn("清理旧备份失败", "file", name, "err", err)
		}
	}
}

func (s *Server) writeSnapshot(dir, out string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// VACUUM needs its own file. Keep both files private, on the destination filesystem.
	stage, err := os.MkdirTemp(dir, ".snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	raw := filepath.Join(stage, "pichat.db")
	if _, err := s.db.W.Exec(`VACUUM INTO ?`, raw); err != nil {
		return err
	}
	in, err := os.Open(raw)
	if err != nil {
		return err
	}
	defer in.Close()
	compressed := filepath.Join(stage, "pichat.db.gz")
	dst, err := os.OpenFile(compressed, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(dst)
	_, err = io.Copy(gz, in)
	err = errors.Join(err, gz.Close())
	if err == nil {
		err = dst.Sync()
	}
	if err = errors.Join(err, dst.Close()); err != nil {
		return err
	}
	return os.Rename(compressed, filepath.Join(dir, out))
}

// sendAll delivers f to every connection (humans and agents).
func (h *hub) sendAll(f frame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.subs {
		for s := range m {
			select {
			case s.ch <- f:
			default:
			}
		}
	}
}
