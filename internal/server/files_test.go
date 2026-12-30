package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestStoreReason(t *testing.T) {
	wrap := func(e error) error {
		return fmt.Errorf("open /srv/data/files/x: %w", &os.PathError{Op: "open", Path: "/srv/data/files/x", Err: e})
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{wrap(syscall.EACCES), "数据目录没有写权限"},
		{wrap(syscall.EPERM), "数据目录没有写权限"},
		{wrap(syscall.EROFS), "数据目录没有写权限"},
		{wrap(syscall.ENOSPC), "磁盘空间不足"},
		{wrap(syscall.EDQUOT), "磁盘空间不足"},
		{wrap(syscall.EIO), syscall.EIO.Error()},
		{errors.New("boom /secret/path"), "文件系统错误"},
	} {
		if got := storeReason(c.err); got != c.want {
			t.Errorf("%v: got %q want %q", c.err, got, c.want)
		}
		if strings.Contains(storeReason(c.err), "/srv") || strings.Contains(storeReason(c.err), "/secret") {
			t.Errorf("reason leaks a path: %q", storeReason(c.err))
		}
	}
}

func uploadFile(e *env, c *client, name string, data []byte) (int, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	buf.WriteString("--X\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + name + "\"\r\n\r\n")
	buf.Write(data)
	buf.WriteString("\r\n--X--\r\n")
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/files", &buf)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=X")
	resp, err := c.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestUploadReadOnlyFilesDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	e := newEnv(t)
	alice := e.human("alice")
	dir := filepath.Join(e.s.cfg.Data, "files")
	if err := probeFiles(dir); err != nil {
		t.Fatalf("probe on writable dir: %v", err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := probeFiles(dir); err == nil {
		t.Fatal("probe should fail on read-only dir")
	}
	png := []byte("\x89PNG\r\n\x1a\n0000")
	st, body := uploadFile(e, alice, "a.png", png)
	er, _ := body["error"].(map[string]any)
	if st != 500 || er["message"] != "保存附件失败：数据目录没有写权限" {
		t.Fatalf("read-only upload: %d %v", st, body)
	}
	if strings.Contains(fmt.Sprint(er["message"]), e.s.cfg.Data) {
		t.Fatalf("message leaks path: %v", er)
	}
	os.Chmod(dir, 0o700)
	if st, body := uploadFile(e, alice, "a.png", png); st != 200 || body["file"] == nil {
		t.Fatalf("upload after chmod back: %d %v", st, body)
	}
}

// v0.9.8: report charts are SVG; they are stored as image/svg+xml and served inline, still sandboxed.
func TestUploadSVG(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`)
	st, body := uploadFile(e, alice, "nav.svg", svg)
	f, _ := body["file"].(map[string]any)
	if st != 200 || f["mime"] != "image/svg+xml" {
		t.Fatalf("upload: %d %v", st, body)
	}
	r2, err := alice.hc.Get(e.ts.URL + "/api/v1/files/" + f["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	h := r2.Header
	if !strings.HasPrefix(h.Get("Content-Disposition"), "inline") || h.Get("Content-Type") != "image/svg+xml" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", h)
	}
}

// v1.0.1: mp4 and webm upload and play inline (with range requests for seeking); other video formats stay out.
func TestUploadVideo(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	webm := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, bytes.Repeat([]byte{0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}, 40)...)
	mp4 := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, bytes.Repeat([]byte{0}, 300)...)
	for _, c := range []struct {
		name string
		data []byte
		mime string
	}{{"demo.webm", webm, "video/webm"}, {"demo.mp4", mp4, "video/mp4"}} {
		code, body := uploadFile(e, alice, c.name, c.data)
		f, _ := body["file"].(map[string]any)
		if code != 200 || f["mime"] != c.mime {
			t.Fatalf("%s: %d %v", c.name, code, body)
		}
		req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/files/"+f["id"].(string), nil)
		req.Header.Set("Range", "bytes=0-9")
		r, err := alice.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 206 || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") || r.Header.Get("Content-Type") != c.mime {
			t.Fatalf("%s served: %d %v", c.name, r.StatusCode, r.Header)
		}
	}
	avi := append([]byte("RIFF\x00\x00\x00\x00AVI LIST"), bytes.Repeat([]byte{0}, 300)...)
	if code, body := uploadFile(e, alice, "old.avi", avi); code != 400 {
		t.Fatalf("avi accepted: %d %v", code, body)
	}
}
