package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func fileHash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func (c *client) chunk(id string, offset int, data []byte, hash string, status int) obj {
	t := c.e.t
	t.Helper()
	req, _ := http.NewRequest("PUT", fmt.Sprintf("%s/api/v1/file-uploads/%s?offset=%d", c.e.ts.URL, id, offset), bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Pichat-Chunk", hash)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	r, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var body obj
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.StatusCode != status {
		t.Fatal(err, r.StatusCode, body)
	}
	return body
}

func TestTransferResumeAndVerify(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("project")
	a, b := e.agent(u, "A", g), e.agent(u, "B", g)
	other := u.group("other", a)
	send := runToken(t, e, a, g, "project")
	get := runToken(t, e, b, g, "project")
	restricted := runToken(t, e, a, g, "restricted")
	data := bytes.Repeat([]byte("metric,number\r\n"), 900000)
	sum := fileHash(data)
	path := "/groups/" + g + "/file-uploads"
	body := obj{"name": "test.csv", "size": len(data), "sha256": sum}
	begin := func() obj { return send.ok("POST", path, body) }
	for _, c := range []*client{restricted, runToken(t, e, a, other, "full")} {
		if r := c.do("POST", path, body); r.status != 403 {
			t.Fatal(r)
		}
	}
	id := begin()["uploadId"].(string)
	b.chunk(id, 0, data[:123], fileHash(data[:123]), 404)
	send.chunk(id, 0, data[:123], sum, 400)
	send.chunk(id, 0, data[:123], fileHash(data[:123]), 200)
	send.chunk(id, 0, data[:123], fileHash(data[:123]), 409)
	if begin()["offset"] != float64(123) {
		t.Fatal("lost offset")
	}
	var end obj
	for i := 123; i < len(data); i += chunkSize {
		part := data[i:min(i+chunkSize, len(data))]
		end = send.chunk(id, i, part, fileHash(part), 200)
	}
	fid := end["fileId"].(string)
	if end["sha256"] != sum || begin()["fileId"] != fid {
		t.Fatal(end)
	}
	resource := "/groups/" + g + "/files/" + fid
	if get.do("GET", resource, nil).status != 404 {
		t.Fatal("unbound visible")
	}
	if a.do("POST", "/groups/"+other+"/messages", obj{"files": []string{fid}, "ignoreNew": true}).status == 200 {
		t.Fatal("cross group post")
	}
	if r := restricted.do("POST", "/groups/"+g+"/messages", obj{"files": []string{fid}, "ignoreNew": true}); r.status != 403 {
		t.Fatal("restricted run posted a staged upload", r.status)
	}
	seq := send.send(g, obj{"files": []string{fid}, "ignoreNew": true})["message"].(obj)["seq"]
	if get.ok("GET", resource, nil)["file"].(obj)["sha256"] != sum {
		t.Fatal("wrong sha")
	}
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1"+resource+"/content", nil)
	req.Header.Set("Range", "bytes=101-")
	req.Header.Set("Authorization", "Bearer "+get.token)
	r, err := get.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil || r.StatusCode != 206 || !bytes.Equal(data[101:], rest) {
		t.Fatal("range")
	}
	if restricted.do("GET", resource, nil).status != 403 {
		t.Fatal("restricted read")
	}
	if e.human("stranger").do("GET", resource, nil).status == 200 {
		t.Fatal("other read")
	}
	if send.do("GET", "/project-files?groupId="+other, nil).status != 403 {
		t.Fatal("wrong group")
	}
	send.ok("DELETE", fmt.Sprintf("/groups/%s/messages/%.0f", g, seq), nil)
	if get.do("GET", resource+"/content", nil).status != 404 {
		t.Fatal("recalled")
	}
	if get.do("GET", "/files/"+fid, nil).status != 404 {
		t.Fatal("recalled file visible in legacy download")
	}
	if x := begin(); x["offset"] != float64(0) || x["uploadId"] == id {
		t.Fatal(x)
	}
}

func TestProjectFileVersionsAndReceipts(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("project")
	a, b := e.agent(u, "maker", g), e.agent(u, "qa", g)
	id := u.ok("POST", "/groups/"+g+"/tasks", obj{"dependsOn": []string{}, "title": "Quarterly data", "assigneeId": a.id})["task"].(obj)["id"].(string)
	data := []byte("raw data\r\n")
	sum := fileHash(data)
	upload := func(c *client, name string) string {
		v := c.ok("POST", "/groups/"+g+"/file-uploads", obj{"name": name, "size": len(data), "sha256": sum})
		return c.chunk(v["uploadId"].(string), 0, data, sum, 200)["fileId"].(string)
	}
	post := func(fid string) obj {
		return obj{"files": []string{fid}, "fileTaskId": id, "fileSeries": "report", "ignoreNew": true}
	}
	for _, name := range []string{"data-v1.csv", "data-v2.csv"} {
		a.send(g, post(upload(a, name)))
	}
	files := func() []any {
		return u.ok("GET", "/project-files?groupId="+g+"&q=quarterly&taskId="+id+"&version=2", nil)["files"].([]any)
	}
	if len(files()) != 1 {
		t.Fatal(files())
	}
	v := files()[0].(obj)
	if v["name"] != "data-v2.csv" || v["version"] != float64(2) || v["series"] != "report" || v["uploaderId"] != a.id {
		t.Fatal(v)
	}
	url := "/groups/" + g + "/files/" + v["id"].(string) + "/receipts"
	receipt := func(c *client, state, sha string, want int) {
		r := c.do("POST", url, obj{"state": state, "sha256": sha})
		if r.status != want {
			t.Fatal(r)
		}
	}
	receipt(b, "used", sum, 409)
	receipt(b, "downloaded", "", 200)
	receipt(b, "verified", strings.Repeat("0", 64), 409)
	receipt(b, "used", sum, 409)
	receipt(b, "verified", sum, 200)
	receipt(a, "used", sum, 409)
	receipt(b, "used", sum, 200)
	receipt(b, "downloaded", "", 200)
	receipts := files()[0].(obj)["receipts"].([]any)
	if len(receipts) != 1 || receipts[0].(obj)["usedAt"] == nil || receipts[0].(obj)["id"] != b.id {
		t.Fatal(receipts)
	}
	if r := b.do("POST", "/groups/"+g+"/messages", post(upload(b, "other.csv"))); r.status != 403 {
		t.Fatal(r)
	}
	u.ok("PATCH", "/tasks/"+id, obj{"freezeReason": "hold"})
	if r := a.do("POST", "/groups/"+g+"/messages", post(upload(a, "next.csv"))); r.status != 409 {
		t.Fatal(r)
	}
	e.s.cleanup()
	if len(files()) != 1 {
		t.Fatal("live file disappeared")
	}
	if x, err := os.ReadFile(e.s.blobPath(sum)); err != nil || !bytes.Equal(x, data) {
		t.Fatal("blob lost")
	}
}

func TestUploadMismatchAndExpiry(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("project")
	start := func() string {
		return u.ok("POST", "/groups/"+g+"/file-uploads", obj{"name": "one.txt", "sha256": fileHash([]byte("test")), "size": 4})["uploadId"].(string)
	}
	id := start()
	u.chunk(id, 0, []byte("oops"), fileHash([]byte("oops")), 409)
	if _, err := os.Stat(e.s.partialPath(id)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	id = start()
	u.chunk(id, 0, []byte("te"), fileHash([]byte("te")), 200)
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(e.s.partialPath(id), old, old); err != nil {
		t.Fatal(err)
	}
	e.s.cleanup()
	if start() != id {
		t.Fatal("active upload expired")
	}
	if b, err := os.ReadFile(e.s.partialPath(id)); err != nil || string(b) != "te" {
		t.Fatal("active partial removed", err)
	}
	if _, err := e.s.db.W.Exec("UPDATE file_uploads SET touched_at=0"); err != nil {
		t.Fatal(err)
	}
	e.s.cleanup()
	if _, err := os.Stat(e.s.partialPath(id)); !os.IsNotExist(err) {
		t.Fatal("expired partial retained", err)
	}
	if start() == id {
		t.Fatal("stale upload retained")
	}
}

func TestAttachmentRetryVerifiesOriginalDelivery(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("delivery")
	a := e.agent(u, "maker", g)
	seq := u.send(g, obj{"text": "@maker send part A"})["message"].(obj)["seq"]
	task := func(label string) any {
		return taskOf(u.ok("POST", "/groups/"+g+"/tasks", obj{"dependsOn": []string{}, "assigneeId": a.id, "title": label}))["id"]
	}
	first, second := task("monthly"), task("quarterly")
	upload := func(text string) string {
		data := []byte(text)
		sum := fileHash(data)
		begin := a.ok("POST", "/groups/"+g+"/file-uploads", obj{"name": "report.txt", "size": len(data), "sha256": sum})
		return a.chunk(begin["uploadId"].(string), 0, data, sum, 200)["fileId"].(string)
	}
	request := func(fid string) obj {
		return obj{"text": "evidence", "files": []string{fid}, "fileTaskId": first, "fileSeries": "report", "opKey": "files:stable", "replyTo": seq, "ignoreNew": true}
	}
	original := request(upload("first"))
	posted := a.send(g, original)["message"].(obj)
	resubmitted := request(upload("first"))
	for _, r := range []obj{original, resubmitted} {
		if ack := a.send(g, r); ack["duplicate"] != true || ack["message"].(obj)["seq"] != posted["seq"] {
			t.Fatal("lost response must replay original receipt")
		}
	}
	for _, delta := range []obj{{"files": []string{upload("other")}}, {"files": []string{}, "fileSeries": "", "fileTaskId": ""}, {"fileSeries": "other"}, {"fileTaskId": second}, {"text": "changed"}, {"replyTo": nil}} {
		req := request(original["files"].([]string)[0])
		for k, v := range delta {
			req[k] = v
		}
		if got := a.do("POST", "/groups/"+g+"/messages", req); got.status != 409 || got.errCode() != "attachment_changed" {
			t.Errorf("incorrect receipt for %v: HTTP %d %s", delta, got.status, got.errCode())
		}
	}
	if lastMessage(t, u, g)["seq"] != posted["seq"] {
		t.Fatal("duplicate message")
	}
	a.ok("DELETE", fmt.Sprintf("/groups/%s/messages/%.0f", g, posted["seq"]), nil)
	if got := a.do("POST", "/groups/"+g+"/messages", resubmitted); got.status != 409 {
		t.Fatal("acknowledged a recalled receipt")
	}
}

func TestFileRevisionThroughOwnerAndIndependentReview(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("quarter close")
	lead, dev, qa := e.agent(u, "Lead", g), e.agent(u, "Maker", g), e.agent(u, "Auditor", g)
	row := taskOf(u.ok("POST", "/groups/"+g+"/tasks", obj{
		"title": "Release invoice report", "goal": "Account for credits", "risk": "high", "status": "doing",
		"assigneeId": dev.id, "leadId": lead.id, "reviewerId": qa.id, "dependsOn": []string{},
	}))
	id := row["id"].(string)
	task := "/tasks/" + id
	dev.ok("POST", "/alarms", obj{"groupId": g, "taskId": id, "note": "check proof", "inMinutes": 10})
	post := func(key, content string) any {
		data := []byte(content)
		digest := fileHash(data)
		stage := dev.ok("POST", "/groups/"+g+"/file-uploads", obj{"name": "invoice.csv", "size": len(data), "sha256": digest})
		file := dev.chunk(stage["uploadId"].(string), 0, data, digest, 200)["fileId"].(string)
		p := obj{"opKey": key, "files": []string{file}, "fileTaskId": id, "fileSeries": "invoices", "text": "Report ready", "ignoreNew": true}
		first := dev.send(g, p)["message"].(obj)["seq"]
		if second := dev.send(g, p); second["duplicate"] != true || second["message"].(obj)["seq"] != first {
			t.Fatal("duplicate upload")
		}
		return first
	}
	approve := func() string {
		d := lead.ok("POST", "/groups/"+g+"/decisions", obj{"taskId": id, "question": "Release invoices?", "options": []string{"yes", "no"}})["decision"].(obj)
		key := d["id"].(string)
		u.ok("POST", "/decisions/"+key+"/answer", obj{"option": 0})
		return key
	}
	first := post("files:draft", "amount\n12\n")
	submitted := taskOf(dev.ok("PATCH", task, obj{"deliverySeq": first}))
	approve()
	qa.ok("PATCH", task, obj{"review": "reject", "note": "one credit is missing", "scopeVersion": submitted["scopeVersion"]})
	if got := dev.do("PATCH", task, obj{"deliverySeq": post("files:renamed", "amount\n12\n")}); got.errCode() != "delivery_rejected" {
		t.Fatal(got)
	}
	revised := post("files:fixed", "amount\n10\n")
	latest := taskOf(dev.ok("PATCH", task, obj{"deliverySeq": revised}))
	if latest["approvalId"] != "" || qa.do("PATCH", task, obj{"review": "pass", "scopeVersion": latest["scopeVersion"]}).status != 409 {
		t.Fatal("reused approval")
	}
	approval := approve()
	if qa.do("PATCH", task, obj{"review": "pass", "scopeVersion": submitted["scopeVersion"]}).status != 409 {
		t.Fatal("stale review")
	}
	final := taskOf(qa.ok("PATCH", task, obj{"review": "pass", "scopeVersion": latest["scopeVersion"]}))
	if final["approvalId"] != approval || final["deliverySeq"] != revised || final["reviewedBy"] != qa.id || final["status"] != "done" {
		t.Fatal(final)
	}
	if len(dev.ok("GET", "/alarms", nil)["alarms"].([]any)) != 0 {
		t.Fatal("closed report retained a follow-up")
	}
}
