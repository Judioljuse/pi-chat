package server

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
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
	_ = os.WriteFile(oldRaw, []byte("old"), 0o600)
	_ = os.WriteFile(oldGz, []byte("old"), 0o600)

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
}
