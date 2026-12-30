package server

// v0.8.0 connectors.
//
// Incoming: an external system (GitHub, CI, alerting, a Feishu-style bot) posts an event into a
// group at POST /api/v1/hooks/{id}/{token}. The text is posted as a system-style message from the
// hook and may wake one agent of the group (as a commander only when the owner said so).
//
// Outgoing: the webhook wake (since v0.1) now carries the triggering message, and can be tested
// from the web page.

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

const (
	maxHooksPerGroup = 20
	maxHookText      = 4000
	hookPerHour      = 120
)

func (s *Server) hookManager(a *actor, gid string) error {
	role, err := s.role(s.db.R, a, gid)
	if err != nil {
		return err
	}
	if !isManager(role) {
		return errf(403, "forbidden", "只有群主和管理员能管理接入")
	}
	if s.workspaceBot(s.db.R, gid) != "" {
		return badRequest("工作区不能接入外部事件")
	}
	return nil
}

func (s *Server) hookJSON(q querier, id string) (obj, error) {
	var gid, name, by string
	var wake sql.NullString
	var cmd, count int
	var created int64
	var last sql.NullInt64
	if err := q.QueryRow(`SELECT group_id,name,wake_agent,commander,created_by,created_at,last_at,count FROM group_hooks WHERE id=?`, id).
		Scan(&gid, &name, &wake, &cmd, &by, &created, &last, &count); err != nil {
		return nil, notFoundIf(err)
	}
	h := obj{"id": id, "groupId": gid, "name": name, "wakeAgent": nil, "commander": cmd != 0, "createdAt": created, "lastAt": nil, "count": count,
		"url": s.cfg.PublicURL + "/api/v1/hooks/" + id + "/<token>"}
	if wake.Valid {
		h["wakeAgent"] = obj{"id": wake.String, "name": s.principalName(q, gid, wake.String)}
	}
	if last.Valid {
		h["lastAt"] = last.Int64
	}
	return h, nil
}

func (s *Server) getHooks(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	if err := s.hookManager(c.a, gid); err != nil {
		return nil, err
	}
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM group_hooks WHERE group_id=? ORDER BY created_at`, gid))
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, id := range ids {
		h, err := s.hookJSON(s.db.R, id)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return obj{"hooks": out}, nil
}

type hookReq struct {
	Name      *string `json:"name"`
	WakeAgent *string `json:"wakeAgent"` // agent id in the group; "" = wake no one
	Commander *bool   `json:"commander"`
}

func (s *Server) checkHookWake(gid, agent string, commander bool, a *actor) error {
	if agent == "" {
		if commander {
			return badRequest("没有要唤醒的 agent 时不能选「当作指令」")
		}
		return nil
	}
	var kind string
	if err := s.db.R.QueryRow(`SELECT p.kind FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND m.principal_id=?`, gid, agent).Scan(&kind); err != nil || kind != "agent" {
		return badRequest("要唤醒的必须是这个群里的 agent")
	}
	// Commanding an agent through a hook is the agent owner's call, like a grant.
	if commander && s.ownAgent(s.db.R, a, agent) != nil {
		return errf(403, "forbidden", "只有 agent 的 owner 能让外部事件当作给它的指令")
	}
	return nil
}

func (s *Server) postHook(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	if err := s.hookManager(c.a, gid); err != nil {
		return nil, err
	}
	var req hookReq
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == "" || utf8.RuneCountInString(name) > 32 {
		return nil, badRequest("名字 1 到 32 字（会显示为消息的来源，例如 GitHub、告警）")
	}
	wake, cmd := "", false
	if req.WakeAgent != nil {
		wake = strings.TrimSpace(*req.WakeAgent)
	}
	if req.Commander != nil {
		cmd = *req.Commander
	}
	if err := s.checkHookWake(gid, wake, cmd, c.a); err != nil {
		return nil, err
	}
	var n int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM group_hooks WHERE group_id=?`, gid).Scan(&n)
	if n >= maxHooksPerGroup {
		return nil, errf(409, "conflict", "一个群最多 %d 个接入", maxHooksPerGroup)
	}
	id, token := store.NewID("hk_"), "hkt_"+store.RandString(24)
	if _, err := s.db.W.Exec(`INSERT INTO group_hooks(id,group_id,name,token_hash,wake_agent,commander,created_by,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		id, gid, name, store.Hash(token), nullStr(wake), b2i(cmd), c.a.ID, now()); err != nil {
		return nil, err
	}
	h, err := s.hookJSON(s.db.R, id)
	if err != nil {
		return nil, err
	}
	h["url"] = s.cfg.PublicURL + "/api/v1/hooks/" + id + "/" + token
	return obj{"hook": h, "token": token}, nil
}

func (s *Server) hookOfManager(c *ctx) (string, error) {
	id := c.r.PathValue("id")
	var gid string
	if err := s.db.R.QueryRow(`SELECT group_id FROM group_hooks WHERE id=?`, id).Scan(&gid); err != nil {
		return "", errf(404, "not_found", "没有这个接入")
	}
	if err := s.hookManager(c.a, gid); err != nil {
		return "", err
	}
	return gid, nil
}

func (s *Server) patchHook(c *ctx) (any, error) {
	gid, err := s.hookOfManager(c)
	if err != nil {
		return nil, err
	}
	id := c.r.PathValue("id")
	var req hookReq
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	var curWake sql.NullString
	var curCmd int
	s.db.R.QueryRow(`SELECT wake_agent,commander FROM group_hooks WHERE id=?`, id).Scan(&curWake, &curCmd)
	wake, cmd := curWake.String, curCmd != 0
	if req.WakeAgent != nil {
		wake = strings.TrimSpace(*req.WakeAgent)
		if wake == "" {
			cmd = false
		}
	}
	if req.Commander != nil {
		cmd = *req.Commander
	}
	if err := s.checkHookWake(gid, wake, cmd, c.a); err != nil {
		return nil, err
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" || utf8.RuneCountInString(n) > 32 {
			return nil, badRequest("名字 1 到 32 字")
		}
		if _, err := s.db.W.Exec(`UPDATE group_hooks SET name=? WHERE id=?`, n, id); err != nil {
			return nil, err
		}
	}
	if _, err := s.db.W.Exec(`UPDATE group_hooks SET wake_agent=?,commander=? WHERE id=?`, nullStr(wake), b2i(cmd), id); err != nil {
		return nil, err
	}
	h, err := s.hookJSON(s.db.R, id)
	return obj{"hook": h}, err
}

func (s *Server) deleteHook(c *ctx) (any, error) {
	if _, err := s.hookOfManager(c); err != nil {
		return nil, err
	}
	_, err := s.db.W.Exec(`DELETE FROM group_hooks WHERE id=?`, c.r.PathValue("id"))
	return obj{}, err
}

// hookTextIn turns an incoming body into message text in lang: JSON {text|message|content|title+body}
// (and a few GitHub/Alertmanager shapes), or the raw body as plain text.
func hookTextIn(lang string, body []byte, ct string) string {
	t := strings.TrimSpace(string(body))
	if !strings.Contains(ct, "json") && !strings.HasPrefix(t, "{") {
		return t
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return t
	}
	str := func(v any) string { x, _ := v.(string); return strings.TrimSpace(x) }
	for _, k := range []string{"text", "message", "content", "msg"} {
		if v := str(m[k]); v != "" {
			if title := str(m["title"]); title != "" {
				return title + "\n" + v
			}
			return v
		}
	}
	if title := str(m["title"]); title != "" {
		if b := str(m["body"]); b != "" {
			return title + "\n" + b
		}
		return title
	}
	// GitHub: action + pull_request/issue title + url; repository.full_name.
	repo := ""
	if r, ok := m["repository"].(map[string]any); ok {
		repo = str(r["full_name"])
	}
	for _, k := range []string{"pull_request", "issue", "release", "workflow_run", "check_run"} {
		if o, ok := m[k].(map[string]any); ok {
			title := str(o["title"])
			if title == "" {
				title = str(o["name"])
			}
			parts := []string{}
			if repo != "" {
				parts = append(parts, repo)
			}
			parts = append(parts, strings.ReplaceAll(k, "_", " ")+" "+str(m["action"])+i18n.T(lang, "：")+title)
			if c := str(o["conclusion"]); c != "" {
				parts = append(parts, i18n.T(lang, "结果 %s", c))
			}
			if u := str(o["html_url"]); u != "" {
				parts = append(parts, u)
			}
			return strings.Join(parts, "\n")
		}
	}
	// Alertmanager: alerts[].annotations.summary.
	if as, ok := m["alerts"].([]any); ok && len(as) > 0 {
		lines := []string{i18n.T(lang, "告警 %s（%d 条）", str(m["status"]), len(as))}
		for i, x := range as {
			if i >= 10 {
				break
			}
			a, _ := x.(map[string]any)
			ann, _ := a["annotations"].(map[string]any)
			lab, _ := a["labels"].(map[string]any)
			line := str(ann["summary"])
			if line == "" {
				line = str(lab["alertname"])
			}
			lines = append(lines, "- "+line)
		}
		return strings.Join(lines, "\n")
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return "```json\n" + string(b) + "\n```"
}

// hookDeliveryKeep: how long a delivery id is remembered (GitHub redelivers within hours; a
// manual redelivery from its settings page can come days later).
const hookDeliveryKeep = 7 * 24 * time.Hour

// deliveryHeaders: the event id headers of the systems that redeliver (GitHub, GitLab, Gitea,
// Stripe-style Idempotency-Key, and a generic X-Event-Id).
var deliveryHeaders = []string{"X-GitHub-Delivery", "X-Gitlab-Event-UUID", "X-Gitea-Delivery", "Idempotency-Key", "X-Event-Id"}

func deliveryID(h http.Header) string {
	for _, k := range deliveryHeaders {
		if v := strings.TrimSpace(h.Get(k)); v != "" {
			if len(v) > 200 {
				v = v[:200]
			}
			return k + ":" + v
		}
	}
	return ""
}

// POST /api/v1/hooks/{id}/{token}: public, authenticated by the token in the URL.
func (s *Server) receiveHook(w http.ResponseWriter, r *http.Request) {
	id, tok := r.PathValue("id"), r.PathValue("token")
	var gid, name string
	var hash []byte
	var wake sql.NullString
	var cmd int
	err := s.db.R.QueryRow(`SELECT group_id,name,token_hash,wake_agent,commander FROM group_hooks WHERE id=?`, id).Scan(&gid, &name, &hash, &wake, &cmd)
	if err != nil || subtle.ConstantTimeCompare(hash, store.Hash(tok)) != 1 {
		s.writeErr(w, s.reqLang(r, nil), errf(404, "not_found", "没有这个接入"))
		return
	}
	if !s.rl.allow("hook:"+id, hookPerHour, time.Hour) {
		s.writeErr(w, s.reqLang(r, nil), errf(429, "rate_limited", "这个接入每小时最多 %d 条", hookPerHour))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		s.writeErr(w, s.reqLang(r, nil), badRequest("读取请求失败"))
		return
	}
	text := hookTextIn(s.instanceLang(), body, r.Header.Get("Content-Type"))
	if ev := r.Header.Get("X-GitHub-Event"); ev == "ping" {
		text = s.t("GitHub 接入测试（ping）成功")
	}
	if text == "" {
		s.writeErr(w, s.reqLang(r, nil), badRequest("内容是空的"))
		return
	}
	if utf8.RuneCountInString(text) > maxHookText {
		text = string([]rune(text)[:maxHookText]) + s.t("\n…（太长，已截断）")
	}
	full := "📥 " + name + s.t("：") + "\n" + text
	delivery := deliveryID(r.Header)
	var seq int64
	var dup bool
	var forAgent string
	if wake.Valid {
		forAgent = wake.String
	}
	err = s.tx(func(tx *sql.Tx, after *[]func()) error {
		// v1.2.0: a redelivered event (same delivery id) is answered with the first one's seq.
		if delivery != "" {
			if err := tx.QueryRow(`SELECT seq FROM hook_deliveries WHERE hook_id=? AND delivery_id=?`, id, delivery).Scan(&seq); err == nil {
				dup = true
				return nil
			}
		}
		// An agent that left the group is no longer woken.
		if forAgent != "" {
			var in int
			tx.QueryRow(`SELECT COUNT(*) FROM members WHERE group_id=? AND principal_id=?`, gid, forAgent).Scan(&in)
			if in == 0 {
				forAgent = ""
			}
		}
		var err error
		seq, err = s.systemMessageFor(tx, after, gid, full, obj{"type": "hook", "hookId": id, "hookName": name, "agentId": nullable(forAgent), "commander": cmd != 0 && forAgent != ""}, forAgent)
		if err != nil {
			return err
		}
		if delivery != "" {
			t := now()
			if _, err := tx.Exec(`INSERT INTO hook_deliveries(hook_id,delivery_id,seq,at) VALUES(?,?,?,?)`, id, delivery, seq, t); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM hook_deliveries WHERE at<?`, t-hookDeliveryKeep.Milliseconds()); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE group_hooks SET last_at=?,count=count+1 WHERE id=?`, now(), id)
		return err
	})
	if err != nil {
		s.writeErr(w, s.reqLang(r, nil), err)
		return
	}
	if dup {
		writeJSON(w, 200, obj{"ok": true, "seq": seq, "duplicate": true})
		return
	}
	if forAgent != "" {
		s.wk.schedule(forAgent, gid, "mention", seq, 0, cmd != 0)
	}
	writeJSON(w, 200, obj{"ok": true, "seq": seq})
}

// POST /agents/{id}/wake/test: send a sample wake to the agent's webhook now.
func (s *Server) testWake(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	var kind, url, secret string
	s.db.R.QueryRow(`SELECT kind,url,secret FROM wake_configs WHERE agent_id=?`, id).Scan(&kind, &url, &secret)
	if kind != "webhook" {
		return nil, badRequest("这个 agent 的唤醒方式不是 webhook")
	}
	if !s.rl.allow("waketest:"+id, 20, time.Hour) {
		return nil, errf(429, "rate_limited", "测试太频繁，每小时最多 20 次")
	}
	body, _ := json.Marshal(obj{"test": true, "agentId": id, "groupId": "", "wakeId": "w_test", "reason": "test", "seq": 0, "hop": 0, "commander": false,
		"inboxUrl": s.cfg.PublicURL + "/api/v1/inbox", "text": c.t("这是 pichat 发来的测试唤醒。"), "message": nil})
	if err := s.deliverOnce(url, secret, body); err != nil {
		return obj{"ok": false, "error": truncRunes(err.Error(), 300)}, nil
	}
	return obj{"ok": true}, nil
}
