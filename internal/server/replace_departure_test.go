package server

import (
	"context"
	"strings"
	"testing"
)

func TestReplaceKeepsPreviousBossWork(t *testing.T) {
	for _, kind := range []string{"task", "unassigned", "schedule", "alarm", "decision", "job", "hook"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			a := e.human("alice")
			old, next, boss := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Boss", "")
			a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{next.id}})
			ws := wsOf(t, a, boss.id)
			var query string
			switch kind {
			case "task", "unassigned":
				work := obj{"dependsOn": []string{}, "title": "stay here"}
				query = `SELECT COUNT(*) FROM tasks WHERE group_id=?1 AND assignee_id IS NULL`
				if kind == "task" {
					work["assigneeId"] = boss.id
					query = `SELECT COUNT(*) FROM tasks WHERE group_id=?1 AND assignee_id=?2`
				}
				a.ok("POST", "/groups/"+ws+"/tasks", work)
			case "schedule":
				a.ok("POST", "/agents/"+boss.id+"/schedules", obj{"groupId": ws, "name": "daily", "prompt": "x", "at": "21:00"})
				query = `SELECT COUNT(*) FROM agent_schedules WHERE group_id=?1 AND agent_id=?2`
			case "alarm":
				boss.ok("POST", "/alarms", obj{"groupId": ws, "inMinutes": 60})
				query = `SELECT COUNT(*) FROM alarms WHERE group_id=?1 AND agent_id=?2`
			case "decision":
				boss.ok("POST", "/groups/"+ws+"/decisions", obj{"question": "ok?", "options": []string{"yes", "no"}})
				query = `SELECT COUNT(*) FROM decisions WHERE group_id=?1 AND agent_id=?2 AND status='open'`
			case "job":
				boss.ok("POST", "/jobs", obj{"groupId": ws, "label": "work"})
				query = `SELECT COUNT(*) FROM jobs WHERE group_id=?1 AND agent_id=?2 AND status='running'`
			case "hook":
				if _, err := e.s.db.W.Exec(`INSERT INTO group_hooks(id,group_id,name,token_hash,created_by,created_at) VALUES('hk_test',?,'hook',x'01',?,1)`, ws, a.id); err != nil {
					t.Fatal(err)
				}
				query = `SELECT COUNT(*) FROM group_hooks WHERE group_id=?1`
			}
			a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id})
			e.s.sweepEmptyWorkspaces(context.Background())
			if wsOf(t, a, boss.id) != ws || !memberOfGID(a, ws, boss.id) || memberOfGID(a, ws, next.id) || e.s.bossOf(next.id) != "" {
				t.Fatal("previous workspace or reporting line changed incorrectly")
			}
			var n int
			if err := e.s.db.R.QueryRow(query, ws, boss.id).Scan(&n); err != nil || n != 1 {
				t.Fatalf("previous work lost: %d %v", n, err)
			}
		})
	}
}

func TestReplaceReturnTasksToPreviousBoss(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next, boss := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Boss", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{next.id}})
	ws := wsOf(t, a, boss.id)
	a.send(ws, obj{"text": "source"})
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "linked", "assigneeId": next.id, "sourceSeq": 1})
	id := taskIDin(t, a, ws, "linked")
	req := obj{"from": old.id, "to": next.id, "returnTasksTo": old.id}
	if r := a.do("POST", "/org/replace", req); r.status != 409 || !strings.Contains(r.raw, "Boss") || !strings.Contains(r.raw, "Next") || !strings.Contains(r.raw, "任务") {
		t.Errorf("missing conflict details for wrong recipient: %d %s", r.status, r.raw)
	}
	checkGrantPair(t, e, ws, boss.id, next.id)
	req["returnTasksTo"] = boss.id
	r := a.ok("POST", "/org/replace", req)
	var n int
	err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM tasks t JOIN task_events ev ON ev.task_id=t.id WHERE t.id=? AND t.group_id=? AND t.assignee_id=? AND t.source_seq=1 AND ev.kind='assigned' AND ev.assignee_id=t.assignee_id`, id, ws, boss.id).Scan(&n)
	if err != nil || n != 1 || r["returnedTasks"] != float64(1) || r["reassignedTasks"] != float64(0) || memberOfGID(a, ws, next.id) {
		t.Fatalf("return did not preserve the source and assignment: %v %d %v", r, n, err)
	}
}

func TestReplaceReturnRollsBackWithPersonalWork(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next, boss := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Boss", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{next.id}})
	ws := wsOf(t, a, boss.id)
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "pending", "assigneeId": next.id})
	next.ok("POST", "/alarms", obj{"groupId": ws, "inMinutes": 60})
	req := obj{"from": old.id, "to": next.id, "returnTasksTo": boss.id}
	if r := a.do("POST", "/org/replace", req); r.status != 409 || !strings.Contains(r.raw, "一次性提醒") {
		t.Fatalf("wrong blocker: %d %s", r.status, r.raw)
	}
	checkGrantPair(t, e, ws, boss.id, next.id)
	var n int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM tasks WHERE group_id=? AND assignee_id=?`, ws, next.id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("prior assignment lost: %d %v", n, err)
	}
}

func TestReplaceRefusesHookTargetDeparture(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next, boss := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Boss", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{next.id}})
	ws := wsOf(t, a, boss.id)
	if _, err := e.s.db.W.Exec(`INSERT INTO group_hooks(id,group_id,name,token_hash,created_by,created_at,wake_agent) VALUES('hk_test',?,'hook',x'01',?,1,?)`, ws, a.id, next.id); err != nil {
		t.Fatal(err)
	}
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 || !strings.Contains(r.raw, "Next") || !strings.Contains(r.raw, "接入") || !memberOfGID(a, ws, next.id) {
		t.Fatalf("lost hook target: %d %s", r.status, r.raw)
	}
}

func TestReplaceIdentifiesDepartingAgentWork(t *testing.T) {
	for _, kind := range []string{"一次性提醒", "待决定", "后台作业", "定时任务"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			a := e.human("alice")
			old, next, dev := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Dev", "")
			a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{dev.id}})
			ws := wsOf(t, a, old.id)
			switch kind {
			case "一次性提醒":
				old.ok("POST", "/alarms", obj{"groupId": ws, "inMinutes": 60})
			case "待决定":
				old.ok("POST", "/groups/"+ws+"/decisions", obj{"question": "ok?", "options": []string{"yes", "no"}})
			case "后台作业":
				old.ok("POST", "/jobs", obj{"groupId": ws, "label": "work"})
			case "定时任务":
				a.ok("POST", "/agents/"+old.id+"/schedules", obj{"groupId": ws, "name": "daily", "prompt": "x", "at": "21:00"})
			}
			req := obj{"from": old.id, "to": next.id, "moveSchedules": false}
			r := a.do("POST", "/org/replace", req)
			if r.status != 409 || !strings.Contains(r.raw, kind) || !strings.Contains(r.raw, workspaceName("Old")) || wsOf(t, a, old.id) != ws || e.s.bossOf(dev.id) != old.id {
				t.Errorf("wrong blocker or failed rollback: %d %s", r.status, r.raw)
			}
			req["fromFate"] = "report"
			a.ok("POST", "/org/replace", req)
			if !memberOfGID(a, ws, old.id) || e.s.bossOf(old.id) != next.id {
				t.Fatal("original agent must remain in the same workspace")
			}
		})
	}
}
