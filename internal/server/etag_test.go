package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestETagAndTaskSummaryParams(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	g := alice.group("g1")
	alice.ok("POST", "/groups/"+g+"/tasks", obj{"title": "t1", "note": "secret-note", "goal": "my-goal", "dependsOn": []string{}})
	alice.ok("POST", "/groups/"+g+"/tasks", obj{"title": "t2", "note": "n2", "dependsOn": []string{}})
	ag := e.agent(alice, "A1", g)

	// /pichat-listen.mjs ETag + 304
	r1 := httptest.NewRecorder()
	e.s.Handler().ServeHTTP(r1, httptest.NewRequest(http.MethodGet, "/pichat-listen.mjs", nil))
	if r1.Code != http.StatusOK || r1.Header().Get("ETag") == "" {
		t.Fatalf("listener GET: code=%d etag=%q", r1.Code, r1.Header().Get("ETag"))
	}
	req304 := httptest.NewRequest(http.MethodGet, "/pichat-listen.mjs", nil)
	req304.Header.Set("If-None-Match", r1.Header().Get("ETag"))
	r2 := httptest.NewRecorder()
	e.s.Handler().ServeHTTP(r2, req304)
	if r2.Code != http.StatusNotModified {
		t.Fatalf("listener 304: code=%d", r2.Code)
	}

	check304 := func(c *client, path string) {
		t.Helper()
		do := func(inm string) *http.Response {
			req, _ := http.NewRequest(http.MethodGet, e.ts.URL+"/api/v1"+path, nil)
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			if inm != "" {
				req.Header.Set("If-None-Match", inm)
			}
			resp, err := c.hc.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			return resp
		}
		resp1 := do("")
		defer resp1.Body.Close()
		if resp1.StatusCode != http.StatusOK {
			t.Fatalf("%s first GET: %d", path, resp1.StatusCode)
		}
		tag := resp1.Header.Get("ETag")
		if tag == "" {
			t.Fatalf("%s missing ETag", path)
		}
		resp2 := do(tag)
		defer resp2.Body.Close()
		if resp2.StatusCode != http.StatusNotModified {
			t.Fatalf("%s second GET: want 304 got %d", path, resp2.StatusCode)
		}
	}

	check304(ag, "/me/skills")
	check304(alice, "/groups/"+g+"/tasks")
	check304(alice, "/work-overview")

	// ?limit=1&fields=summary drops note & goal
	res := alice.ok("GET", "/groups/"+g+"/tasks?limit=1&fields=summary", nil)
	tasks := res["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("limit=1 got %d tasks", len(tasks))
	}
	tm := tasks[0].(map[string]any)
	if _, hasNote := tm["note"]; hasNote {
		t.Fatalf("fields=summary unexpectedly included note")
	}
	if _, hasGoal := tm["goal"]; hasGoal {
		t.Fatalf("fields=summary unexpectedly included goal")
	}
}

func TestTaskETagRespectsAccessAndEdits(t *testing.T) {
	e := newEnv(t)
	owner, outsider := e.human("owner"), e.human("outsider")
	path := "/groups/" + owner.group("team") + "/tasks"
	do := func(c *client, tag string, want int) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/api/v1"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		res, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("got %d, want %d", res.StatusCode, want)
		}
		if want == 200 || want == 304 {
			cc := res.Header.Get("Cache-Control")
			if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-cache") {
				t.Fatalf("task data must stay private and revalidate: %q", cc)
			}
			vary := strings.ToLower(strings.Join(res.Header.Values("Vary"), ","))
			if !strings.Contains(vary, "cookie") || !strings.Contains(vary, "authorization") {
				t.Fatalf("missing identity variation: %q", vary)
			}
			if res.Header.Get("ETag") == "" {
				t.Fatal("missing ETag")
			}
		}
		return res.Header.Get("ETag")
	}
	tag := do(owner, "", 200)
	if do(owner, `"old", `+strings.TrimPrefix(tag, "W/"), 304) != tag {
		t.Fatal("wrong ETag")
	}
	do(outsider, tag, 404)
	do(outsider, "*", 404)
	owner.ok("POST", path, obj{"title": "review", "note": "draft", "goal": "publish", "dependsOn": []string{}})
	if do(owner, tag, 200) == tag {
		t.Fatal("task creation must invalidate the cached list")
	}
	item := owner.ok("GET", path, nil)["tasks"].([]any)[0].(map[string]any)
	if item["goal"] != "publish" || item["note"] != "draft" {
		t.Fatal("default task representation must retain details")
	}
	for _, n := range []string{"0", "-1", "bad", "501"} {
		if r := owner.do("GET", path+"?limit="+n, nil); r.status != 400 {
			t.Fatalf("limit %s: %d", n, r.status)
		}
	}
}
