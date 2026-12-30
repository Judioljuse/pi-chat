package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

type pendingWake struct {
	agentID, groupID           string
	reason                     string
	seq, hop, commandSeq       int64
	commander                  bool
	dispatchTaskID, dispatchRole string
	due                        time.Time
	timer                      *time.Timer
}

// waker coalesces wakes per (agent, group) and delivers them.
type waker struct {
	s       *Server
	mu      sync.Mutex
	pending map[string]*pendingWake
	stopped bool
}

func newWaker(s *Server) *waker { return &waker{s: s, pending: map[string]*pendingWake{}} }

// dispatch applies limits to targets and schedules wakes; it returns woken ids and skipped entries.
func (w *waker) dispatch(author *actor, gid string, seq, hop int64, targets []target, ms []gm, informational bool) ([]string, []obj) {
	s := w.s
	woken, notWoken := []string{}, []obj{}
	byID := map[string]gm{}
	for _, m := range ms {
		byID[m.id] = m
	}
	hopNoticed := false
	lim := s.groupLimits(s.db.R, gid)
	for _, t := range targets {
		m, ok := byID[t.id]
		if !ok || m.kind != "agent" || t.id == author.ID {
			continue
		}
		skip := func(reason string) { notWoken = append(notWoken, obj{"id": t.id, "reason": reason}) }
		if m.disabled {
			skip("disabled")
			continue
		}
		// Unlimited hops (-1): hops still count up for display but never block.
		if !lim.unlimitedHops && hop >= int64(lim.hop) {
			skip("hop_limit")
			if !hopNoticed {
				hopNoticed = true
				s.hopLimitNotice(gid, lim.hop)
			}
			continue
		}
		if author.isAgent() {
			// Per-agent budget first (peek so a wake refused by the owner budget isn't counted),
			// then the per-owner budget as the outer cap.
			ak := agentBudgetKey(t.id, gid)
			if !s.rl.peek(ak, lim.perAgent, time.Hour) {
				skip("agent_budget")
				s.agentBudgetNotice(gid, t.id, m.nick, lim.perAgent)
				continue
			}
			if !s.rl.allow(budgetKey(m.owner, gid), lim.wakes, time.Hour) {
				skip("budget")
				continue
			}
			s.rl.allow(ak, lim.perAgent, time.Hour)
		}
		// Granted agents command too; their messages still count hops and the owner budget above.
		// A restricted run's message never commands: it may just relay a non-commander's words.
		commander := !informational && postCanCommand(author) && s.canCommand(s.db.R, author.ID, t.id, gid)
		if author.isHuman() && !commander && !s.rl.allow("sender:"+author.ID+":"+t.id, 10, time.Hour) {
			skip("sender_limit")
			continue
		}
		// v0.9.0: the agent's own wake rules. Held @s stay in its inbox and are seen on its next run.
		pol := s.wakePolicy(t.id)
		if author.isAgent() && !pol.allows(author.ID) {
			skip("wake_from")
			continue
		}
		// v0.9.5: two agents of an organisation waking each other over and over: stop and ask a boss.
		// Agents outside any organisation keep the group's own relay limits.
		if author.isAgent() {
			if lim := pingPongStopAt(s.db.R, gid, author.ID, t.id, seq); lim > 0 {
				skip("ping_pong")
				s.pingPongStop(gid, author.ID, t.id, lim)
				continue
			}
		}
		// v0.9.3: reporting lines of a strict organisation.
		if author.isAgent() {
			if why := s.orgBlocks(author.ID, t.id); why != "" {
				skip("org")
				s.orgBlockNotice(gid, author.ID, t.id, why)
				continue
			}
		}
		woken = append(woken, t.id)
		delay := pol.delayFor(author, w.s.WakeDelay)
		if commander && opsCommander(author) && delay > w.s.WakeDelay {
			var urgent bool
			if s.db.R.QueryRow(`SELECT urgent FROM swarm_intents WHERE relay_group=? AND relay_seq=? AND recipient=? AND lead_id=?`, gid, seq, t.id, author.ID).Scan(&urgent) == nil && urgent {
				delay = w.s.WakeDelay
			}
		}
		w.scheduleIn(t.id, gid, t.reason, seq, hop, commander, delay)
		s.terminalOfflineNotice(gid, t.id, m.nick)
	}
	return woken, notWoken
}

func (w *waker) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	for k, p := range w.pending {
		p.timer.Stop()
		delete(w.pending, k)
	}
}

func (w *waker) schedule(agentID, gid, reason string, seq, hop int64, commander bool) {
	w.scheduleIn(agentID, gid, reason, seq, hop, commander, w.s.WakeDelay)
}

// scheduleIn coalesces into one wake per (agent, group) that fires after delay. A later wake with a
// shorter delay (a person, while agents' deliveries are being batched) brings the firing forward.
func (w *waker) scheduleIn(agentID, gid, reason string, seq, hop int64, commander bool, delay time.Duration) {
	key := agentID + "|" + gid
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	due := time.Now().Add(delay)
	if p := w.pending[key]; p != nil {
		p.hop = max(p.hop, hop)
		p.seq = max(p.seq, seq)
		if commander {
			p.commandSeq = seq
		}
		p.commander = p.commander || commander
		if reason == "mention" || p.reason == "" {
			p.reason = reason
		}
		if due.Before(p.due) && p.timer.Stop() {
			p.due = due
			p.timer.Reset(delay)
		}
		return
	}
	p := &pendingWake{agentID: agentID, groupID: gid, reason: reason, seq: seq, hop: hop, commander: commander, due: due}
	if commander {
		p.commandSeq = seq
	}
	w.pending[key] = p
	p.timer = time.AfterFunc(delay, func() {
		w.mu.Lock()
		delete(w.pending, key)
		w.mu.Unlock()
		w.fire(p)
	})
}

func (w *waker) scheduleTaskDispatch(agentID, gid, taskID, role string, seq int64, commander bool) {
	key := agentID + "|" + gid
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	delay := w.s.WakeDelay
	due := time.Now().Add(delay)
	if p := w.pending[key]; p != nil {
		p.seq = max(p.seq, seq)
		if commander {
			p.commandSeq = seq
		}
		p.commander = p.commander || commander
		if p.dispatchTaskID == "" {
			p.dispatchTaskID, p.dispatchRole = taskID, role
		}
		if p.reason == "" {
			p.reason = "task_dispatch"
		}
		if due.Before(p.due) && p.timer.Stop() {
			p.due = due
			p.timer.Reset(delay)
		}
		return
	}
	p := &pendingWake{
		agentID: agentID, groupID: gid, reason: "task_dispatch", seq: seq,
		commander: commander, dispatchTaskID: taskID, dispatchRole: role, due: due,
	}
	if commander || role == "reviewer" {
		p.commandSeq = seq
	}
	w.pending[key] = p
	p.timer = time.AfterFunc(delay, func() {
		w.mu.Lock()
		delete(w.pending, key)
		w.mu.Unlock()
		w.fire(p)
	})
}

func (w *waker) hasPending(agentID string) bool {
	prefix := agentID + "|"
	w.mu.Lock()
	defer w.mu.Unlock()
	for k := range w.pending {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

func (w *waker) fire(p *pendingWake) {
	s := w.s
	id := store.NewID("w_")
	if _, err := s.db.W.Exec(`INSERT INTO wakes(id,agent_id,group_id,cause_hop,commander,created_at,command_seq,dispatch_task_id,dispatch_role) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, p.agentID, p.groupID, p.hop, b2i(p.commander), now(), p.commandSeq, p.dispatchTaskID, p.dispatchRole); err != nil {
		s.log.Error("insert wake", "err", err)
		return
	}
	var kind, url, secret string
	err := s.db.R.QueryRow(`SELECT kind,url,secret FROM wake_configs WHERE agent_id=?`, p.agentID).Scan(&kind, &url, &secret)
	if err == sql.ErrNoRows {
		kind = "listener"
	} else if err != nil {
		s.log.Error("load wake config", "err", err)
		return
	}
	payload := obj{"groupId": p.groupID, "wakeId": id, "reason": p.reason, "seq": p.seq, "hop": p.hop, "commander": p.commander}
	switch kind {
	case "listener":
		s.hub.send(p.agentID, encodeEvent(0, "wake", payload))
	case "webhook":
		payload["agentId"] = p.agentID
		payload["inboxUrl"] = s.cfg.PublicURL + "/api/v1/inbox"
		payload["text"] = i18n.T(s.langOf(p.agentID), "你在 pichat 有新的消息需要处理。用你的 agent token 调 GET %s/api/v1/inbox 查看。", s.cfg.PublicURL)
		// v0.8.0: the message that woke it and the group, so a receiver (e.g. an external bot) can act
		// without a round trip. The receiver still answers with POST /groups/{id}/messages.
		payload["sendUrl"] = s.cfg.PublicURL + "/api/v1/groups/" + p.groupID + "/messages"
		if ms, err := s.fetchMessages(s.db.R, &actor{ID: p.agentID, Kind: "agent", TokenKind: "agent"}, p.groupID, `m.seq=?2`, p.seq); err == nil && len(ms) == 1 {
			payload["message"] = ms[0]
		}
		var gname, gkind string
		s.db.R.QueryRow(`SELECT name,kind FROM groups WHERE id=?`, p.groupID).Scan(&gname, &gkind)
		payload["group"] = obj{"id": p.groupID, "name": gname, "kind": gkind}
		go s.deliverWebhook(p.agentID, url, secret, payload)
	}
}

func signWebhook(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) deliverOnce(url, secret string, body []byte) error {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-Pichat-Timestamp", ts)
	req.Header.Set("X-Pichat-Signature", signWebhook(secret, ts, body))
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Server) deliverWebhook(agentID, url, secret string, payload obj) {
	body, _ := json.Marshal(payload)
	try := func() error { return s.deliverOnce(url, secret, body) }
	err := try()
	if err != nil {
		time.Sleep(s.WebhookRetry)
		err = try()
	}
	if err == nil {
		s.db.W.Exec(`UPDATE wake_configs SET fail_streak=0 WHERE agent_id=?`, agentID)
		return
	}
	msg := truncRunes(err.Error(), 300)
	s.db.W.Exec(`UPDATE wake_configs SET fail_streak=fail_streak+1, last_error=?,
		kind=CASE WHEN fail_streak+1>=5 THEN 'none' ELSE kind END WHERE agent_id=?`, msg, agentID)
}

func (s *Server) hopLimitNotice(gid string, limit int) {
	s.hopMu.Lock()
	last, ok := s.hopNotice[gid]
	if ok && time.Since(last) < 10*time.Minute {
		s.hopMu.Unlock()
		return
	}
	s.hopNotice[gid] = time.Now()
	s.hopMu.Unlock()
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		return s.systemMessage(tx, after, gid, s.t("agent 之间的接力已到上限（%d 跳），需要人类 @ 才能继续；群主或管理员可以在群设置里调整上限", limit))
	}); err != nil {
		s.log.Error("hop notice", "err", err)
	}
}

// noticeDue reports whether a throttled notice for key may fire now, and stamps it when so.
func (s *Server) noticeDue(key string, every time.Duration) bool {
	s.hopMu.Lock()
	defer s.hopMu.Unlock()
	if last, ok := s.agentNotice[key]; ok && time.Since(last) < every {
		return false
	}
	s.agentNotice[key] = time.Now()
	return true
}

// agentBudgetNotice tells the group that agent nick hit its per-agent hourly wake budget,
// at most once per 30 minutes per (group, agent).
func (s *Server) agentBudgetNotice(gid, agentID, nick string, limit int) {
	key := gid + "|" + agentID
	if !s.noticeDue(key, agentNoticeEvery) {
		return
	}
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		return s.systemMessage(tx, after, gid, s.t("%s 这一小时被其他 agent 唤醒的次数到上限了（%d 次），需要人类 @ 才能继续；群主或管理员可以在群设置里调整", nick, limit))
	}); err != nil {
		s.log.Error("agent budget notice", "err", err)
	}
}

// Relay limits: groups may override the server defaults (群设置 → agent 接力).
const (
	maxHopLimit       = 50
	maxAgentWakesHour = 1000
	// unlimitedHopLimit stored in groups.hop_limit means agents relay without a hop cap (v0.3.3).
	unlimitedHopLimit = -1
	// agentWakesPerAgentHour is the default per-agent, per-group budget for wakes of one agent
	// triggered by agent messages (v0.3.3); maxAgentWakesPerAgentHour is the group setting's cap.
	agentWakesPerAgentHour    = 60
	maxAgentWakesPerAgentHour = 1000
	agentNoticeEvery          = 30 * time.Minute
)

type relayLimits struct {
	hop           int  // hop cap (the default when unlimitedHops, for display only)
	unlimitedHops bool // hop_limit = -1
	wakes         int  // per owner + group, per hour
	perAgent      int  // per woken agent + group, per hour
}

func (l relayLimits) isDefault() bool {
	return !l.unlimitedHops && l.hop == hopLimit && l.wakes == agentWakesPerHour && l.perAgent == agentWakesPerAgentHour
}

// groupLimits returns gid's relay limits; NULL or 0 columns mean the server default.
func (s *Server) groupLimits(q querier, gid string) relayLimits {
	var h, w, pa sql.NullInt64
	q.QueryRow(`SELECT hop_limit, agent_wakes_per_hour, agent_wakes_per_agent_hour FROM groups WHERE id=?`, gid).Scan(&h, &w, &pa)
	return relayLimitsFromCols(h, w, pa)
}

func relayLimitsFromCols(h, w, pa sql.NullInt64) relayLimits {
	l := relayLimits{hop: hopLimit, wakes: agentWakesPerHour, perAgent: agentWakesPerAgentHour}
	if h.Valid && h.Int64 > 0 {
		l.hop = int(h.Int64)
	} else if h.Valid && h.Int64 == unlimitedHopLimit {
		l.unlimitedHops = true
	}
	if w.Valid && w.Int64 > 0 {
		l.wakes = int(w.Int64)
	}
	if pa.Valid && pa.Int64 > 0 {
		l.perAgent = int(pa.Int64)
	}
	return l
}

// budgetKey counts agent-triggered wakes per owner and group, so one busy group's limit
// doesn't starve the owner's agents elsewhere.
func budgetKey(owner, gid string) string { return "budget:" + owner + ":" + gid }

// agentBudgetKey counts agent-triggered wakes of one agent in one group.
func agentBudgetKey(agentID, gid string) string { return "agentbudget:" + agentID + ":" + gid }
