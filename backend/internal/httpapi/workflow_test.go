package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func workflowJSON[T any](t *testing.T, response *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var result T
	if response.Code != status || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("expected HTTP %d, got %d %s", status, response.Code, response.Body)
	}
	return result
}

func TestPlatformVisitHistoryUsesExistingSession(t *testing.T) {
	h, _ := setup(t)
	account, learner := student(t, h, "Посетитель Платформы", "ИСТОРИЯ", "")
	teacher := staff(t, h, "teacher")
	const path = "/api/auth/visit"
	visit := fmt.Sprintf(`{"visit_id":%q}`, uuid.NewString())
	for _, check := range []struct {
		cookie *http.Cookie
		status int
	}{{nil, 401}, {teacher, 403}} {
		if w := request(h, "POST", path, visit, check.cookie); w.Code != check.status {
			t.Fatalf("visit without student access: %d %s", w.Code, w.Body)
		}
	}
	if w := request(h, "POST", path, `{"visit_id":"invalid"}`, learner); w.Code != 400 {
		t.Fatal("invalid visit accepted", w.Code)
	}
	for _, body := range []string{visit, visit, fmt.Sprintf(`{"visit_id":%q}`, uuid.NewString())} {
		if w := request(h, "POST", path, body, learner); w.Code != 200 {
			t.Fatalf("recording visit: %d %s", w.Code, w.Body)
		}
	}
	journal := fmt.Sprintf("/api/teacher/login-events?student_id=%d", account.ID)
	type events struct {
		Events []struct {
			Type      string `json:"event_type"`
			CreatedAt string `json:"created_at"`
			Group     string `json:"group_name"`
		}
	}
	result := workflowJSON[events](t, request(h, "GET", journal, "", teacher), 200)
	if len(result.Events) != 3 || result.Events[0].Type != "visit" || result.Events[1].Type != "visit" || result.Events[2].Type != "login" {
		t.Fatalf("incorrect journal: %+v", result)
	}
	for _, event := range result.Events {
		if event.Group != account.GroupName || event.CreatedAt == "" {
			t.Fatalf("missing visit metadata: %+v", event)
		}
	}
	me := workflowJSON[struct {
		LastLoginAt string `json:"last_login_at"`
	}](t, request(h, "GET", "/api/auth/me", "", learner), 200)
	if me.LastLoginAt != account.LastLoginAt {
		t.Fatal("a visit changed the last login time")
	}
}

func TestSeparateRunAndSubmissionWithExecutionReport(t *testing.T) {
	handler, db := setupWithSimilarity(t, &timedPilotExecutor{jobs: map[string]pilotExecution{}}, "", 4)
	_, learner := student(t, handler, "Автор Программы", "РАБОТА", "")
	teacher := staff(t, handler, "teacher")
	exercise := exerciseOfKind(t, db, "python")
	if _, err := db.DB.Exec(`UPDATE exercises SET tests=? WHERE id=?`, `{"stdin":"","stdout":"42"}`, exercise); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/exercises/%d", exercise)
	const body = `{"code":"print(42)"}`
	type attempt struct{ ID int64 }
	run := workflowJSON[attempt](t, request(handler, "POST", path+"/run", body, learner), 202)
	runURL := fmt.Sprintf("/api/submissions/%d", run.ID)
	type result struct {
		Status string
		Report struct {
			RunID  int64 `json:"run_id"`
			Passed int
			Review string
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		r := workflowJSON[result](t, request(handler, "GET", runURL, "", learner), 200)
		if r.Status == "passed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution did not pass: %+v", r)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if w := request(handler, "GET", runURL, "", teacher); w.Code != 404 {
		t.Fatal("private run is available to teacher", w.Code)
	}
	sent := workflowJSON[attempt](t, request(handler, "POST", path+"/submit", body, learner), 202)
	report := workflowJSON[result](t, request(handler, "GET", fmt.Sprintf("/api/submissions/%d", sent.ID), "", teacher), 200)
	if report.Status != "review" || report.Report.Passed != 1 || report.Report.RunID != run.ID || report.Report.Review != "pending" {
		t.Fatalf("incorrect teacher report: %+v", report)
	}
	if w := request(handler, "PATCH", fmt.Sprintf("/api/teacher/submissions/%d/review", sent.ID), `{"status":"passed"}`, teacher); w.Code != 200 {
		t.Fatal(w.Body)
	}
	type grade struct {
		Returns int
		Grade   int
	}
	if got := workflowJSON[grade](t, request(handler, "GET", path+"/review", "", learner), 200); got.Grade != 5 || got.Returns != 0 {
		t.Fatalf("first-try grade: %+v", got)
	}

}

func TestImageFormatsAndGradeFloor(t *testing.T) {
	h, db := setup(t)
	account, learner := student(t, h, "Автор Схемы", "СХЕМЫ", "")
	_, peer := student(t, h, "Другой Студент", "ДРУГАЯ", "")
	teacher := staff(t, h, "teacher")
	eid := exerciseOfKind(t, db, "image")
	submit := fmt.Sprintf("/api/exercises/%d/submit", eid)
	state := fmt.Sprintf("/api/exercises/%d/review", eid)
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var pngBytes, jpgBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBytes, img, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRjQAAABXRUJQVlA4ICgAAACQAQCdASoCAAIAAUAmJYgCdLoAA5gA/u/9w+SR6uY6D90bF1tE4AAA")
	if err != nil {
		t.Fatal(err)
	}
	if w := request(h, "POST", submit, "<svg/>", learner); w.Code != 400 {
		t.Fatal("unsupported image accepted", w.Code)
	}
	if w := request(h, "POST", submit, string(make([]byte, maxImageBytes+1)), learner); w.Code != 413 {
		t.Fatal("oversized upload accepted", w.Code)
	}
	type gradeState struct {
		Returns      int
		MaxGrade     int `json:"max_grade"`
		Grade        int
		ReturnReason string `json:"return_reason"`
	}
	for i, format := range []struct {
		data []byte
		mime string
	}{
		{pngBytes.Bytes(), "image/png"}, {jpgBytes.Bytes(), "image/jpeg"}, {webp, "image/webp"},
		{pngBytes.Bytes(), "image/png"}, {jpgBytes.Bytes(), "image/jpeg"},
	} {
		out := workflowJSON[struct{ ID int64 }](t, request(h, "POST", submit, string(format.data), learner), 202)
		imageURL := fmt.Sprintf("/api/submissions/%d/image", out.ID)
		for _, reader := range []*http.Cookie{learner, teacher} {
			w := request(h, "GET", imageURL, "", reader)
			if w.Code != 200 || w.Header().Get("Content-Type") != format.mime || !bytes.Equal(format.data, w.Body.Bytes()) {
				t.Fatalf("image %s: HTTP %d", format.mime, w.Code)
			}
		}
		if w := request(h, "GET", imageURL, "", peer); w.Code != 404 {
			t.Fatal("another student accessed attachment", w.Code)
		}
		review := fmt.Sprintf("/api/teacher/submissions/%d/review", out.ID)
		action := `{"status":"revision","feedback":"Уточните переход"}`
		expectedReturns := i + 1
		if i == 4 {
			action = `{"status":"passed"}`
			expectedReturns = 4
		}
		responses := make(chan int, 2)
		for range 2 {
			go func() { responses <- request(h, "PATCH", review, action, teacher).Code }()
		}
		for range 2 {
			if status := <-responses; status != 200 {
				t.Fatalf("review HTTP %d", status)
			}
		}
		got := workflowJSON[gradeState](t, request(h, "GET", state, "", learner), 200)
		if got.Returns != expectedReturns || got.MaxGrade != max(2, 5-expectedReturns) || got.ReturnReason == "" || (i == 4 && got.Grade != 2) {
			t.Fatalf("inconsistent grade after attempt %d: %+v", i, got)
		}
	}
	_, learner = loginStudent(t, h, account.Login, account.Login)
	if got := workflowJSON[gradeState](t, request(h, "GET", state, "", learner), 200); got.Returns != 4 || got.Grade != 2 {
		t.Fatalf("grade lost after login: %+v", got)
	}
}

func TestGroupAuthorizationPasswordsAndPresence(t *testing.T) {
	h, db := setup(t)
	account, learner := student(t, h, "Яковлев Иван", "ГРУППА А", "")
	_, otherSession := loginStudent(t, h, account.Login, account.Login)
	other, peer := student(t, h, "Алексеев Олег", "ГРУППА Б", "")
	teacher := staff(t, h, "teacher")
	admin := staff(t, h, "admin")
	var groupA, groupB int64
	if err := db.DB.QueryRow(`SELECT id FROM groups WHERE name=?`, account.GroupName).Scan(&groupA); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow(`SELECT id FROM groups WHERE name=?`, other.GroupName).Scan(&groupB); err != nil {
		t.Fatal(err)
	}
	eid := exerciseOfKind(t, db, "python")
	var lab int64
	if err := db.DB.QueryRow(`SELECT lab_id FROM exercises WHERE id=?`, eid).Scan(&lab); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE labs SET group_id=? WHERE id=?`, groupA, lab); err != nil {
		t.Fatal(err)
	}
	task := fmt.Sprintf("/api/exercises/%d", eid)
	clock := fmt.Sprintf("/api/labs/%d/clock", lab)
	heartbeat := fmt.Sprintf(`{"tab":%q,"exercise_id":%d,"visible":true}`, uuid.NewString(), eid)
	for _, call := range []struct{ method, path, body string }{
		{"GET", task, ""}, {"GET", task + "/draft", ""}, {"PUT", task + "/draft", `{"code":"print(1)"}`},
		{"POST", task + "/run", `{"code":"print(1)"}`}, {"POST", task + "/submit", `{"code":"print(1)"}`},
		{"GET", task + "/review", ""}, {"POST", clock, heartbeat},
	} {
		if w := request(h, call.method, call.path, call.body, peer); w.Code != 404 {
			t.Fatalf("cross-group %s %s: %d", call.method, call.path, w.Code)
		}
	}
	if w := request(h, "POST", clock, heartbeat, learner); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := request(h, "POST", clock, heartbeat[:len(heartbeat)-1]+`,"elapsed_ms":1000000}`, learner); w.Code != 400 {
		t.Fatal("client changed timer", w.Code)
	}
	pulse := fmt.Sprintf(`{"tab":%q,"user_id":%d,"visible":true,"seq":1}`, uuid.NewString(), account.ID)
	if w := request(h, "POST", "/api/auth/presence", pulse, learner); w.Code != 200 {
		t.Fatal(w.Body)
	}
	type studentStatus struct {
		User     struct{ ID int64 }
		Online   bool
		Progress []struct {
			ExerciseID int64 `json:"exercise_id"`
			Status     string
		}
	}
	list := workflowJSON[[]studentStatus](t, request(h, "GET", "/api/teacher/students", "", teacher), 200)
	if len(list) != 2 || list[0].User.ID != other.ID || list[0].Online || !list[1].Online {
		t.Fatalf("attendance order or presence: %+v", list)
	}
	seen := false
	for _, p := range list[1].Progress {
		if p.ExerciseID == eid && p.Status == "in_progress" {
			seen = true
		}
	}
	if !seen {
		t.Fatal("opening exercise did not record activity")
	}
	list = workflowJSON[[]studentStatus](t, request(h, "GET", "/api/teacher/students?group=ГРУППА%20А", "", teacher), 200)
	if len(list) != 1 || list[0].User.ID != account.ID {
		t.Fatal("teacher group filter failed")
	}

	groupURL := fmt.Sprintf("/api/admin/students/%d/group", account.ID)
	groupBody := fmt.Sprintf(`{"group_id":%d}`, groupB)
	for _, who := range []*http.Cookie{learner, teacher} {
		if w := request(h, "PUT", groupURL, groupBody, who); w.Code != 403 {
			t.Fatal("unauthorized group move", w.Code)
		}
	}
	change := fmt.Sprintf(`{"current_password":%q,"new_password":"my-secure-password","confirm_password":"my-secure-password"}`, account.Login)
	if w := request(h, "PUT", "/api/auth/password", change, learner); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := request(h, "GET", "/api/auth/me", "", otherSession); w.Code != 401 {
		t.Fatal("old device session remained", w.Code)
	}
	var hash string
	if err := db.DB.QueryRow(`SELECT password_hash FROM student_credentials WHERE user_id=?`, account.ID).Scan(&hash); err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte("my-secure-password")) != nil {
		t.Fatal("student password was not hashed", err)
	}
	if w := request(h, "POST", "/api/auth/login", credentials(account.Login, account.Login), nil); w.Code != 401 {
		t.Fatal("initial password was still valid")
	}
	if w := request(h, "PUT", groupURL, groupBody, admin); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := request(h, "GET", "/api/auth/me", "", learner); w.Code != 401 {
		t.Fatal("group change did not revoke existing sessions")
	}
	moved, learner := loginStudent(t, h, account.Login, "my-secure-password")
	if moved.GroupName != other.GroupName || moved.ID != account.ID || moved.InitialPassword {
		t.Fatalf("group change lost account: %+v", moved)
	}
	if w := request(h, "GET", task, "", learner); w.Code != 404 {
		t.Fatal("old group still accessible")
	}
	reset := fmt.Sprintf("/api/admin/students/%d/reset-password", account.ID)
	if w := request(h, "POST", reset, "{}", teacher); w.Code != 403 {
		t.Fatal("teacher was allowed to reset password")
	}
	if w := request(h, "POST", reset, "{}", admin); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := request(h, "GET", "/api/auth/me", "", learner); w.Code != 401 {
		t.Fatal("password reset did not revoke existing sessions")
	}
	moved, _ = loginStudent(t, h, account.Login, account.Login)
	if !moved.InitialPassword {
		t.Fatal("missing initial password prompt")
	}
}

func TestVisibleTabsAndSessionReplacement(t *testing.T) {
	h, db := setup(t)
	a, c := student(t, h, "Тест Первый", "384", "")
	b, _ := student(t, h, "Тест Второй", "384", "")
	_, device := loginStudent(t, h, a.Login, a.Login)
	teacher := staff(t, h, "teacher")
	tab, other := uuid.NewString(), uuid.NewString()
	pulse := func(cookie *http.Cookie, tab string, seq int, visible bool, status int) {
		t.Helper()
		body := fmt.Sprintf(`{"tab":%q,"user_id":%d,"visible":%t,"seq":%d}`, tab, a.ID, visible, seq)
		if w := request(h, "POST", "/api/auth/presence", body, cookie); w.Code != status {
			t.Fatalf("presence %d %s", w.Code, w.Body)
		}
	}
	check := func(want bool) {
		t.Helper()
		_, online, err := db.StudentActivity()
		if err != nil || online[a.ID] != want {
			t.Fatalf("online=%v, expected %v, error %v", online, want, err)
		}
	}
	check(false)
	pulse(teacher, tab, 1, true, 403)
	pulse(c, tab, 1, true, 200)
	pulse(c, other, 1, true, 200)
	pulse(c, tab, 3, false, 200)
	check(true)
	pulse(c, other, 2, false, 200)
	pulse(c, tab, 2, true, 200)
	check(false)
	pulse(c, tab, 4, true, 200)
	if _, err := db.DB.Exec("UPDATE presence_tabs SET seen_ms=seen_ms-16000"); err != nil {
		t.Fatal(err)
	}
	check(false)
	pulse(c, tab, 5, true, 200)
	if w := request(h, "POST", "/api/auth/login", credentials(b.Login, "wrong"), c); w.Code != 401 {
		t.Fatal(w.Body)
	}
	check(true)
	if w := request(h, "POST", "/api/auth/login", credentials(b.Login, b.Login), c); w.Code != 200 {
		t.Fatal(w.Body)
	}
	check(false)
	pulse(c, tab, 6, true, 401)
	pulse(device, other, 1, true, 200)
	check(true)
	if w := request(h, "POST", "/api/auth/logout", "{}", device); w.Code != 200 {
		t.Fatal(w.Body)
	}
	check(false)
	journal := workflowJSON[struct {
		Events []struct {
			Type string `json:"event_type"`
		}
	}](t, request(h, "GET", fmt.Sprintf("/api/teacher/login-events?student_id=%d", a.ID), "", teacher), 200)
	if len(journal.Events) != 4 || journal.Events[0].Type != "logout" || journal.Events[1].Type != "switch" {
		t.Fatalf("session events: %+v", journal)
	}
}

func TestExerciseSubmissionTimeAndJournal(t *testing.T) {
	h, db := setup(t)
	a, c := student(t, h, "Тест Сдачи", "384", "")
	teacher := staff(t, h, "teacher")
	eid := exerciseOfKind(t, db, "written")
	e, err := db.Exercise(eid)
	if err != nil {
		t.Fatal(err)
	}
	heartbeat := fmt.Sprintf(`{"tab":%q,"exercise_id":%d,"visible":true}`, uuid.NewString(), eid)
	for range 2 {
		if w := request(h, "POST", fmt.Sprintf("/api/labs/%d/clock", e.LabID), heartbeat, c); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	if _, err = db.DB.Exec("UPDATE lab_time SET last_tick_ms=last_tick_ms-3200"); err != nil {
		t.Fatal(err)
	}
	submit := func(answer string) int64 {
		t.Helper()
		return workflowJSON[struct{ ID int64 }](t, request(h, "POST", fmt.Sprintf("/api/exercises/%d/submit", eid), fmt.Sprintf(`{"code":%q}`, answer), c), 202).ID
	}
	read := func(id int64) int64 {
		t.Helper()
		data := workflowJSON[struct {
			Report struct {
				Elapsed int64 `json:"exercise_elapsed_ms"`
			}
		}](t, request(h, "GET", fmt.Sprintf("/api/submissions/%d", id), "", teacher), 200)
		return data.Report.Elapsed
	}
	first := submit("Ответ")
	initial := read(first)
	if initial < 3200 {
		t.Fatal("last active interval was lost", initial)
	}
	if _, err = db.DB.Exec("UPDATE lab_time SET elapsed_ms=elapsed_ms+5000,last_tick_ms=last_tick_ms-20000"); err != nil {
		t.Fatal(err)
	}
	if submit("Ответ") != first || read(first) != initial {
		t.Fatal("duplicate changed time")
	}
	prog, err := db.StudentProgress()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range prog[a.ID] {
		if p.ID == eid {
			found = p.ElapsedMS == initial+5000 && p.SubmittedMS != nil && *p.SubmittedMS == initial
		}
	}
	if !found {
		t.Fatal("progress needs both current and submitted time")
	}
	next := submit("Новый ответ")
	if next == first || read(next) != initial+5000 || read(first) != initial {
		t.Fatal("incorrect resubmission time or expired interval credited")
	}
	journal := workflowJSON[struct {
		Events []struct {
			Type  string `json:"event_type"`
			Title string `json:"exercise_title"`
			SID   int64  `json:"submission_id"`
		}
	}](t, request(h, "GET", fmt.Sprintf("/api/teacher/login-events?student_id=%d", a.ID), "", teacher), 200)
	if len(journal.Events) != 4 || journal.Events[0].SID != next || journal.Events[1].SID != first || journal.Events[2].Type != "exercise_open" || journal.Events[2].Title != e.Title {
		t.Fatalf("exercise events: %+v", journal)
	}
}
