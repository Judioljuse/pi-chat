package server

import "testing"

// v1.2.5: the owner hears about an agent that keeps failing and about a gateway outage hitting
// several agents, once each, in their DM with the agent; and again when the agent recovers.
func TestFailureAlerts(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	a1 := e.agent(alice, "A1", gid)
	a2 := e.agent(alice, "A2", gid)
	fail := map[string]any{"groupId": gid, "ok": false, "detail": "claude full 3s 失败：模型服务暂时不可用（网关返回 5xx），稍后会自动重试；API Error: 503 No available accounts"}

	for i := 0; i < 2; i++ {
		a1.ok("POST", "/runs", fail)
	}
	dm1, err := e.s.ensureOwnerDM(a1.id)
	if err != nil {
		t.Fatal(err)
	}
	if n := countSystem(t, alice, dm1, "连续 3 次"); n != 0 {
		t.Fatalf("alert after 2 failures: %d", n)
	}
	// A requeue in between (terminal busy) is not a failure and doesn't break or extend the streak.
	a1.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": false, "detail": "主会话被终端进程占用，已排队，稍后重试"})
	if n := countSystem(t, alice, dm1, "连续 3 次"); n != 0 {
		t.Fatalf("a requeue counted as a failure: %d", n)
	}
	a1.ok("POST", "/runs", fail)
	a1.ok("POST", "/runs", fail) // a 4th failure doesn't alert again
	if n := countSystem(t, alice, dm1, "连续 3 次运行都失败了"); n != 1 {
		t.Fatalf("streak alerts: %d", n)
	}
	if n := countSystem(t, alice, dm1, "模型网关暂时不可用"); n < 1 {
		t.Fatalf("alert doesn't name the cause")
	}

	// A second agent hitting the same gateway error: one outage alert naming both.
	a2.ok("POST", "/runs", fail)
	dm2, _ := e.s.ensureOwnerDM(a2.id)
	if n := countSystem(t, alice, dm2, "2 个 agent 在 15 分钟内"); n != 1 {
		t.Fatalf("outage alert in a2's DM: %d", n)
	}
	a2.ok("POST", "/runs", fail)
	if n := countSystem(t, alice, dm2, "个 agent 在"); n != 1 {
		t.Fatalf("outage alert repeated: %d", n)
	}

	// Recovery after an alert is reported once; a plain success without an alert says nothing.
	a1.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "ok"})
	a1.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "ok"})
	if n := countSystem(t, alice, dm1, "恢复正常"); n != 1 {
		t.Fatalf("recovery notes: %d", n)
	}
	a2.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "ok"})
	if n := countSystem(t, alice, dm2, "恢复正常"); n != 0 {
		t.Fatalf("recovery without a streak alert: %d", n)
	}
}

func TestFailKind(t *testing.T) {
	for detail, want := range map[string]string{
		"API Error: 503 No available accounts": "gateway",
		"模型服务额度不足或被限流（429）":                    "ratelimit",
		"模型网关拒绝了请求（400），换了新会话也没好":              "rejected",
		"运行超时（长任务请用 job 命令放到后台跑）":              "timeout",
		// v1.6.1: a model the gateway group does not serve is its own kind, not a gateway outage.
		"codex full 2s 失败：这个模型在当前网关的组里不可用，请 owner 换一个模型；退出码 1 Error running remote compact task: Model \"gpt-6.3-astra\" is not available for this group": "model",
		// v1.6.1 review round 3 item 3: a gateway status quoted next to the model error wins, as in
		// the listener (it retries such an error), or the alert would say "switch model" for a 5xx.
		"unexpected status 503 Service Unavailable: Model \"x\" is not available for this group": "gateway",
		"model_not_found; no available accounts":                                                 "gateway",
		"model_not_found: 429 Too Many Requests":                                                 "ratelimit",
		// A plain 429-only detail stays a rate limit too (no separate gateway wording to catch it).
		"unexpected status 429 Too Many Requests": "ratelimit",
		// A session id that happens to contain 502 is not a gateway status.
		"session 01a50233 failed: model_not_found \"x\" is not available for this group": "model",
		// 429 is a rate limit, not an outage, even beside a 5xx — the listener's failReason puts
		// TEMPORARY_5XX first, and retryDelay treats the two the same anyway.
		"model_not_found: 503 Service Unavailable; 429 Too Many Requests": "gateway",
		// Quota wording the listener also counts as temporary.
		"model_not_found: out of quota":        "ratelimit",
		"model_not_found: rate_limit_exceeded": "ratelimit",
		"退出码 1":                                "other",
	} {
		if k, _, _ := failKind(detail); k != want {
			t.Errorf("failKind(%q) = %s, want %s", detail, k, want)
		}
	}
}
