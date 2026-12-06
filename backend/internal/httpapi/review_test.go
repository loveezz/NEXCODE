package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestRetryOfLatestPendingManualSubmission(t *testing.T) {
	for _, kind := range []string{"written", "python_review"} {
		t.Run(kind, func(t *testing.T) {
			h, db := setup(t)
			_, learner := student(t, h, "Автор Работы", "RETRIES", "")
			_, peer := student(t, h, "Другой Автор", "RETRIES", "")
			admin := staff(t, h, "admin")
			var exercise int64
			if err := db.DB.QueryRow(`SELECT min(id) FROM exercises WHERE kind=?`, kind).Scan(&exercise); err != nil {
				t.Fatal(err)
			}
			send := func(account *http.Cookie, code string) (int64, bool) {
				t.Helper()
				body, _ := json.Marshal(map[string]string{"code": code})
				w := request(h, "POST", fmt.Sprintf("/api/exercises/%d/submit", exercise), string(body), account)
				var response struct {
					ID     int64
					Reused bool
				}
				if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.ID == 0 {
					t.Fatalf("submit: %d %s", w.Code, w.Body)
				}
				return response.ID, response.Reused
			}
			first, _ := send(learner, "print(1)")
			// Existing manual submissions may predate the saved format column.
			if _, err := db.DB.Exec(`UPDATE submissions SET manual_review_kind='' WHERE id=?`, first); err != nil {
				t.Fatal(err)
			}
			if id, reused := send(learner, "print(1)"); !reused || id != first {
				t.Fatalf("pending retry created a new submission: %d", id)
			}
			if id, reused := send(peer, "print(1)"); reused || id == first {
				t.Fatal("submission was reused across students")
			}
			second, reused := send(learner, "print(2)")
			if reused || second == first {
				t.Fatal("an edited answer was treated as a retry")
			}
			newVersion, reused := send(learner, "print(1)")
			if reused || newVersion <= second {
				t.Fatal("returning to an earlier version should record a new attempt")
			}
			url := fmt.Sprintf("/api/teacher/submissions/%d/review", newVersion)
			if w := request(h, "PATCH", url, `{"status":"revision"}`, admin); w.Code != http.StatusOK {
				t.Fatalf("review: %d %s", w.Code, w.Body)
			}
			if id, reused := send(learner, "print(1)"); reused || id <= newVersion {
				t.Fatal("an answer sent back for revision must accept a new submission")
			}
		})
	}
}

func TestWrittenWorkNeedsTeacherReviewAndPreservesFeedback(t *testing.T) {
	h, s := setup(t)
	studentUser, cookie := student(t, h, "Автор Ответа", "REVIEW", "")
	teacher := staff(t, h, "teacher")
	var eid int64
	s.DB.QueryRow(`SELECT id FROM exercises WHERE kind='written' ORDER BY id LIMIT 1`).Scan(&eid)
	url := fmt.Sprintf("/api/exercises/%d/submit", eid)
	w := request(h, "POST", url, `{"code":"Мой алгоритм из семи шагов"}`, cookie)
	if w.Code != 202 {
		t.Fatal(w.Body)
	}
	var job struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	json.Unmarshal(w.Body.Bytes(), &job)
	if job.Status != "review" {
		t.Fatal("written work automatically graded")
	}
	reviewURL := fmt.Sprintf("/api/teacher/submissions/%d/review", job.ID)
	if w = request(h, "PATCH", reviewURL, `{"status":"passed","feedback":"ok"}`, cookie); w.Code != 403 {
		t.Fatal("student reviewed own answer")
	}
	if w = request(h, "PATCH", reviewURL, `{"status":"revision","feedback":"Добавьте таблицу"}`, teacher); w.Code != 200 {
		t.Fatal(w.Body)
	}
	exercises, _ := s.Exercises(studentUser.ID)
	found := false
	for _, exercise := range exercises {
		if exercise.ID == eid {
			found = exercise.Status == "revision"
		}
	}
	if !found {
		t.Fatal("revision not reflected in progress")
	}
	if w = request(h, "PATCH", reviewURL, `{"status":"passed","feedback":"Зачтено"}`, teacher); w.Code != 409 {
		t.Fatal("returned version could be regraded")
	}
	w = request(h, "POST", url, `{"code":"Таблица добавлена"}`, cookie)
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &job) != nil {
		t.Fatal(w.Body)
	}
	reviewURL = fmt.Sprintf("/api/teacher/submissions/%d/review", job.ID)
	if w = request(h, "PATCH", reviewURL, `{"status":"passed","feedback":"Зачтено"}`, teacher); w.Code != 200 {
		t.Fatal(w.Body)
	}
	exercises, _ = s.Exercises(studentUser.ID)
	for _, exercise := range exercises {
		if exercise.ID == eid && exercise.Status != "passed" {
			t.Fatal("acceptance not reflected")
		}
	}
	w = request(h, "GET", fmt.Sprintf("/api/submissions/%d", job.ID), "", cookie)
	var result struct {
		Status string `json:"status"`
		Report struct {
			Feedback string `json:"feedback"`
		} `json:"report"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if result.Status != "passed" || result.Report.Feedback != "Зачтено" {
		t.Fatal(w.Body)
	}
	if w = request(h, "POST", fmt.Sprintf("/api/exercises/%d/run", eid), `{"code":"answer"}`, cookie); w.Code != 400 {
		t.Fatal("written work executed as Python")
	}
}

func TestShippedCatalogAcceptedByExerciseValidation(t *testing.T) {
	_, s := setup(t)
	exercises, err := s.Exercises(0)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, exercise := range exercises {
		if err = validateExercise(&exercise); err != nil {
			t.Fatalf("%s: %v", exercise.Title, err)
		}
		counts[exercise.Kind]++
	}
	if counts["written"] != 7 || counts["image"] != 6 || counts["python"] != 45 || counts["python_review"] != 14 {
		t.Fatal(counts)
	}
}

func TestReviewUsesFormatAtSubmissionTime(t *testing.T) {
	h, s := setup(t)
	u, cookie := student(t, h, "Автор Работы", "FORMAT", "")
	teacher := staff(t, h, "teacher")
	var eid int64
	if err := s.DB.QueryRow(`SELECT id FROM exercises WHERE kind='python_review' LIMIT 1`).Scan(&eid); err != nil {
		t.Fatal(err)
	}
	submit := request(h, "POST", fmt.Sprintf("/api/exercises/%d/submit", eid), `{"code":"print(1)"}`, cookie)
	var manual struct{ ID int64 }
	if submit.Code != 202 || json.Unmarshal(submit.Body.Bytes(), &manual) != nil {
		t.Fatal(submit.Body)
	}
	if _, err := s.DB.Exec(`UPDATE exercises SET kind='python' WHERE id=?`, eid); err != nil {
		t.Fatal(err)
	}
	review := func(id int64) int {
		return request(h, "PATCH", fmt.Sprintf("/api/teacher/submissions/%d/review", id), `{"status":"passed"}`, teacher).Code
	}
	if status := review(manual.ID); status != 200 {
		t.Errorf("teacher could not finish pending review: %d", status)
	}
	res, err := s.DB.Exec(`INSERT INTO submissions(user_id,exercise_id,code,mode,status,report) VALUES(?,?,'print(1)','check','failed','{"total":3,"passed":0}')`, u.ID, eid)
	if err != nil {
		t.Fatal(err)
	}
	autoID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE exercises SET kind='python_review' WHERE id=?`, eid); err != nil {
		t.Fatal(err)
	}
	if status := review(autoID); status != 400 {
		t.Errorf("automatic result accepted for manual review: %d", status)
	}
}
