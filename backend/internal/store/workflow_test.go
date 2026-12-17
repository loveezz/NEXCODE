package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestLabClockCountsOneTabAndSavesProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.DB.Close() }()
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := s.DB.Exec(`INSERT INTO groups(name) VALUES('01');
		INSERT INTO users(id,full_name,group_name,role) VALUES(1,'STUDENT','01','student');
		INSERT INTO labs(id,title,description,position) VALUES(10,'Lab','',1);
		INSERT INTO sessions(id,user_id,kind,expires,created_at) VALUES('a',1,'student',unixepoch()+3600,'now'),('b',1,'student',unixepoch()+3600,'now');`); err != nil {
		t.Fatal(err)
	}
	check := func(session, tab string, elapsed time.Duration, visible bool, want int64, active bool) {
		t.Helper()
		got, err := s.TickLab(context.Background(), 1, 10, 0, session, tab, "", visible, now.Add(elapsed))
		if err != nil || got.ElapsedMS != want || got.Active != active {
			t.Fatalf("%s at %s: got %+v (%v), expected %d, active=%t", tab, elapsed, got, err, want, active)
		}
	}
	check("a", "first", 0, true, 0, true)
	check("a", "second", 2*time.Second, true, 0, false)
	check("b", "third", 3*time.Second, true, 0, false)
	check("a", "first", 5*time.Second, true, 5000, true)
	check("a", "first", 5*time.Second, true, 5000, true)
	check("a", "first", 6*time.Second, false, 6000, false)
	check("a", "first", 7*time.Second, false, 6000, false)
	check("b", "third", 9*time.Second, true, 6000, true)
	check("a", "second", 25*time.Second, true, 6000, true)
	check("b", "third", 26*time.Second, false, 6000, false)
	check("a", "second", 28*time.Second, false, 9000, false)
	s.DB.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	check("b", "third", 40*time.Second, true, 9000, true)
	if _, err := s.DB.Exec(`DELETE FROM sessions WHERE id='b'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.TickLab(context.Background(), 1, 10, 0, "b", "third", "", true, now); !errors.Is(err, ErrInactiveSession) {
		t.Fatal("revoked session still active", err)
	}
	check("a", "first", 42*time.Second, true, 9000, true)
}

func TestExerciseClocksKeepSeparateTimesAndOneActiveLabLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.DB.Close() }()
	if _, err := s.DB.Exec(`INSERT INTO users(id,full_name,group_name,role) VALUES(1,'STUDENT','01','student');
		INSERT INTO labs(id,title,description,position) VALUES(10,'Lab','',1);
		INSERT INTO exercises(id,lab_id,title,statement,template,tests) VALUES(11,10,'First','','',''),(12,10,'Second','','','');
		INSERT INTO lab_time(user_id,lab_id,elapsed_ms,started_at) VALUES(1,10,20000,'before exercise clocks');
		INSERT INTO sessions(id,user_id,kind,expires,created_at) VALUES('a',1,'student',unixepoch()+3600,'now');`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	check := func(exercise int64, tab string, offset time.Duration, visible bool, want int64, active bool) {
		t.Helper()
		got, err := s.TickLab(context.Background(), 1, 10, exercise, "a", tab, "", visible, now.Add(offset))
		if err != nil || got.ElapsedMS != want || got.Active != active {
			t.Fatalf("exercise %d at %s: got %+v (%v), expected %d, active=%t", exercise, offset, got, err, want, active)
		}
	}
	check(11, "first", 0, true, 0, true)
	check(12, "second", 2*time.Second, true, 0, false)
	check(11, "first", 5*time.Second, false, 5000, false)
	check(12, "second", 6*time.Second, true, 0, true)
	check(11, "first", 7*time.Second, true, 5000, false)
	check(12, "second", 10*time.Second, false, 4000, false)
	check(0, "lab", 11*time.Second, true, 29000, true)
	check(0, "lab", 12*time.Second, false, 30000, false)
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	check(11, "first", 13*time.Second, true, 5000, true)
	if _, err := s.DB.Exec(`UPDATE lab_time SET last_tick_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)-1000 WHERE owner_session='a';
		DELETE FROM sessions WHERE id='a';`); err != nil {
		t.Fatal(err)
	}
	progress, err := s.StudentProgress()
	if err != nil {
		t.Fatal(err)
	}
	exercises := progress[1]
	if len(exercises) != 2 || exercises[0].ElapsedMS < 6000 || exercises[0].ElapsedMS > 20000 || exercises[1].ElapsedMS != 4000 {
		t.Fatalf("incorrect exercise totals after logout: %+v", exercises)
	}
	labs, _, err := s.StudentActivity()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := labs[1][0].ElapsedMS, exercises[0].ElapsedMS+exercises[1].ElapsedMS+21000; got != want {
		t.Fatalf("lab total %d, expected %d", got, want)
	}
}

func TestPasswordMigrationPreservesV2ProfilesAndPendingRoster(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`DELETE FROM settings WHERE key='student_passwords_v1';
		INSERT INTO groups(id,name) VALUES(1,'01');
		INSERT INTO invite_codes(group_id,code,full_name) VALUES(1,'PENDING','NEW STUDENT'),(1,'ADOPTED','EXISTING STUDENT');
		INSERT INTO users(id,full_name,group_name,role) VALUES(42,'EXISTING STUDENT','01','student');
		INSERT INTO sessions(id,user_id,kind,expires,created_at) VALUES('old-session',42,'student',unixepoch()+3600,'now');`); err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	u, err := s.User(42)
	if err != nil || u.Login != "42" || !u.InitialPassword || u.InviteCodeID == nil || u.GroupName != "01" {
		t.Fatalf("old student lost: %+v %v", u, err)
	}
	for _, login := range []string{"42", "PENDING"} {
		var hash string
		if err = s.DB.QueryRow(`SELECT password_hash FROM student_credentials WHERE login=?`, login).Scan(&hash); err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(login)) != nil {
			t.Fatalf("missing bcrypt credentials for %s: %v", login, err)
		}
	}
	var sessions, students int
	if err = s.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions),(SELECT COUNT(*) FROM users WHERE role='student')`).Scan(&sessions, &students); err != nil || sessions != 0 || students != 2 {
		t.Fatalf("migration: sessions=%d students=%d %v", sessions, students, err)
	}
}

func TestExistingDiagramExerciseUsesImagesWithoutLosingDraft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagram.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const template = "flowchart TD\n  A --> B"
	_, err = s.DB.Exec(`DELETE FROM settings WHERE key='diagram_images_v1';
		INSERT INTO groups(name) VALUES('DIAGRAM');
		INSERT INTO users(id,full_name,group_name,role) VALUES(1,'DIAGRAM STUDENT','DIAGRAM','student');
		INSERT INTO labs(id,title,description,position) VALUES(1,'Lab','',1);
		INSERT INTO exercises(id,lab_id,title,statement,template,tests,kind) VALUES(1,1,'Diagram','Custom statement',?,'','written');
		INSERT INTO drafts(user_id,exercise_id,code,updated_at) VALUES(1,1,'original text','one');`, template)
	if err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	e, err := s.Exercise(1)
	if err != nil || e.Kind != "image" || e.Statement != "Custom statement" || e.Template != template {
		t.Fatalf("diagram migration changed exercise data: %+v %v", e, err)
	}
	var code string
	if err := s.DB.QueryRow(`SELECT code FROM drafts WHERE exercise_id=1`).Scan(&code); err != nil || code != "original text" {
		t.Fatalf("legacy draft lost: %q %v", code, err)
	}
}
