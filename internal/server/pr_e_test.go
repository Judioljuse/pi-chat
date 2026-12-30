package server

import (
	"compress/gzip"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailKindWithCode(t *testing.T) {
	cases := []struct {
		detail, code, want string
	}{
		{"custom wording", "gateway", "gateway"},
		{"custom wording", "ratelimit", "ratelimit"},
		{"custom wording", "model", "model"},
		{"custom wording", "timeout", "timeout"},
		{"custom wording", "auth", "auth"},
		{"已暂停故障线路并保留任务。HTTP 503", "other", "requeued"},
		{"HTTP 503 Service Unavailable", "", "gateway"},
		{"HTTP 503 Service Unavailable", "other", "gateway"},
		{"已暂停故障线路并保留任务。HTTP 503", "gateway", "requeued"},
		{"主会话被终端进程占用，已排队", "timeout", "requeued"},
		{"HTTP 503 Service Unavailable", "future-code", "gateway"},
	}
	for _, tc := range cases {
		got, _, _ := failKindWithCode(tc.detail, tc.code)
		if got != tc.want {
			t.Errorf("failKindWithCode(%q, %q) = %q, want %q", tc.detail, tc.code, got, tc.want)
		}
	}
}

func TestSnapshotDBWritesGzipAndPrunesOld(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.s.cfg.Data, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldRaw := filepath.Join(dir, "pre-1.0.0.db")
	oldGz := filepath.Join(dir, "pre-1.0.1.db.gz")
	for _, path := range []string{oldRaw, oldGz} {
		if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	e.human("archived")
	e.s.snapshotDB("1.21.2")

	if _, err := os.Stat(oldRaw); !os.IsNotExist(err) {
		t.Fatalf("expected old raw snapshot removed")
	}
	if _, err := os.Stat(oldGz); !os.IsNotExist(err) {
		t.Fatalf("expected old gz snapshot removed")
	}
	out := filepath.Join(dir, "pre-1.21.2.db.gz")
	f, err := os.Open(out)
	if err != nil {
		t.Fatalf("expected %s: %v", out, err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("invalid gzip: %v", err)
	}
	defer gr.Close()
	b, err := io.ReadAll(gr)
	if err != nil || len(b) < 100 || string(b[:16]) != "SQLite format 3\x00" {
		t.Fatalf("snapshot not a valid sqlite db: len=%d err=%v", len(b), err)
	}
	restored := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(restored, b, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var result string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		t.Fatalf("snapshot integrity: %q %v", result, err)
	}
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM principals WHERE name='archived'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("missing account in restored DB: %d %v", n, err)
	}
}

func TestSnapshotDBPreservesPreviousOnPublishFailure(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.s.cfg.Data, "bin")
	// A non-empty directory makes publishing the next snapshot fail even as root.
	blocked := filepath.Join(dir, "pre-1.21.2.db.gz")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pre-1.0.0.db", "pre-1.0.1.db.gz"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("previous"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e.s.snapshotDB("1.21.2")
	for _, name := range []string{"pre-1.0.0.db", "pre-1.0.1.db.gz"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != "previous" {
			t.Errorf("lost %s after failed backup: %q %v", name, got, err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".snapshot-") || strings.HasSuffix(file.Name(), ".tmp") {
			t.Errorf("leaked temp %s", file.Name())
		}
	}
}
