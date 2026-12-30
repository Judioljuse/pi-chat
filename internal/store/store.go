// Package store opens the SQLite database and applies migrations.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// DB holds a single-connection writer pool and a small reader pool.
type DB struct {
	W, R *sql.DB
	Path string
	// FTS is true when the messages_fts trigram index exists and is kept in sync.
	FTS bool
}

func fileURI(path string) string {
	// SQLite interprets ?, # and percent escapes in file: URIs, including in directory names.
	return "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

func dsn(path string) string {
	return fileURI(path) + "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=cache_size(-4096)&_pragma=temp_store(MEMORY)"
}

func readDSN(path string) string {
	return fileURI(path) + "?_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-8192)&_pragma=temp_store(MEMORY)"
}

// Open opens <dataDir>/pichat.db, creating the directory layout and running migrations.
func Open(dataDir string) (*DB, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "files"), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "pichat.db")
	w, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := migrate(w); err != nil {
		w.Close()
		return nil, err
	}
	fts := ensureFTS(w)
	r, err := sql.Open("sqlite", readDSN(path))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(4)
	r.SetMaxIdleConns(4)
	return &DB{W: w, R: r, Path: path, FTS: fts}, nil
}

func (d *DB) Close() error {
	d.R.Close()
	return d.W.Close()
}

// rebuildMigrations lists migrations that drop and rename a parent table.
// SQLite ignores PRAGMA foreign_keys=OFF inside a transaction, so these run on
// a pinned connection with foreign keys disabled before BEGIN and verified
// row-for-row across the parent and every FK child table before COMMIT.
var rebuildMigrations = map[int][]string{
	61: {"tasks", "alarms", "task_origins", "swarm_links", "swarm_helpers", "task_trash", "task_readings", "jobs"},
}

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		slog.Warn("数据库结构比这个程序新（可能是从在线更新的版本回退的），新增的表或列不会被用到", "dbVersion", v, "known", len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		if tables := rebuildMigrations[i+1]; len(tables) > 0 {
			if err := migrateRebuild(db, i+1, migrations[i], tables); err != nil {
				return err
			}
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func migrateRebuild(db *sql.DB, version int, stmt string, tables []string) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migration %d conn: %w", version, err)
	}
	defer func() {
		_, _ = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("migration %d disable fk: %w", version, err)
	}
	var fkState int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fkState); err != nil || fkState != 0 {
		return fmt.Errorf("migration %d: PRAGMA foreign_keys expected 0 before BEGIN, got %d (%v)", version, fkState, err)
	}
	before := make(map[string]int64, len(tables))
	for _, tbl := range tables {
		var n int64
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+tbl).Scan(&n); err != nil {
			return fmt.Errorf("migration %d count %s before: %w", version, tbl, err)
		}
		before[tbl] = n
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migration %d begin: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d version: %w", version, err)
	}
	for _, tbl := range tables {
		var n int64
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+tbl).Scan(&n); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d count %s after: %w", version, tbl, err)
		}
		if n != before[tbl] {
			tx.Rollback()
			return fmt.Errorf("migration %d: row count mismatch on %s (before=%d after=%d)", version, tbl, before[tbl], n)
		}
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d foreign_key_check: %w", version, err)
	}
	fkErr := rows.Next()
	var fkInfo string
	if fkErr {
		var tbl, parent string
		var rowid, fkid sql.NullInt64
		_ = rows.Scan(&tbl, &rowid, &parent, &fkid)
		fkInfo = fmt.Sprintf("table=%s rowid=%d parent=%s fkid=%d", tbl, rowid.Int64, parent, fkid.Int64)
	}
	rows.Close()
	if fkErr {
		tx.Rollback()
		return fmt.Errorf("migration %d: foreign_key_check failed (%s)", version, fkInfo)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %d commit: %w", version, err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return fmt.Errorf("migration %d re-enable fk: %w", version, err)
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fkState); err != nil || fkState != 1 {
		return fmt.Errorf("migration %d: PRAGMA foreign_keys expected 1 after COMMIT, got %d (%v)", version, fkState, err)
	}
	return nil
}

func resolvedPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// Backup writes a consistent copy of the database, the instance secret (secret.key, needed to
// decrypt the tool secrets stored in the database) and all attachment blobs into dst.
func Backup(dataDir, dst string) (err error) {
	// Never create a blank source database when --data points at the wrong directory.
	db, err := sql.Open("sqlite", dsn(filepath.Join(dataDir, "pichat.db"))+"&mode=rw")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("SELECT 1 FROM files LIMIT 0"); err != nil {
		return err
	}
	// Backups underneath dataDir are supported. Avoid walking into our own output.
	src, err := resolvedPath(filepath.Join(dataDir, "files"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	dst, err = resolvedPath(dst)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(src, dst); err != nil || filepath.IsLocal(rel) {
		return fmt.Errorf("backup directory must be outside %s", src)
	}
	out := filepath.Join(dst, "pichat.db")
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	// VACUUM INTO accepts an empty file. Reserve the name exclusively and allow a retry
	// if copying the key or an attachment fails after the snapshot has been written.
	defer func() {
		if err != nil {
			os.Remove(out)
		}
	}()
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := db.ExecContext(context.Background(), "VACUUM INTO ?", out); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dataDir, SecretFile)); err == nil {
		if err := copyFile(filepath.Join(dataDir, SecretFile), filepath.Join(dst, SecretFile), ""); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dst, "files"), 0o700); err != nil {
		return err
	}
	// The live server may garbage-collect a blob between VACUUM and the file walk.
	// Check against the frozen snapshot while copying, including on retries.
	pending, err := snapshotBlobs(out)
	if err != nil {
		return err
	}
	err = filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || strings.HasPrefix(fi.Name(), ".") {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if err := copyFile(p, filepath.Join(dst, "files", rel), pending[rel]); err != nil {
			return err
		}
		delete(pending, rel)
		return nil
	})
	if err != nil {
		return err
	}
	for rel := range pending {
		return fmt.Errorf("missing attachment: %s", rel)
	}
	return nil
}

func snapshotBlobs(path string) (map[string]string, error) {
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT DISTINCT sha256 FROM files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blobs := make(map[string]string)
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, err
		}
		if len(sum) != sha256.Size*2 {
			return nil, fmt.Errorf("invalid attachment sha256: %q", sum)
		}
		blobs[filepath.Join(sum[:2], sum)] = sum
	}
	return blobs, rows.Err()
}

func copyFile(src, dst, sum string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Publish only complete copies, even on a retry into an existing directory.
	out, err := os.CreateTemp(filepath.Dir(dst), ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if sum != "" && fmt.Sprintf("%x", h.Sum(nil)) != sum {
		return fmt.Errorf("attachment checksum mismatch: %s", src)
	}
	return os.Rename(out.Name(), dst)
}

var b32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID returns prefix + 16 lowercase base32 chars.
func NewID(prefix string) string { return prefix + RandString(10) }

// RandString returns base32 of n random bytes.
func RandString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return b32.EncodeToString(b)
}

// Hash returns sha256 of s.
func Hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
