package server

import "testing"

func TestOrdinaryRejectionRetiresDelivery(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("team")
	dev := e.agent(owner, "Dev", g)
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title": "write report", "status": "doing", "risk": "low",
		"assigneeId": dev.id, "dependsOn": []string{},
	}))
	if task["independentReview"] != false {
		t.Fatal("expected an ordinary review")
	}
	url := "/tasks/" + task["id"].(string)
	submit := func(text string) any {
		seq := dev.send(g, obj{"text": text, "ignoreNew": true})["message"].(obj)["seq"]
		dev.ok("PATCH", url, obj{"deliverySeq": seq})
		return seq
	}
	first := submit("First report before revision")
	task = taskOf(owner.ok("PATCH", url, obj{"review": "reject", "note": "add a test"}))
	if task["status"] != "doing" {
		t.Fatalf("unexpected status %v", task["status"])
	}
	if task["deliverySeq"] != float64(0) || task["deliveredBy"] != "" {
		t.Error("rejected report is still marked as the current delivery")
	}
	if got := dev.do("PATCH", url, obj{"deliverySeq": first}); got.status != 409 || got.errCode() != "delivery_rejected" {
		t.Errorf("same report reused after rejection: got HTTP %d, code %q", got.status, got.errCode())
	}
	second := submit("Revised report with tests")
	task = taskOf(owner.ok("PATCH", url, obj{"review": "pass"}))
	if second == first || task["deliverySeq"] != second || task["status"] != "done" {
		t.Fatal("failed to accept a revised delivery")
	}
}

func TestOrdinaryRejectionCannotReplaceDelivery(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("team")
	dev := e.agent(owner, "Dev", g)
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title": "draft", "assigneeId": dev.id, "dependsOn": []string{},
	}))
	url := "/tasks/" + task["id"].(string)
	first := dev.send(g, obj{"text": "Earlier draft", "ignoreNew": true})["message"].(obj)["seq"]
	current := dev.send(g, obj{"text": "Current report", "ignoreNew": true})["message"].(obj)["seq"]
	dev.ok("PATCH", url, obj{"deliverySeq": current})
	if got := owner.do("PATCH", url, obj{"review": "reject", "deliverySeq": first}); got.status != 409 {
		t.Errorf("replaced the current report during rejection: HTTP %d", got.status)
	}
	row, err := e.s.loadTask(e.s.db.R, task["id"].(string))
	if err != nil || row.DeliverySeq != int64(current.(float64)) || row.DeliveredBy != dev.id || row.Rounds != 0 {
		t.Fatal("a conflicting review changed the task")
	}
}

func TestRejectedDeliveryNeedsNewEvidence(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("team")
	dev := e.agent(owner, "Dev", g)
	for _, independent := range []bool{false, true} {
		task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
			"title": "draft", "assigneeId": dev.id, "dependsOn": []string{}, "independentReview": independent,
		}))
		path := "/tasks/" + task["id"].(string)
		post := func(body string) any {
			return dev.send(g, obj{"text": body, "ignoreNew": true})["message"].(obj)["seq"]
		}
		const report = "Report with 2 cases"
		dev.ok("PATCH", path, obj{"deliverySeq": post(report)})
		owner.ok("PATCH", path, obj{"review": "reject", "note": "add the missing case"})
		for _, change := range []obj{
			{"review": "reject"}, {"review": "pass"}, {"status": "done"},
			{"deliverySeq": post("  " + report + "\n")},
		} {
			if got := owner.do("PATCH", path, change); got.status != 409 {
				t.Errorf("independent=%v accepted %v without a revision, status=%d", independent, change, got.status)
			}
		}
		current, err := e.s.loadTask(e.s.db.R, task["id"].(string))
		if err != nil || current.Status != "doing" || current.Rounds != 1 || current.DeliverySeq != 0 {
			t.Fatalf("stale operations changed review state: %+v, %v", current, err)
		}
		dev.ok("PATCH", path, obj{"deliverySeq": post("Report with 3 cases")})
		owner.ok("PATCH", path, obj{"review": "pass"})
	}
}

func TestRejectedDeliveryComparesFileContents(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	qa := e.human("reviewer")
	g := owner.group("reports", qa)
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title": "draft", "assigneeId": owner.id, "dependsOn": []string{},
	}))
	path := "/tasks/" + task["id"].(string)
	post := func(name, data string, reverse bool) any {
		files := []string{uploadAs(t, owner, "info.txt", []byte("about")), uploadAs(t, owner, name, []byte(data))}
		if reverse {
			files[0], files[1] = files[1], files[0]
		}
		return owner.send(g, obj{"text": "Report", "files": files})["message"].(obj)["seq"]
	}
	owner.ok("PATCH", path, obj{"deliverySeq": post("v1.txt", "old", false)})
	qa.ok("PATCH", path, obj{"review": "reject", "note": "update the attachment"})
	if got := owner.do("PATCH", path, obj{"deliverySeq": post("v2.txt", "old", true)}); got.errCode() != "delivery_rejected" {
		t.Errorf("renaming files or changing their order must not make a new delivery: %v", got.status)
	}
	owner.ok("PATCH", path, obj{"deliverySeq": post("v1.txt", "new", false)})
	qa.ok("PATCH", path, obj{"review": "pass"})
}
