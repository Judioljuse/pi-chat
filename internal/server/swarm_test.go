package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type swarmLab struct {
	*env
	u, lead     *client
	agents      map[string]*client
	src, ws, id string
}

func newSwarmLab(t *testing.T, keys string) *swarmLab {
	l := &swarmLab{env: newEnv(t), agents: map[string]*client{}}
	l.u = l.human("owner")
	l.src = l.u.group("project")
	l.lead = l.agent(l.u, "Coordinator", l.src)
	ids := []string{}
	for _, label := range keys {
		a := l.agent(l.u, "Group"+string(label), "")
		l.agents[string(label)] = a
		ids = append(ids, a.id)
	}
	l.ws = l.u.ok("PUT", "/agents/"+l.lead.id+"/helpers", obj{"helperIds": ids})["agent"].(obj)["workspaceId"].(string)
	return l
}
func stepSpec(key string, needs ...string) swarmSpec {
	return swarmSpec{Key: key, Title: "Experiment " + key, Worker: "Group" + key, Needs: needs}
}
func (l *swarmLab) start(xs ...swarmSpec) {
	l.t.Helper()
	m := l.u.ok("POST", "/swarms", swarmRequest{Action: "start", Lead: l.lead.id, Goal: "Compare out-of-sample results", Steps: xs})
	l.id = m["run"].(obj)["id"].(string)
}
func (l *swarmLab) current() *swarmRun {
	l.t.Helper()
	r, err := swarmLoad(l.s.db.R, l.id)
	if err != nil {
		l.t.Fatal(err)
	}
	return r
}
func (l *swarmLab) patch(key string, values obj) obj {
	l.t.Helper()
	return taskOf(l.agents[key].ok("PATCH", "/tasks/"+l.current().step(key).Task, values))
}
func (l *swarmLab) control(action, key string) {
	l.t.Helper()
	l.u.ok("POST", "/swarms", swarmRequest{Action: action, ID: l.id, Revision: l.current().Revision, Step: key})
}
func (l *swarmLab) want(states string) {
	l.t.Helper()
	got := []string{}
	for _, v := range l.current().Steps {
		got = append(got, v.Key+":"+v.State)
	}
	if strings.Join(got, " ") != states {
		l.t.Fatalf("got %v, want %s", got, states)
	}
}
func (l *swarmLab) notifications(key, kind string) int {
	l.t.Helper()
	var n int
	if err := l.s.db.R.QueryRow("SELECT count(*) FROM swarm_events WHERE run_id=? AND step=? AND kind=? AND message_seq>0", l.id, key, kind).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}
func (l *swarmLab) deliver(key string) {
	l.t.Helper()
	seq := l.agents[key].send(l.ws, obj{"text": "Completed new evidence for " + key, "ignoreNew": true})["message"].(obj)["seq"]
	l.patch(key, obj{"deliverySeq": seq})
}
func (l *swarmLab) finish(key string) {
	l.t.Helper()
	l.patch(key, obj{"status": "doing"})
	l.deliver(key)
	l.patch(key, obj{"status": "done"})
}
func (l *swarmLab) receipt(key, s string, files []string, checks map[string]string) {
	l.t.Helper()
	for _, f := range files {
		l.agents[key].ok("POST", "/groups/"+l.ws+"/files/"+f+"/receipts", obj{"state": s, "sha256": checks[f]})
	}
}
func TestSwarmFactorResearch(t *testing.T) {
	l := newSwarmLab(t, "ABCDEF")
	a := stepSpec("A")
	a.Reviewer = "GroupF"
	a.Outputs = []string{"tier_a.csv", "tier_b.csv"}
	l.start(a, stepSpec("B", "A"), stepSpec("C", "A"), stepSpec("D", "A"), stepSpec("E"), stepSpec("F"))
	l.want("A:queued B:waiting C:waiting D:waiting E:queued F:queued")
	aw := commanderRun(t, l.env, l.agents["A"], l.ws)
	if aw == "" {
		t.Fatal("missing worker token")
	}
	l.patch("A", obj{"status": "doing", "progress": "18/63"})
	for _, key := range []string{"B", "C", "D"} {
		if l.current().step(key).Task != "" || l.notifications(key, "assign") != 0 {
			t.Fatal("premature release", key)
		}
	}
	l.finish("F")
	task := l.current().step("A").Task
	base := "/tasks/" + task
	clientA := l.agents["A"]
	upload := func(name string) string {
		raw := []byte("factor,date\n" + name + ",2024-12-31\n")
		u := clientA.ok("POST", "/groups/"+l.ws+"/file-uploads", obj{"name": name, "size": len(raw), "sha256": fileHash(raw)})
		return clientA.chunk(u["uploadId"].(string), 0, raw, fileHash(raw), 200)["fileId"].(string)
	}
	post := func(f []string) any {
		return clientA.send(l.ws, obj{"files": f, "fileTaskId": task, "text": "Both inputs attached", "ignoreNew": true})["message"].(obj)["seq"]
	}
	if r := clientA.do("PATCH", base, obj{"deliverySeq": post([]string{upload(a.Outputs[0])})}); r.status != 409 {
		t.Fatal("partial batch", r)
	}
	files := []string{upload(a.Outputs[0]), upload(a.Outputs[1])}
	checks := map[string]string{}
	for i, name := range a.Outputs {
		checks[files[i]] = fileHash([]byte("factor,date\n" + name + ",2024-12-31\n"))
	}
	seq := post(files)
	l.patch("A", obj{"deliverySeq": seq})
	l.want("A:review B:waiting C:waiting D:waiting E:queued F:done")
	if l.notifications("A", "review") != 1 {
		t.Fatal("missing review notice")
	}
	review := obj{"review": "pass", "scopeVersion": l.current().step("A").Version}
	if r := l.agents["F"].do("PATCH", base, review); r.status != 409 {
		t.Fatal("unverified review", r)
	}
	for _, s := range []string{"downloaded", "verified"} {
		l.receipt("F", s, files, checks)
	}
	l.agents["F"].ok("PATCH", base, review)
	l.want("A:done B:queued C:queued D:queued E:queued F:done")
	l.s.fireSwarms()
	if r := l.agents["F"].do("PATCH", base, review); r.status < 400 {
		t.Fatal("duplicate review accepted")
	}
	for _, k := range []string{"B", "C", "D"} {
		if l.notifications(k, "assign") != 1 {
			t.Fatal("wrong assignment count", k)
		}
		if r := l.agents[k].do("PATCH", "/tasks/"+l.current().step(k).Task, obj{"status": "doing"}); r.status != 409 {
			t.Fatal("unverified start", k, r)
		}
	}
	for _, k := range []string{"B", "D"} {
		for _, s := range []string{"downloaded", "verified"} {
			l.receipt(k, s, files, checks)
		}
		l.patch(k, obj{"status": "doing"})
		id := l.current().step(k).Task
		out := l.agents[k].send(l.ws, obj{"text": "New experiment output", "ignoreNew": true})["message"].(obj)["seq"]
		if r := l.agents[k].do("PATCH", "/tasks/"+id, obj{"deliverySeq": out}); r.status != 409 {
			t.Fatal("missing use receipt", r)
		}
		l.receipt(k, "used", files, checks)
	}
	l.patch("C", obj{"status": "blocked", "blockedBy": "cannot access storage"})
	l.deliver("B")
	l.patch("B", obj{"status": "done"})
	l.want("A:done B:done C:blocked D:doing E:queued F:done")
	snapshot := l.u.ok("GET", "/swarms/"+l.id, nil)
	if len(snapshot["members"].([]any)) != 7 || len(snapshot["files"].([]any)) != 2 {
		t.Fatal("bad view")
	}
	clientA.ok("DELETE", fmt.Sprintf("/groups/%s/messages/%.0f", l.ws, seq), nil)
	l.want("A:stale B:stale C:stale D:stale E:queued F:done")
	for _, k := range []string{"B", "C", "D"} {
		id := l.current().step(k).Task
		if r := l.agents[k].do("PATCH", "/tasks/"+id, obj{"status": "done"}); r.status != 409 {
			t.Fatal("stale output accepted", r)
		}
		old, err := l.s.loadTask(l.s.db.R, id)
		if err != nil || old.Status != "blocked" || old.DeliverySeq != 0 {
			t.Fatal("old result still usable", err)
		}
	}
	l.control("retry", "A")
	if l.current().step("A").Task == task {
		t.Fatal("reused withdrawn task")
	}
	l.want("A:queued B:stale C:stale D:stale E:queued F:done")
}

func TestSwarmToolAndPrivacy(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	seq := l.u.send(l.src, obj{"text": "@Coordinator [Swarm] independent studies"})["message"].(obj)["seq"]
	rt := commanderRun(t, l.env, l.lead, l.src)
	req := obj{"action": "start", "goal": "Compare signals", "sourceSeq": seq, "steps": []swarmSpec{stepSpec("A"), stepSpec("B", "A")}}
	for i := 0; i < 2; i++ {
		body, bad := botTool(t, l.env, rt, "swarm", req)
		if bad {
			t.Fatal(body)
		}
		var response struct {
			Run swarmRun `json:"run"`
		}
		if err := json.Unmarshal([]byte(body), &response); err != nil {
			t.Fatal(err, body)
		}
		if i == 1 && l.id != response.Run.ID {
			t.Fatal("duplicate plan")
		}
		l.id = response.Run.ID
	}
	if l.notifications("A", "assign") != 1 {
		t.Fatal("duplicate notice")
	}
	if stranger := l.human("outsider"); stranger.do("GET", "/swarms/"+l.id, nil).status != 404 || len(stranger.ok("GET", "/swarms", nil)["runs"].([]any)) != 0 {
		t.Fatal("leaked workspace")
	}
	if l.agents["A"].do("GET", "/swarms/"+l.id, nil).status < 400 {
		t.Fatal("web view for agent")
	}
	token := commanderRun(t, l.env, l.agents["A"], l.ws)
	if txt, bad := botTool(t, l.env, token, "swarm", obj{"action": "status", "id": l.id}); bad || strings.Contains(txt, l.src) {
		t.Fatal("origin leaked", txt)
	}
	if _, bad := botTool(t, l.env, token, "swarm", obj{"action": "cancel", "id": l.id, "revision": l.current().Revision}); !bad {
		t.Fatal("worker cancelled")
	}
	if _, bad := botTool(t, l.env, token, "swarm", obj{"action": "post", "id": l.id, "step": "A", "to": "GroupB", "text": "@all [artifact] done"}); bad {
		t.Fatal("post rejected")
	}
	if l.notifications("B", "assign") != 0 {
		t.Fatal("free text released a step")
	}
	l.control("pause", "")
	if l.agents["A"].do("PATCH", "/tasks/"+l.current().step("A").Task, obj{"status": "doing"}).status != 409 {
		t.Fatal("paused task")
	}
	l.control("resume", "")
	l.finish("A")
	l.finish("B")
	if l.current().State != "completed" || l.notifications("", "complete") != 1 {
		t.Fatal("missing completion")
	}
}

func TestSwarmLimitsAndMonitor(t *testing.T) {
	l := newSwarmLab(t, "ABCD")
	for _, k := range []string{"A", "B", "C"} {
		if _, err := l.s.db.W.Exec("UPDATE principals SET runtime_host='machine1' WHERE id=?", l.agents[k].id); err != nil {
			t.Fatal(err)
		}
	}
	d := stepSpec("D")
	d.Stage = 2
	l.start(stepSpec("A"), stepSpec("B"), stepSpec("C"), d)
	l.want("A:queued B:queued C:waiting D:waiting")
	if l.current().step("C").Reason != "host" || l.current().step("D").Reason != "stage" {
		t.Fatal("missing waiting reasons")
	}
	for n := 0; n < 2; n++ {
		r := l.current()
		r.step("A").Due = now() - time.Minute.Milliseconds()
		_, err := l.s.db.W.Exec("UPDATE swarm_runs SET plan=?,next_check=1 WHERE id=?", mustJSON(r), r.ID)
		if err != nil {
			t.Fatal(err)
		}
		l.s.fireSwarms()
	}
	l.s.fireSwarms()
	if l.notifications("A", "check") != 1 || l.notifications("A", "attention") != 1 || l.notifications("C", "check") != 0 {
		t.Fatal("check deduplication")
	}
	l.finish("A")
	l.want("A:done B:queued C:queued D:waiting")
	l.finish("B")
	l.finish("C")
	l.want("A:done B:done C:done D:queued")
	l.control("cancel", "")
	if l.current().State != "cancelled" {
		t.Fatal("not cancelled")
	}
}

func TestSwarmJobAndChanges(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	l.start(stepSpec("A"), stepSpec("B", "A"), stepSpec("C"))
	a := l.agents["A"]
	rt := &client{e: l.env, hc: a.hc, token: commanderRun(t, l.env, a, l.ws), id: a.id}
	task := l.current().step("A").Task
	body := obj{"swarmTask": task, "groupId": l.ws, "label": "Backtest", "queued": true}
	if rt.do("POST", "/jobs", body).status != 409 {
		t.Fatal("job before acceptance")
	}
	l.patch("A", obj{"status": "doing", "progress": "18/63; 7-8 min", "checkMinutes": 8})
	due := l.current().step("A").Due
	if due-now() > 480000 || due-now() < 470000 {
		t.Fatal("check time", due)
	}
	l.patch("A", obj{"progress": "18/63; 7-8 min", "checkMinutes": 500})
	if l.current().step("A").Due != due {
		t.Fatal("duplicate extended check")
	}
	job := rt.ok("POST", "/jobs", body)
	path := "/jobs/" + job["job"].(obj)["id"].(string)
	if rt.do("POST", "/jobs", body).status != 409 {
		t.Fatal("duplicate job")
	}
	if res := l.anon().ok("POST", path+"/started", obj{"secret": job["secret"]}); res["start"] != true {
		t.Fatal(res)
	}
	if a.do("PATCH", "/tasks/"+task, obj{"deliverySeq": 123}).status != 409 {
		t.Fatal("submitted before exit")
	}
	l.anon().ok("POST", path+"/done", obj{"secret": job["secret"], "exitCode": 0, "tail": "63 rows"})
	if l.notifications("A", "job_done") != 1 {
		t.Fatal("no completion event")
	}
	l.want("A:doing B:waiting C:queued")
	l.deliver("A")
	l.patch("A", obj{"status": "done"})
	l.want("A:done B:queued C:queued")
	b := l.agents["B"]
	br := &client{e: l.env, hc: b.hc, token: commanderRun(t, l.env, b, l.ws), id: b.id}
	l.patch("B", obj{"status": "doing"})
	body["swarmTask"] = l.current().step("B").Task
	job = br.ok("POST", "/jobs", body)
	path = "/jobs/" + job["job"].(obj)["id"].(string)
	l.control("skip", "B")
	if res := l.anon().ok("POST", path+"/started", obj{"secret": job["secret"]}); res["start"] != false {
		t.Fatal("aborted queue ran", res)
	}
	l.finish("C")
	l.want("A:done B:skipped C:done")
	info := l.u.ok("GET", "/swarms/"+l.id, nil)
	if len(info["jobs"].([]any)) != 2 {
		t.Fatal("missing job history")
	}
}
func TestSwarmReviewChanges(t *testing.T) {
	l := newSwarmLab(t, "ABF")
	a := stepSpec("A")
	a.Reviewer = "GroupF"
	l.start(a, stepSpec("B", "A"))
	l.patch("A", obj{"status": "doing"})
	l.deliver("A")
	task := l.current().step("A")
	rev := obj{"scopeVersion": task.Version, "review": "reject", "note": "Include date split"}
	l.agents["F"].ok("PATCH", "/tasks/"+task.Task, rev)
	l.want("A:doing B:waiting")
	if l.notifications("A", "rework") != 1 {
		t.Fatal("no rework notification")
	}
	if l.agents["A"].do("PATCH", "/tasks/"+task.Task, obj{"deliverySeq": task.Seq}).status < 400 {
		t.Fatal("reused rejected input")
	}
	repost := l.agents["A"].send(l.ws, obj{"text": "Completed new evidence for A", "ignoreNew": true})["message"].(obj)["seq"]
	if got := l.agents["A"].do("PATCH", "/tasks/"+task.Task, obj{"deliverySeq": repost}); got.errCode() != "delivery_rejected" {
		t.Fatalf("identical submission under another message number: %d", got.status)
	}
	l.want("A:doing B:waiting")
	revised := l.agents["A"].send(l.ws, obj{"text": "Revised evidence for A with date split", "ignoreNew": true})["message"].(obj)["seq"]
	l.patch("A", obj{"deliverySeq": revised})
	old := obj{"scopeVersion": task.Version, "review": "pass"}
	if l.agents["F"].do("PATCH", "/tasks/"+task.Task, old).status != 409 {
		t.Fatal("accepted stale review")
	}
	old["scopeVersion"] = l.current().step("A").Version
	l.agents["F"].ok("PATCH", "/tasks/"+task.Task, old)
	l.want("A:done B:queued")
	l.u.ok("PATCH", "/tasks/"+task.Task, obj{"freezeReason": "check consent"})
	l.want("A:frozen B:stale")
	if res := l.u.do("POST", "/swarms", swarmRequest{Action: "retry", ID: l.id, Step: "A", Revision: l.current().Revision}); res.status != 409 {
		t.Fatal("reissued frozen step")
	}
	l.u.ok("PATCH", "/tasks/"+task.Task, obj{"freezeReason": ""})
	l.want("A:stale B:stale")
}
func TestSwarmRevokedAndDelayed(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	b := l.agents["B"]
	if _, err := l.s.db.W.Exec("UPDATE principals SET wake_batch_min=15 WHERE id=?", b.id); err != nil {
		t.Fatal(err)
	}
	l.start(stepSpec("A"), stepSpec("B"), stepSpec("C", "B"))
	if l.notifications("B", "assign") != 0 {
		t.Fatal("woke despite batching")
	}
	if b.do("PATCH", "/tasks/"+l.current().step("B").Task, obj{"status": "doing"}).status != 409 {
		t.Fatal("accepted before dispatch")
	}
	if _, err := l.s.db.W.Exec("UPDATE swarm_events SET due=1 WHERE run_id=?", l.id); err != nil {
		t.Fatal(err)
	}
	l.s.fireSwarms()
	l.s.fireSwarms()
	if l.notifications("B", "assign") != 1 {
		t.Fatal("batch recovery")
	}
	seq := l.u.ok("GET", "/swarms/"+l.id, nil)["events"].([]any)[1].(obj)["seq"]
	a := l.agents["A"]
	body := obj{"groupId": l.ws, "fromSeq": seq, "untilSeq": seq}
	if a.ok("POST", "/run-tokens", body)["commander"] != true {
		t.Fatal("missing commander")
	}
	if _, err := l.s.db.W.Exec("DELETE FROM grants WHERE agent_id=? AND user_id=?", a.id, l.lead.id); err != nil {
		t.Fatal(err)
	}
	if a.ok("POST", "/run-tokens", body)["commander"] != false {
		t.Fatal("replay gave revoked authority")
	}
	if a.do("PATCH", "/tasks/"+l.current().step("A").Task, obj{"status": "doing"}).status < 400 {
		t.Fatal("acted after grant revocation")
	}
	old := l.current()
	l.u.ok("POST", "/swarms", swarmRequest{ID: l.id, Action: "reassign", Step: "A", Worker: "GroupC", Revision: old.Revision})
	if a.do("PATCH", "/tasks/"+old.step("A").Task, obj{"status": "doing"}).status < 400 {
		t.Fatal("old worker active")
	}
	if res := l.u.do("POST", "/swarms", swarmRequest{ID: l.id, Action: "cancel", Revision: old.Revision}); res.status != 409 {
		t.Fatal("stale control")
	}
	l.control("skip", "B")
	l.want("A:queued B:skipped C:skipped")
}
func TestSwarmSnapshotAndDirection(t *testing.T) {
	l := newSwarmLab(t, "AB")
	first := l.u.send(l.src, obj{"text": "@Coordinator [Swarm] compute factors"})["message"].(obj)["seq"]
	unrelated := l.u.send(l.src, obj{"text": "Just an ordinary message"})["message"].(obj)["seq"]
	rt := commanderRun(t, l.env, l.lead, l.src)
	req := obj{"action": "start", "sourceSeq": unrelated, "goal": "private research", "steps": []swarmSpec{stepSpec("A"), stepSpec("B", "A")}}
	if _, bad := botTool(t, l.env, rt, "swarm", req); !bad {
		t.Fatal("ordinary message used as authority")
	}
	req["sourceSeq"] = first
	raw, bad := botTool(t, l.env, rt, "swarm", req)
	if bad {
		t.Fatal(raw)
	}
	var data struct{ Run swarmRun }
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	l.id = data.Run.ID
	l.patch("A", obj{"status": "doing", "progress": "private 18/63"})
	l.deliver("A")
	follow := l.u.send(l.src, obj{"text": "@Coordinator update the research only after a scope check", "ignoreNew": true})["message"].(obj)["seq"]
	if !l.s.swarmCanRead(l.s.db.R, l.current(), &actor{ID: l.u.id, Kind: "human"}) {
		t.Fatal("owner denied")
	}
	if res := l.agents["A"].do("PATCH", "/tasks/"+l.current().step("A").Task, obj{"status": "done"}); res.status != 409 {
		t.Fatal("new direction ignored")
	}
	snap := l.lead.ok("GET", fmt.Sprintf("/groups/%s/brief?seq=%.0f", l.src, follow), nil)
	if strings.Contains(mustJSON(snap), "private") || strings.Contains(mustJSON(snap), l.ws) || len(snap["swarms"].([]any)) != 1 {
		t.Fatal("bad source snapshot", snap)
	}
	l.lead.send(l.src, obj{"text": "We have reviewed the change. Only A will be delivered.", "replyTo": follow, "ignoreNew": true})
	l.control("skip", "B")
	l.patch("A", obj{"status": "done"})
	l.want("A:done B:skipped")
	if l.notifications("B", "assign") != 0 {
		t.Fatal("dropped step dispatched")
	}
}

func TestSwarmFreezeReopensAndArchives(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	l.start(stepSpec("A"), stepSpec("B", "A"), stepSpec("C"))
	for _, key := range []string{"A", "B", "C"} {
		l.finish(key)
	}
	before := l.current()
	a := before.step("A")
	path := "/tasks/" + a.Task
	if before.State != "completed" {
		t.Fatal(before.State)
	}
	if r := l.agents["A"].do("PATCH", path, obj{"freezeReason": "bypass"}); r.status < 400 {
		t.Fatal("worker froze accepted proof")
	}
	l.u.ok("PATCH", path, obj{"freezeReason": "measurement error", "scopeVersion": a.Version})
	l.want("A:frozen B:stale C:done")
	if l.current().State != "running" || l.current().step("A").Progress != "measurement error" {
		t.Fatal("frozen step not shown")
	}
	if r := l.u.do("POST", "/swarms", swarmRequest{ID: l.id, Revision: l.current().Revision, Action: "retry", Step: "A"}); r.status != 409 {
		t.Fatal("retry while frozen", r.raw)
	}
	l.u.ok("PATCH", path, obj{"freezeReason": "", "scopeVersion": l.current().step("A").Version})
	l.want("A:stale B:stale C:done")
	l.control("retry", "A")
	l.control("retry", "B")
	l.want("A:queued B:waiting C:done")
	if l.current().step("A").Task == a.Task || l.current().step("A").Attempt != 2 {
		t.Fatal("scope reused")
	}
	l.finish("A")
	l.want("A:done B:queued C:done")
	b := l.current().step("B")
	if len(b.Inputs) != 1 || b.Inputs[0].Task != l.current().step("A").Task || b.Inputs[0].Seq == a.Seq {
		t.Fatal("old input reused")
	}
	rows := l.u.ok("GET", "/groups/"+l.ws+"/tasks?status=open", nil)["tasks"].([]any)
	if len(rows) != 1 || rows[0].(obj)["swarmId"] != l.id || rows[0].(obj)["swarmStep"] != "B" || rows[0].(obj)["sourceSeq"] == nil {
		t.Fatal("live list contains archived tasks", rows)
	}
	if l.s.openTaskCount(l.s.db.R, l.ws) != 1 {
		t.Fatal("archived tasks counted")
	}
	if l.u.do("DELETE", path, nil).status < 400 || l.agents["A"].do("PATCH", path, obj{"status": "doing"}).status < 400 {
		t.Fatal("archived task was editable")
	}
	l.finish("B")
	if l.current().State != "completed" || l.notifications("", "complete") != 2 {
		t.Fatal("updated outcome not escalated")
	}
}

func TestSwarmWorkerHandoffAndDelayedAuthority(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	a := l.agents["A"]
	l.start(stepSpec("A"), stepSpec("B", "A"), stepSpec("C"))
	rt := commanderRun(t, l.env, a, l.ws)
	if _, err := l.s.db.W.Exec("UPDATE principals SET handoff_note_seq=handoff_note_seq+1 WHERE id=?", a.id); err != nil {
		t.Fatal(err)
	}
	if status, _ := mcpPost(t, l.env, rt, obj{"id": 1, "jsonrpc": "2.0", "method": "tools/list"}); status != 401 {
		t.Fatal("old listener retained scope", status)
	}
	replacement := &actor{ID: a.id, OwnerID: l.u.id, Kind: "agent", TokenKind: "run", Commander: true, RunLabel: l.ws, AuthorityVersion: l.current().Epochs[a.id] + 1}
	if err := currentActor(l.s.db.R, replacement); err != nil {
		t.Fatal(err)
	}
	if l.s.swarmCanRead(l.s.db.R, l.current(), replacement) {
		t.Fatal("replacement inherited work")
	}
	if a.do("PATCH", "/tasks/"+l.current().step("A").Task, obj{"status": "doing"}).status < 400 {
		t.Fatal("replacement accepted prior assignment")
	}
	l.finish("C")
	l.want("A:blocked B:waiting C:done")
	if l.notifications("A", "attention") != 1 {
		t.Fatal("no alert to coordinator")
	}
	l.u.ok("POST", "/swarms", swarmRequest{Action: "reassign", ID: l.id, Revision: l.current().Revision, Step: "A", Worker: "GroupC"})
	l.want("A:queued B:waiting C:done")
	if l.notifications("A", "assign") != 2 {
		t.Fatal("replacement not dispatched")
	}
}

func TestSwarmNoticeScopeAndHistory(t *testing.T) {
	l := newSwarmLab(t, "AB")
	l.start(stepSpec("A"), stepSpec("B", "A"))
	a := l.agents["A"]
	v := l.current().step("A")
	old := a.send(l.ws, obj{"text": "old version before redelivery", "ignoreNew": true})["message"].(obj)["seq"]
	l.control("retry", "A")
	l.patch("A", obj{"status": "doing"})
	if r := a.do("PATCH", "/tasks/"+v.Task, obj{"deliverySeq": old}); r.status != 409 {
		t.Fatal("delivery preceding current assignment", r.raw)
	}
	if _, err := l.s.db.W.Exec(`WITH RECURSIVE nums(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM nums WHERE i<212)
 INSERT INTO swarm_events(run_id,step,task_id,kind,sender,recipient,body,created_at)
 SELECT ?,'A',?,'post',?,'','comment '||i,? FROM nums`, l.id, v.Task, a.id, now()); err != nil {
		t.Fatal(err)
	}
	view := l.u.ok("GET", "/swarms/"+l.id, nil)
	events := view["events"].([]any)
	if len(events) != 200 || view["more"] != true || len(view["notices"].([]any)) != 1 {
		t.Fatal("missing open notices or invalid pagination")
	}
	before := events[0].(obj)["id"]
	page := l.u.ok("GET", fmt.Sprintf("/swarms/%s?before=%.0f", l.id, before), nil)
	if page["more"] != false || len(page["events"].([]any))+200 != int(view["total"].(float64)) {
		t.Fatal("dropped board events")
	}
	l.deliver("A")
	l.patch("A", obj{"status": "done"})
	if l.notifications("B", "assign") != 1 {
		t.Fatal("unexpected dispatch")
	}
}

func TestSwarmHandoffWaitsForRunningJob(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	l.start(stepSpec("A"), stepSpec("B", "A"))
	l.patch("A", obj{"status": "doing"})
	before := l.current()
	v := before.step("A")
	a := l.agents["A"]
	// A running command uses its original token for registration only.
	l.u.send(l.ws, obj{"text": "@GroupA check your job", "ignoreNew": true})
	rt := &client{e: l.env, hc: a.hc, token: commanderRun(t, l.env, a, l.ws), id: a.id}
	j := rt.ok("POST", "/jobs", obj{"swarmTask": v.Task, "groupId": l.ws, "label": "old process"})
	l.u.ok("POST", "/swarms", swarmRequest{ID: l.id, Action: "reassign", Step: "A", Worker: "GroupC", Revision: l.current().Revision})
	l.want("A:waiting B:waiting")
	if v := l.current().step("A"); v.Reason != "prior_job" || v.Task != "" {
		t.Fatal("issued while old job still running", v)
	}
	l.anon().ok("POST", "/jobs/"+j["job"].(obj)["id"].(string)+"/done", obj{"secret": j["secret"], "exitCode": 0})
	l.want("A:queued B:waiting")
	if l.notifications("A", "assign") != 2 || l.current().step("A").Task == v.Task || l.current().step("A").Worker != l.agents["C"].id {
		t.Fatal("replacement not released")
	}
	view := l.u.ok("GET", "/swarms/"+l.id, nil)
	for _, e := range view["events"].([]any) {
		if item := e.(obj); item["kind"] == "job_done" && item["dispatch"] == "sent" {
			t.Fatal("old result delivered as command")
		}
	}
}

func TestSwarmExplicitApprovalAndIndependentReview(t *testing.T) {
	for name, answer := range map[string]obj{"comment": {"text": "approved"}, "declined": {"option": 1}, "approved": {"option": 0}} {
		t.Run(name, func(t *testing.T) {
			l := newSwarmLab(t, "ABC")
			v := stepSpec("A")
			v.Risk = "high"
			v.Reviewer = "GroupC"
			l.start(v, stepSpec("B", "A"))
			l.patch("A", obj{"status": "doing"})
			l.deliver("A")
			l.want("A:ready_review B:waiting")
			s := l.current().step("A")
			var decision string
			if err := l.s.db.R.QueryRow("SELECT id FROM decisions WHERE task_id=? AND task_approval='pending'", s.Task).Scan(&decision); err != nil || s.Reason != "approval_pending" {
				t.Fatal("no approval card", err, s.Reason)
			}
			l.u.ok("POST", "/decisions/"+decision+"/answer", answer)
			if name != "approved" {
				l.want("A:ready_review B:waiting")
				if l.current().step("A").Reason != "approval_"+name || l.notifications("A", "review") != 0 || l.notifications("A", "attention") != 1 {
					t.Fatal("denial or comment misread", l.current().step("A"))
				}
				if l.agents["C"].do("PATCH", "/tasks/"+s.Task, obj{"review": "pass", "scopeVersion": s.Version}).status < 400 {
					t.Fatal("review replaced approval")
				}
				return
			}
			l.want("A:review B:waiting")
			l.agents["C"].ok("PATCH", "/tasks/"+s.Task, obj{"review": "pass", "scopeVersion": s.Version, "note": "scope and evidence checked"})
			l.want("A:done B:queued")
		})
	}
}

func TestSwarmChangeReviewerRequiresNewSubmission(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	v := stepSpec("A")
	v.Reviewer = "GroupB"
	l.start(v)
	l.patch("A", obj{"status": "doing"})
	l.deliver("A")
	old := l.current().step("A")
	l.u.ok("POST", "/swarms", swarmRequest{Action: "reassign", ID: l.id, Revision: l.current().Revision, Step: "A", Reviewer: "GroupC"})
	l.want("A:queued")
	if l.agents["B"].do("PATCH", "/tasks/"+old.Task, obj{"review": "pass", "scopeVersion": old.Version}).status < 400 {
		t.Fatal("prior reviewer can still approve")
	}
	l.patch("A", obj{"status": "doing"})
	l.deliver("A")
	fresh := l.current().step("A")
	if old.Task == fresh.Task || fresh.Seq <= old.Seq || fresh.Reviewer != l.agents["C"].id {
		t.Fatal("reused old review")
	}
	l.agents["C"].ok("PATCH", "/tasks/"+fresh.Task, obj{"review": "pass", "scopeVersion": fresh.Version})
	l.want("A:done")
}

func TestSwarmRequestDoesNotWakeOtherAgents(t *testing.T) {
	l := newSwarmLab(t, "AB")
	path := "/groups/" + l.ws + "/messages"
	for _, text := range []string{"[Swarm] @Coordinator and @GroupA", "[Visualize] [Swarm] @Coordinator also @GroupB", "[Swarm] @Coordinator @all"} {
		if r := l.u.do("POST", path, obj{"text": text, "mentions": []string{l.lead.id}, "ignoreNew": true}); r.status != 400 {
			t.Fatal(text, r.status)
		}
	}
	l.u.ok("POST", path, obj{"text": "[Swarm] @Coordinator assign A and B", "mentions": []string{l.lead.id}, "ignoreNew": true})
	l.u.ok("POST", path, obj{"text": "@Coordinator and @GroupA ordinary group chat", "mentions": []string{l.lead.id}, "ignoreNew": true})
}

func TestSwarmHistoryReleasesReadConnectionBeforeCheckingAuthority(t *testing.T) {
	l := newSwarmLab(t, "A")
	l.start(stepSpec("A"))
	// Model the last available reader when several listeners reconnect.
	l.s.db.R.SetMaxOpenConns(1)
	reader := &actor{ID: l.agents["A"].id, Kind: "agent", TokenKind: "agent"}
	done := make(chan error, 1)
	go func() {
		msgs, err := l.s.fetchMessages(l.s.db.R, reader, l.ws, "1=1")
		if err == nil {
			for _, m := range msgs {
				if meta, _ := m["meta"].(obj); meta["type"] == "swarm" && meta["commander"] == true && meta["agentId"] == reader.ID {
					done <- nil
					return
				}
			}
			err = fmt.Errorf("active assignment missing from history")
		}
		done <- err
	}()
	select {
	case err := <-done:
		l.s.db.R.SetMaxOpenConns(4)
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		l.s.db.R.SetMaxOpenConns(4)
		// Returning another connection unblocks the queued waiter on a
		// regression. Never wait for an unbounded cleanup in the test.
		_ = l.s.db.R.Ping()
		t.Fatal("fetching a Swarm notice exhausted the read pool")
	}
}
