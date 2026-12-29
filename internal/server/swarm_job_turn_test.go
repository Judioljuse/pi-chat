package server

import "testing"

// Exercise the listener's registration using only the metadata the agent reads.
func TestSwarmJobResultTurn(t *testing.T) {
	for _, status := range []string{"done", "failed", "lost", "paused"} {
		t.Run(status, func(t *testing.T) {
			l := newSwarmLab(t, "A")
			l.start(stepSpec("A"))
			a := l.agents["A"]
			rt := &client{e: l.env, hc: a.hc, token: commanderRun(t, l.env, a, l.ws), id: a.id}
			l.patch("A", obj{"status": "doing"})
			j := rt.ok("POST", "/jobs", obj{"groupId": l.ws, "swarmTask": l.current().step("A").Task, "label": "probe", "queued": true})
			id := j["job"].(obj)["id"].(string)
			rtPath := "/jobs/" + id
			if l.anon().ok("POST", rtPath+"/started", obj{"secret": j["secret"]})["start"] != true {
				t.Fatal("job not started")
			}
			if status == "paused" {
				l.control("pause", "")
			}
			if status == "lost" {
				if _, err := l.s.db.W.Exec(`UPDATE jobs SET started_at=0 WHERE id=?`, id); err != nil {
					t.Fatal(err)
				}
				l.s.expireJobs()
			} else {
				code := 0
				if status == "failed" {
					code = 1
				}
				l.anon().ok("POST", rtPath+"/done", obj{"secret": j["secret"], "exitCode": code})
			}
			messages := a.ok("GET", "/groups/"+l.ws+"/messages", nil)["messages"].([]any)
			for _, item := range messages {
				meta, _ := item.(obj)["meta"].(obj)
				if meta["jobId"] != id || meta["type"] != "swarm" {
					continue
				}
				if status == "paused" {
					if meta["inactive"] != true || meta["commander"] == true || meta["eventId"] != nil {
						t.Fatal("paused job has a live wake", meta)
					}
					return
				}
				if meta["protocol"] != float64(swarmProtocol) || meta["commander"] != true || meta["action"] != "job_"+status {
					t.Fatal("invalid wake", meta)
				}
				req := obj{"op": "turn", "executionId": "job-result-0001"}
				if event, ok := meta["eventId"]; ok {
					req["eventId"] = event
				}
				res := a.do("POST", execPath, req)
				if res.status != 200 || res.body["allow"] != true {
					t.Fatalf("protocol=%v eventId=%v turn=%d %s", meta["protocol"], meta["eventId"], res.status, res.raw)
				}
				req["executionId"] = "job-result-0002"
				if out := a.ok("POST", execPath, req); out["allow"] != false || out["reason"] != "handled" {
					t.Fatal("duplicate turn", out)
				}
				return
			}
			t.Fatal("missing job result")
		})
	}
}
