package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"nexcode/internal/codesim"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func similarityPython(t *testing.T) string {
	t.Helper()
	for _, name := range []string{os.Getenv("CODE_SIMILARITY_PYTHON"), "python3", "python"} {
		if name != "" && exec.Command(name, "-I", "-S", "-c", "import sys; sys.exit(sys.version_info[:2] != (3, 12))").Run() == nil {
			path, err := exec.LookPath(name)
			if err == nil {
				return path
			}
		}
	}
	t.Skip("CPython 3.12 is required")
	return ""
}

func TestSeparateSimilaritySignal(t *testing.T) {
	h, s := setupWithSimilarity(t, fakeExecutor{}, similarityPython(t), 4)
	_, alice := student(t, h, "Первая Работа", "PILOT", "")
	_, bob := student(t, h, "Вторая Работа", "PILOT", "")
	teacher := staff(t, h, "teacher")
	var firstTask, secondTask int64
	if err := s.DB.QueryRow(`SELECT min(id),max(id) FROM exercises WHERE kind='python_review'`).Scan(&firstTask, &secondTask); err != nil {
		t.Fatal(err)
	}
	code := "def total(items):\n    answer = 0\n    for item in items:\n        if item > 5:\n            answer += item\n    return answer\nprint(total([1, 8, 9]))\n"
	submit := func(who *http.Cookie, task int64, code string) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"code": code})
		w := request(h, "POST", fmt.Sprintf("/api/exercises/%d/submit", task), string(body), who)
		var out struct{ ID int64 }
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("submit failed: %d %s", w.Code, w.Body)
		}
		return out.ID
	}
	path := func(id int64) string { return fmt.Sprintf("/api/teacher/submissions/%d/similarity", id) }
	read := func(id int64) codesim.Result {
		t.Helper()
		w := request(h, "GET", path(id), "", teacher)
		var out codesim.Result
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("similarity failed: %d %s", w.Code, w.Body)
		}
		return out
	}
	a := submit(alice, firstTask, code)
	b := submit(bob, firstTask, strings.ReplaceAll(code, "answer", "running_sum"))
	other := submit(bob, secondTask, code)
	same := submit(alice, firstTask, code)
	tooShort := submit(bob, secondTask, "x = 1")
	wait := func(id int64, status string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if read(id).Status == status {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("similarity did not reach %s", status)
	}
	for _, id := range []int64{a, b, other, same} {
		wait(id, "analyzed")
	}
	wait(tooShort, "insufficient_data")
	result := read(a)
	if result.Compared != 1 || len(result.Matches) != 1 || result.Matches[0].SubmissionID != b ||
		result.Matches[0].Jaccard != 1 || result.Version != codesim.Version {
		t.Fatalf("unexpected scoped match: %+v", result)
	}
	if w := request(h, "GET", path(b), "", alice); w.Code != 403 {
		t.Fatal("student can access another student's comparison")
	}
	if w := request(h, "GET", path(a), "", nil); w.Code != 401 {
		t.Fatal("anonymous comparison was served")
	}
	w := request(h, "GET", fmt.Sprintf("/api/submissions/%d", a), "", alice)
	if !strings.Contains(w.Body.String(), `"status":"review"`) || strings.Contains(w.Body.String(), "fingerprints") {
		t.Fatal("similarity leaked into grading")
	}
}
