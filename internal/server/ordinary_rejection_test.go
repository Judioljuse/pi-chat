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
