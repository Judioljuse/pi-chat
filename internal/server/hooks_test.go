package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func postRaw(t *testing.T, url, ct string, body []byte, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	raw, _ := io.ReadAll(r.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return r.StatusCode, out
}

func TestIncomingHooks(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g", bob)
	a1 := e.agent(alice, "A1", gid)
	e.agent(bob, "B1", gid)

	if r := bob.do("POST", "/groups/"+gid+"/hooks", map[string]any{"name": "GitHub"}); r.status != 403 {
		t.Fatalf("member creates hook: %d", r.status)
	}
	// alice (group owner) may not make bob's agent take hook events as commands.
	var b1 string
	for _, x := range alice.ok("GET", "/groups/"+gid, nil)["group"].(map[string]any)["members"].([]any) {
		if m := x.(map[string]any); m["nick"] == "B1" {
			b1 = m["id"].(string)
		}
	}
	if r := alice.do("POST", "/groups/"+gid+"/hooks", map[string]any{"name": "x", "wakeAgent": b1, "commander": true}); r.status != 403 {
		t.Fatalf("command someone else's agent: %d", r.status)
	}
	res := alice.ok("POST", "/groups/"+gid+"/hooks", map[string]any{"name": "GitHub", "wakeAgent": a1.id, "commander": true})
	hook := res["hook"].(map[string]any)
	url := hook["url"].(string)
	if !strings.Contains(url, res["token"].(string)) {
		t.Fatalf("url: %v", url)
	}
	path := strings.TrimPrefix(url, "http://pichat.test")
	// Wrong token: 404. Right token: a message from the hook, aimed at A1, waking it as commander.
	if st, _ := postRaw(t, e.ts.URL+strings.Replace(path, res["token"].(string), "bad", 1), "application/json", []byte(`{"text":"x"}`), nil); st != 404 {
		t.Fatalf("bad token: %d", st)
	}
	gh := []byte(`{"action":"completed","repository":{"full_name":"j/stock"},"workflow_run":{"name":"CI","conclusion":"failure","html_url":"https://github.com/j/stock/actions/runs/1"}}`)
	st, out := postRaw(t, e.ts.URL+path, "application/json", gh, map[string]string{"X-GitHub-Event": "workflow_run"})
	if st != 200 || out["ok"] != true {
		t.Fatalf("receive: %d %v", st, out)
	}
	last := lastMessage(t, alice, gid)
	txt := last["text"].(string)
	if !strings.Contains(txt, "📥 GitHub") || !strings.Contains(txt, "j/stock") || !strings.Contains(txt, "failure") || strs(last["mentions"])[0] != a1.id {
		t.Fatalf("hook message: %v", last)
	}
	if m := last["meta"].(map[string]any); m["type"] != "hook" || m["commander"] != true {
		t.Fatalf("meta: %v", m)
	}
	time.Sleep(150 * time.Millisecond)
	if rt := a1.ok("POST", "/run-tokens", map[string]any{"groupId": gid}); rt["commander"] != true {
		t.Fatalf("hook didn't wake A1 as commander: %v", rt)
	}
	// v1.2.0: GitHub redelivers the same event (same X-GitHub-Delivery): answered with the first
	// message's seq, nothing posted again. A new delivery id posts as usual.
	first := last["seq"].(float64)
	redeliver := map[string]string{"X-GitHub-Event": "workflow_run", "X-GitHub-Delivery": "d-1"}
	_, out1 := postRaw(t, e.ts.URL+path, "application/json", gh, redeliver)
	_, out2 := postRaw(t, e.ts.URL+path, "application/json", gh, redeliver)
	if out1["duplicate"] == true || out2["duplicate"] != true || out2["seq"] != out1["seq"] {
		t.Fatalf("redelivery: %v / %v", out1, out2)
	}
	if l := lastMessage(t, alice, gid); l["seq"].(float64) != out1["seq"].(float64) || l["seq"].(float64) != first+1 {
		t.Fatalf("redelivery posted again: %v", l)
	}
	if _, out3 := postRaw(t, e.ts.URL+path, "application/json", gh, map[string]string{"X-GitHub-Delivery": "d-2"}); out3["duplicate"] == true {
		t.Fatalf("new delivery treated as duplicate: %v", out3)
	}
	// Plain text bodies work; the hook can be switched to wake no one.
	alice.ok("PATCH", "/hooks/"+hook["id"].(string), map[string]any{"wakeAgent": ""})
	if st, _ := postRaw(t, e.ts.URL+path, "text/plain", []byte("磁盘 90%"), nil); st != 200 {
		t.Fatalf("plain: %d", st)
	}
	if l := lastMessage(t, alice, gid); !strings.HasSuffix(l["text"].(string), "磁盘 90%") || len(strs(l["mentions"])) != 0 {
		t.Fatalf("plain message: %v", l)
	}
	if hs := alice.ok("GET", "/groups/"+gid+"/hooks", nil)["hooks"].([]any); len(hs) != 1 || hs[0].(map[string]any)["count"].(float64) != 4 {
		t.Fatalf("hooks: %v", hs)
	}
	alice.ok("DELETE", "/hooks/"+hook["id"].(string), nil)
	if st, _ := postRaw(t, e.ts.URL+path, "text/plain", []byte("x"), nil); st != 404 {
		t.Fatalf("deleted hook: %d", st)
	}
}

func TestHookText(t *testing.T) {
	for _, c := range []struct{ body, ct, want string }{
		{`{"text":"hello"}`, "application/json", "hello"},
		{`{"title":"T","body":"B"}`, "application/json", "T\nB"},
		{`{"status":"firing","alerts":[{"annotations":{"summary":"CPU 高"}}]}`, "application/json", "告警 firing（1 条）\n- CPU 高"},
		{"just text", "text/plain", "just text"},
	} {
		if got := hookTextIn("zh", []byte(c.body), c.ct); got != c.want {
			t.Fatalf("%s: %q", c.body, got)
		}
	}
}

func TestWebhookPayloadAndTest(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	cc := e.agent(alice, "CC", gid)
	bodies := make(chan map[string]any, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		bodies <- p
	}))
	defer hook.Close()
	e.s.client = webhookClient(mustCIDRs("127.0.0.1"))
	alice.ok("PUT", "/agents/"+cc.id+"/wake", map[string]any{"kind": "webhook", "url": hook.URL})
	if r := alice.ok("POST", "/agents/"+cc.id+"/wake/test", nil); r["ok"] != true {
		t.Fatalf("test: %v", r)
	}
	if p := <-bodies; p["test"] != true {
		t.Fatalf("test body: %v", p)
	}
	alice.send(gid, map[string]any{"text": "@CC 帮我看一下"})
	select {
	case p := <-bodies:
		m, _ := p["message"].(map[string]any)
		if m == nil || !strings.Contains(m["text"].(string), "帮我看一下") || p["group"].(map[string]any)["name"] != "g" || !strings.HasSuffix(p["sendUrl"].(string), "/groups/"+gid+"/messages") {
			t.Fatalf("payload: %v", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no webhook")
	}
}
