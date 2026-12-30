package store

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
)

// TestMigrateFromV1 builds a database with only the first migration (the schema
// shipped before message provenance / agent runtime), fills it, and opens it with
// the current code: data must survive and the new columns must exist.
func TestMigrateFromV1(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pichat.db")
	old, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{migrations[0], `PRAGMA user_version=1`,
		`INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u_a','human','alice','Alice',1)`,
		`INSERT INTO principals(id,kind,name,display_name,owner_id,platform,created_at) VALUES('a_c','agent','CC','CC','u_a','claude_code',1)`,
		`INSERT INTO groups(id,kind,name,owner_id,last_seq,created_at) VALUES('g_1','group','g','u_a',1,1)`,
		`INSERT INTO members(group_id,principal_id,nick,role,joined_at) VALUES('g_1','u_a','Alice','owner',1),('g_1','a_c','CC','member',1)`,
		`INSERT INTO messages(group_id,seq,author_id,kind,body,created_at) VALUES('g_1',1,'a_c','text','hello',1)`,
		`INSERT INTO tokens(hash,principal_id,kind,created_at) VALUES(x'01','a_c','agent',1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	db.R.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != len(migrations) {
		t.Fatalf("user_version %d", v)
	}
	var body string
	var via sql.NullString
	if err := db.R.QueryRow(`SELECT body,via FROM messages WHERE group_id='g_1' AND seq=1`).Scan(&body, &via); err != nil || body != "hello" || via.Valid {
		t.Fatalf("message: %q %v %v", body, via, err)
	}
	var state, sess sql.NullString
	if err := db.R.QueryRow(`SELECT runtime_state,main_session FROM principals WHERE id='a_c'`).Scan(&state, &sess); err != nil || state.Valid || sess.Valid {
		t.Fatalf("principal: %v %v %v", state, sess, err)
	}
	var notice sql.NullString
	if err := db.R.QueryRow(`SELECT runtime_notice FROM principals WHERE id='a_c'`).Scan(&notice); err != nil || notice.Valid {
		t.Fatalf("notice: %v %v", notice, err)
	}
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM tokens WHERE run_session IS NULL`).Scan(&n)
	if n != 1 {
		t.Fatalf("tokens %d", n)
	}
	if _, err := db.W.Exec(`INSERT INTO agent_sessions(agent_id,session,host,started_at) VALUES('a_c','s1','h',2)`); err != nil {
		t.Fatal(err)
	}
	// Migration 6: agent group names, keyed per owner.
	if _, err := db.W.Exec(`INSERT INTO agent_group_names(owner_id,key,name,updated_at) VALUES('u_a','host:box','办公室',3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO agent_group_names(owner_id,key,name,updated_at) VALUES('u_a','host:box','x',4)`); err == nil {
		t.Fatal("duplicate (owner,key) accepted")
	}
	var dirs sql.NullString
	if err := db.R.QueryRow(`SELECT runtime_dirs FROM principals WHERE id='a_c'`).Scan(&dirs); err != nil || dirs.Valid {
		t.Fatalf("runtime_dirs: %v %v", dirs, err)
	}
	// Migration 9: tasks, with status checked and rows cascading with their group.
	if _, err := db.W.Exec(`INSERT INTO tasks(id,group_id,title,status,assignee_id,source_seq,created_by,created_at,updated_by,updated_at)
		VALUES('t_1','g_1','修 bug','doing','a_c',1,'u_a',5,'u_a',5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO tasks(id,group_id,title,status,created_by,created_at,updated_by,updated_at) VALUES('t_2','g_1','x','later','u_a',5,'u_a',5)`); err == nil {
		t.Fatal("bad status accepted")
	}
	if _, err := db.W.Exec(`INSERT INTO tasks(id,group_id,title,created_by,created_at,updated_by,updated_at) VALUES('t_3','g_nope','x','u_a',5,'u_a',5)`); err == nil {
		t.Fatal("task in a missing group accepted")
	}
	// Re-opening is a no-op.
	db.Close()
	db2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := db2.R.QueryRow(`SELECT name FROM agent_group_names WHERE owner_id='u_a'`).Scan(&name); err != nil || name != "办公室" {
		t.Fatalf("group name after reopen: %q %v", name, err)
	}
	var title string
	if err := db2.R.QueryRow(`SELECT title FROM tasks WHERE id='t_1'`).Scan(&title); err != nil || title != "修 bug" {
		t.Fatalf("task after reopen: %q %v", title, err)
	}
	if _, err := db2.W.Exec(`DELETE FROM groups WHERE id='g_1'`); err != nil {
		t.Fatal(err)
	}
	var n2 int
	db2.R.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n2)
	if n2 != 0 {
		t.Fatalf("tasks not cascaded: %d", n2)
	}
	db2.Close()
}

// TestMigrateFromV8 opens a v0.3.1 database (migrations 1-8) with data: migration 9 adds tasks
// and leaves everything else as it was.
func TestMigrateFromV8(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", dsn(filepath.Join(dir, "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := old.Exec(migrations[i]); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	for _, q := range []string{`PRAGMA user_version=8`,
		`INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u_a','human','alice','Alice',1)`,
		`INSERT INTO groups(id,kind,name,owner_id,last_seq,created_at,hop_limit) VALUES('g_1','group','g','u_a',1,1,9)`,
		`INSERT INTO members(group_id,principal_id,nick,role,joined_at) VALUES('g_1','u_a','Alice','owner',1)`,
		`INSERT INTO messages(group_id,seq,author_id,kind,body,created_at) VALUES('g_1',1,'u_a','text','hello',1)`,
		`INSERT INTO tool_settings(key,value,updated_at) VALUES('builtin.web_fetch','off',1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v, hop int
	var body, setting string
	db.R.QueryRow(`PRAGMA user_version`).Scan(&v)
	db.R.QueryRow(`SELECT hop_limit FROM groups WHERE id='g_1'`).Scan(&hop)
	db.R.QueryRow(`SELECT body FROM messages WHERE seq=1`).Scan(&body)
	db.R.QueryRow(`SELECT value FROM tool_settings WHERE key='builtin.web_fetch'`).Scan(&setting)
	if v != len(migrations) || hop != 9 || body != "hello" || setting != "off" {
		t.Fatalf("after migrate: v=%d hop=%d body=%q setting=%q", v, hop, body, setting)
	}
	var n int
	if err := db.R.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tasks: %d %v", n, err)
	}
}

// TestMigrateFromV9 opens a v0.3.2 database (migrations 1-9) with group limits set: migration 10
// adds the per-agent budget and rules columns (NULL) and keeps the existing values.
func TestMigrateFromV9(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", dsn(filepath.Join(dir, "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 9; i++ {
		if _, err := old.Exec(migrations[i]); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	for _, q := range []string{`PRAGMA user_version=9`,
		`INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u_a','human','alice','Alice',1)`,
		`INSERT INTO groups(id,kind,name,owner_id,last_seq,created_at,hop_limit,agent_wakes_per_hour) VALUES('g_1','group','g','u_a',1,1,12,90)`,
		`INSERT INTO messages(group_id,seq,author_id,kind,body,created_at) VALUES('g_1',1,'u_a','text','hello',1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v, hop, wakes int
	var perAgent sql.NullInt64
	var rules sql.NullString
	var body string
	db.R.QueryRow(`PRAGMA user_version`).Scan(&v)
	if err := db.R.QueryRow(`SELECT hop_limit,agent_wakes_per_hour,agent_wakes_per_agent_hour,rules FROM groups WHERE id='g_1'`).Scan(&hop, &wakes, &perAgent, &rules); err != nil {
		t.Fatal(err)
	}
	db.R.QueryRow(`SELECT body FROM messages WHERE seq=1`).Scan(&body)
	if v != len(migrations) || hop != 12 || wakes != 90 || perAgent.Valid || rules.Valid || body != "hello" {
		t.Fatalf("after migrate: v=%d hop=%d wakes=%d perAgent=%v rules=%v body=%q", v, hop, wakes, perAgent, rules, body)
	}
}

// v1.6.6 could not distinguish selecting approval from typing the same text.
// Preserve the records without converting any historical reply to authority.
func TestMigrateTaskChecksFromV36(t *testing.T)       { checkTaskMigration(t, 36) }
func TestMigrateTaskDependenciesFromV48(t *testing.T) { checkTaskMigration(t, 48) }

func TestMigrateDecisionDetailsFromV53(t *testing.T) { checkTaskMigration(t, 53) }

func checkTaskMigration(t *testing.T, version int) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", dsn(filepath.Join(dir, "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[:version] {
		if _, err := old.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := old.Exec("PRAGMA user_version=" + strconv.Itoa(version)); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u','human','me','Me',1);
		INSERT INTO principals(id,kind,name,display_name,created_at,owner_id,platform) VALUES('a','agent','bot','Bot',1,'u','claude_code');
		INSERT INTO groups(id,kind,name,owner_id,created_at) VALUES('g','group','test','u',1);
		INSERT INTO tasks(id,group_id,title,created_by,created_at,updated_by,updated_at,risk) VALUES('t','g','release','a',1,'a',1,'high');
		INSERT INTO decisions(id,group_id,seq,agent_id,ask_to,question,options,created_at,status,answered_by,answer,task_id)
		VALUES('d','g',1,'a','u','go?','["yes","no"]',1,'answered','u','yes','t');
		INSERT INTO alarms(id,group_id,agent_id,fire_at,commander,created_at,note) VALUES('al','g','a',100,1,1,'check');
	`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok bool
	if err := db.R.QueryRow(`SELECT t.title='release' AND t.scope_version=1 AND t.depends_on IS NULL AND t.review_of='' AND t.rework_of='' AND t.block_count=0 AND t.blocked_by='' AND d.task_approval IS NULL AND d.answer='yes' AND d.details IS NULL AND d.answer_option IS NULL
		AND a.task_id IS NULL AND a.note='check' AND a.commander=1 FROM tasks t JOIN decisions d ON d.task_id=t.id JOIN alarms a ON a.group_id=t.group_id`).Scan(&ok); err != nil || !ok {
		t.Fatalf("migration: %v, %v", ok, err)
	}
}

// A later edit (or another rejected review while still blocked) should not
// change when this interruption began. Pre-event cards have no reliable date.
func TestMigrateTaskBlockClockFromV55(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", dsn(filepath.Join(dir, "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	for _, migration := range migrations[:55] {
		if _, err := old.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	_, err = old.Exec(`
PRAGMA user_version=55;
INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u','human','me','Me',1);
INSERT INTO groups(id,kind,name,owner_id,created_at) VALUES('g','group','test','u',1);
INSERT INTO tasks(id,group_id,title,status,created_by,created_at,updated_by,updated_at) VALUES
 ('old','g','old','blocked','u',1,'u',96),
 ('unknown','g','unknown','blocked','u',1,'u',96),
 ('new','g','new','blocked','u',1,'u',96),
 ('again','g','again','blocked','u',1,'u',96),
 ('back','g','back','doing','u',1,'u',96);
INSERT INTO task_events(task_id,group_id,actor_id,at,kind,status) VALUES
 ('unknown','g','u',10,'progress','blocked'),
 ('new','g','u',1,'created','blocked'),
 ('new','g','u',80,'progress','blocked'),
 ('again','g','u',2,'status','blocked'),
 ('again','g','u',11,'status','doing'),
 ('again','g','u',15,'rejected','blocked'),
 ('again','g','u',20,'progress','blocked'),
 ('again','g','u',21,'note',''),
 ('again','g','u',32,'rejected','blocked'),
 ('back','g','u',9,'status','blocked'),
 ('back','g','u',96,'status','doing');`)
	if err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for id, expected := range map[string]int64{"old": 0, "unknown": 0, "new": 1, "again": 15, "back": 0} {
		var since, updated int64
		if err := db.R.QueryRow("SELECT blocked_at,updated_at FROM live_tasks WHERE id=?", id).Scan(&since, &updated); err != nil || since != expected || updated != 96 {
			t.Errorf("%s: got start %d (wanted %d), updated %d, err %v", id, since, expected, updated, err)
		}
	}
}

func TestMigrateOutstandingTaskChecksFromV57(t *testing.T) {
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, migration := range migrations[:57] {
		if _, err = db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`
PRAGMA user_version=57;
INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u','human','me','Me',1);
INSERT INTO principals(id,kind,name,display_name,owner_id,created_at) VALUES('a','agent','dev','Dev','u',1);
INSERT INTO groups(id,kind,name,owner_id,created_at) VALUES('g','group','test','u',1);
INSERT INTO members(group_id,principal_id,nick,role,joined_at) VALUES('g','a','Dev','member',1);
INSERT INTO tasks(id,group_id,title,status,created_by,created_at,updated_by,updated_at,freeze_reason) VALUES
 ('done','g','completed','done','a',1,'u',2,''),
 ('hold','g','review','doing','a',1,'u',2,'hold'),
 ('active','g','inspect','doing','a',1,'u',2,'');
INSERT INTO alarms(id,agent_id,group_id,task_id,fire_at,commander,created_at) VALUES
 ('held','a','g','hold',5,1,1),('live','a','g','active',5,1,1),('ordinary','a','g',NULL,5,1,1);
INSERT INTO messages(group_id,seq,kind,body,created_at,meta) VALUES
 ('g',1,'system','complete',2,'{"type":"alarm","taskId":"done","agentId":"a","commander":true}'),
 ('g',2,'system','frozen',2,'{"type":"alarm","taskId":"hold","agentId":"a","commander":true}'),
 ('g',3,'system','active',2,'{"type":"alarm","taskId":"active","agentId":"a","commander":true}'),
 ('g',4,'system','ordinary',2,'{"type":"alarm","agentId":"a","commander":true}'),
 ('g',5,'system','review',2,'{"type":"review_stop","taskId":"active","agentId":"a","commander":true}'),
 ('g',6,'system','missing',2,'{"type":"alarm","taskId":"missing","agentId":"a","commander":true}'),
 ('g',7,'system','job',2,'{"type":"job","taskId":"done","agentId":"a","commander":true}');
INSERT INTO mentions(target_id,group_id,seq,reason) SELECT 'a',group_id,seq,'mention' FROM messages;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		`SELECT group_concat(id,',' ORDER BY id) FROM alarms`:                                                                                    "live,ordinary",
		`SELECT group_concat(seq,',' ORDER BY seq) FROM mentions`:                                                                                "3,4,7",
		`SELECT group_concat(seq,',' ORDER BY seq) FROM messages WHERE json_extract(meta,'$.commander')=0 AND json_extract(meta,'$.inactive')=1`: "1,2,5,6",
		`SELECT count(*) FROM messages`:                                                                                                          "7",
		`PRAGMA integrity_check`:                                                                                                                 "ok",
	} {
		var got string
		if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %s, want %s: %v", query, got, want, err)
		}
	}
}

func TestMigrateFromV58(t *testing.T) {
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "pichat.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, migration := range migrations[:58] {
		if _, err = db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(`
PRAGMA user_version=58;
INSERT INTO principals(id,kind,name,display_name,created_at) VALUES('u','human','me','Me',1);
INSERT INTO principals(id,kind,name,display_name,owner_id,created_at) VALUES('a','agent','bot','Bot','u',1);
INSERT INTO groups(id,kind,name,owner_id,created_at) VALUES('g','group','test','u',1);
INSERT INTO tasks(id,group_id,title,status,created_by,created_at,updated_by,updated_at) VALUES('t1','g','check','doing','u',1,'u',1);
INSERT INTO task_tidy(id,owner,agent,epoch,model,instruction,lang,state,created_at,updated_at,total) VALUES('j1','u','a',0,'m','','zh','running',1,1,1);
INSERT INTO task_tidy_items(job_id,pos,task_id,digest,state) VALUES('j1',1,'t1','d1','active');
`); err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	var summary, lease string
	var exp int64
	if err := db.QueryRow(`SELECT human_summary FROM live_tasks WHERE id='t1'`).Scan(&summary); err != nil || summary != "" {
		t.Fatalf("human_summary: %q %v", summary, err)
	}
	if _, err := db.Exec(`UPDATE task_tidy_items SET lease='l1',expires=9999 WHERE job_id='j1' AND pos=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE principals SET handoff_note_seq=1 WHERE id='a'`); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.QueryRow(`SELECT state,lease,expires FROM task_tidy_items WHERE job_id='j1' AND pos=1`).Scan(&state, &lease, &exp); err != nil || state != "queued" || lease != "" || exp != 0 {
		t.Fatalf("trigger failed to clear item lease: state=%q lease=%q exp=%d err=%v", state, lease, exp, err)
	}
}
