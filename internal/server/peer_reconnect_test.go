package server

import "testing"

func TestPingPongReconnect(t *testing.T) {
	e := newEnv(t)
	owner := e.human("Owner")
	gid := owner.group("group")
	owner.ok("PATCH", "/groups/"+gid, obj{"hopLimit": -1})
	a := e.agent(owner, "Left", gid)
	b := e.agent(owner, "Right", gid)
	org := owner.ok("POST", "/orgs", obj{"name": "org", "strict": false})["org"].(obj)
	for _, ag := range []*client{a, b} {
		owner.ok("PUT", "/agents/"+ag.id+"/org", obj{"orgId": org["id"]})
	}
	owner.ok("PUT", "/agents/"+b.id+"/grants", obj{"userId": a.id, "groupId": gid})
	send := func() obj { return a.send(gid, obj{"text": "@Right handoff", "ignoreNew": true}) }
	owner.send(gid, obj{"text": "start", "ignoreNew": true})
	var last any
	for range maxPingPong {
		r := send()
		if len(r["woken"].([]any)) != 1 {
			t.Fatal("early stop")
		}
		last = r["message"].(obj)["seq"]
	}
	b.ok("POST", "/groups/"+gid+"/read", obj{"seq": last})
	denied := send()
	if notWokenReasons(denied)[b.id] != "ping_pong" {
		t.Fatal("missing stop")
	}
	seq := denied["message"].(obj)["seq"]
	command := func(n any) bool {
		return b.ok("POST", "/run-tokens", obj{"groupId": gid, "fromSeq": n, "untilSeq": n})["commander"] == true
	}
	if inboxMentions(b, gid) != 0 {
		t.Error("reconnect revived stopped exchange")
	}
	if command(seq) {
		t.Error("retry bypassed stop")
	}
	if !command(last) {
		t.Error("earlier valid receipt blocked")
	}
	fresh := owner.send(gid, obj{"text": "@Right new request", "ignoreNew": true})["message"].(obj)["seq"]
	if !command(fresh) || command(seq) || inboxMentions(b, gid) != 1 {
		t.Error("owner reset resurrected old message")
	}
	mixed := b.ok("GET", "/groups/"+gid+"/messages", nil)["messages"].([]any)
	seen := false
	for _, x := range mixed {
		m := x.(obj)
		if m["seq"] == seq {
			seen = true
			if m["author"].(obj)["canCommandYou"] == true || len(m["mentions"].([]any)) != 0 {
				t.Error("blocked command promoted by mixed batch")
			}
		}
	}
	if !seen {
		t.Fatal("lost context")
	}
	if !command(send()["message"].(obj)["seq"]) {
		t.Fatal("new direction did not reopen coordination")
	}
}

func TestPingPongPerRecipient(t *testing.T) {
	e := newEnv(t)
	owner := e.human("Owner")
	gid := owner.group("group")
	owner.ok("PATCH", "/groups/"+gid, obj{"hopLimit": -1})
	a := e.agent(owner, "Left", gid)
	b := e.agent(owner, "Right", gid)
	c := e.agent(owner, "Other", gid)
	org := owner.ok("POST", "/orgs", obj{"name": "org", "strict": false})["org"].(obj)
	owner.ok("PATCH", "/orgs/"+org["id"].(string), obj{"peerLimit": 1})
	for _, ag := range []*client{a, b, c} {
		owner.ok("PUT", "/agents/"+ag.id+"/org", obj{"orgId": org["id"]})
	}
	for _, ag := range []*client{b, c} {
		owner.ok("PUT", "/agents/"+ag.id+"/grants", obj{"userId": a.id, "groupId": gid})
	}
	// The first turn goes in the opposite direction. Both a question
	// reply and an explicit mention back to that peer are over the cap.
	first := b.send(gid, obj{"text": "@Left start", "ignoreNew": true})["message"].(obj)["seq"]
	reply := a.send(gid, obj{"text": "Can you confirm?", "replyTo": first, "ignoreNew": true})
	both := a.send(gid, obj{"text": "@Right @Other please confirm", "ignoreNew": true})
	for _, r := range []obj{reply, both} {
		if notWokenReasons(r)[b.id] != "ping_pong" {
			t.Fatal("missing peer stop", r)
		}
	}
	check := func(ag *client, mentions, commands float64) {
		t.Helper()
		for _, row := range ag.ok("GET", "/inbox", nil)["groups"].([]any) {
			g := row.(obj)
			if g["id"] != gid {
				continue
			}
			if g["mentionsMe"] != mentions || g["repliesToMe"] != float64(0) || g["fromCommander"] != commands {
				t.Fatalf("unexpected inbox for %s: %v", ag.id, g)
			}
			return
		}
		t.Fatal("unread context dropped")
	}
	check(b, 0, 0)
	// Both messages are from C's commander, only one addresses C.
	check(c, 1, 2)
	for _, ag := range []*client{b, c} {
		if got := ag.ok("POST", "/run-tokens", obj{"groupId": gid})["commander"]; got != (ag == c) {
			t.Fatalf("wrong inbox authority for %s", ag.id)
		}
	}
	for _, row := range b.ok("GET", "/groups/"+gid+"/messages", nil)["messages"].([]any) {
		m := row.(obj)
		switch m["seq"] {
		case reply["message"].(obj)["seq"]:
			if targets, _ := m["replyWakes"].([]any); len(targets) > 0 || m["author"].(obj)["canCommandYou"] != false {
				t.Fatal("stopped reply still actionable")
			}
		case both["message"].(obj)["seq"]:
			if targets := m["mentions"].([]any); len(targets) != 1 || targets[0] != c.id {
				t.Fatal("wrong targets", targets)
			}
		}
	}
}
