package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"nexcode/internal/store"
	"testing"
)

func TestEditorActivityIsOptionalAndStaffOnly(t *testing.T) {
	h, s := setup(t)
	_, owner := student(t, h, "Автор Правок", "ACTIVITY", "")
	teacher := staff(t, h, "teacher")
	exercise := func(kind string) int64 {
		t.Helper()
		var id int64
		if err := s.DB.QueryRow(`SELECT id FROM exercises WHERE kind=? LIMIT 1`, kind).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	counter := 0
	submit := func(exercise int64, mode, summary string) (int64, string) {
		t.Helper()
		counter++
		route := "submit"
		if mode == "run" {
			route = "run"
			summary = ""
		}
		body := fmt.Sprintf(`{"code":"print(%d)"%s}`, counter, summary)
		w := request(h, "POST", fmt.Sprintf("/api/exercises/%d/%s", exercise, route), body, owner)
		var job struct {
			ID     int64
			Status string
		}
		if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &job) != nil {
			t.Fatalf("submission rejected: %d %s", w.Code, w.Body)
		}
		return job.ID, job.Status
	}
	activityURL := func(id int64) string {
		return fmt.Sprintf("/api/teacher/submissions/%d/editor-activity", id)
	}
	read := func(id int64) *store.EditorActivity {
		t.Helper()
		w := request(h, "GET", activityURL(id), "", teacher)
		var result struct{ Activity *store.EditorActivity }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("activity response: %d %s", w.Code, w.Body)
		}
		return result.Activity
	}
	valid := `,"editor_activity":{"version":1,"edits":4,"pastes":1,"undos":1,"redos":0,"added_units":28,"removed_units":10,"active_seconds":2}`
	id, status := submit(exercise("python_review"), "check", valid)
	if status != "review" {
		t.Fatalf("manual work has changed status: %q", status)
	}
	got := read(id)
	if got == nil || got.Edits != 4 || got.Pastes != 1 || got.ActiveSeconds != 2 {
		t.Fatalf("unexpected summary: %+v", got)
	}
	if w := request(h, "GET", activityURL(id), "", owner); w.Code != 403 {
		t.Fatal("editor summary exposed to student")
	}
	if w := request(h, "GET", activityURL(id), "", nil); w.Code != 401 {
		t.Fatal("editor summary exposed to anonymous client")
	}
	for _, tt := range []struct {
		kind, mode, data string
	}{
		{"python_review", "check", ""},
		{"python_review", "check", `,"editor_activity":{"version":1,"edits":0,"pastes":1}`},
		{"python_review", "check", `,"editor_activity":{"version":1,"edits":1,"clipboard":"private"}`},
		{"python_review", "check", `,"editor_activity":true`},
		{"python", "run", valid},
		{"written", "check", valid},
	} {
		key, _ := submit(exercise(tt.kind), tt.mode, tt.data)
		if tt.mode == "run" {
			if w := request(h, "GET", activityURL(key), "", teacher); w.Code != 404 {
				t.Fatal("private run visible to teacher", w.Code)
			}
			continue
		}
		if got := read(key); got != nil {
			t.Errorf("ineligible or invalid summary saved for %s %s: %+v", tt.kind, tt.mode, got)
		}
	}
	if w := request(h, "GET", activityURL(99999), "", teacher); w.Code != 404 {
		t.Fatal("unknown submission must return 404")
	}
}
