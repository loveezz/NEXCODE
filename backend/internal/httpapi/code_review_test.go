package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"nexcode/internal/codereview"
	"strings"
	"testing"
)

func TestCodeReviewVisibleOnlyToReviewers(t *testing.T) {
	h, db := setupWithSimilarity(t, fakeExecutor{}, similarityPython(t), 4)
	_, learner := student(t, h, "Автор Кода", "REVIEW", "")
	teacher := staff(t, h, "teacher")
	admin := staff(t, h, "admin")

	exercise := func(kind string) int64 {
		t.Helper()
		var id int64
		if err := db.DB.QueryRow(`SELECT min(id) FROM exercises WHERE kind=?`, kind).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	python := exercise("python_review")
	automatic := exercise("python")
	written := exercise("written")
	setDifficulty := func(difficulty string) {
		t.Helper()
		if _, err := db.DB.Exec(`UPDATE exercises SET difficulty=? WHERE id=?`, difficulty, python); err != nil {
			t.Fatal(err)
		}
	}
	setDifficulty("Базовый")
	submit := func(eid int64, mode, code string) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"code": code})
		route := "submit"
		if mode == "run" {
			route = "run"
		}
		w := request(h, "POST", fmt.Sprintf("/api/exercises/%d/%s", eid, route), string(body), learner)
		var result struct{ ID int64 }
		if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.ID == 0 {
			t.Fatalf("submit: %d %s", w.Code, w.Body)
		}
		return result.ID
	}
	path := func(id int64) string {
		return fmt.Sprintf("/api/teacher/submissions/%d/code-review", id)
	}
	analyze := func(id int64) codereview.Report {
		t.Helper()
		w := request(h, "GET", path(id), "", admin)
		var analysis codereview.Report
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &analysis) != nil {
			t.Fatalf("analysis: %d %s", w.Code, w.Body)
		}
		return analysis
	}

	const sample = `from typing import Optional


def calculate(values: list[int]) -> int:
    """Суммирует значения.

    Args:
        values: числа.
    """
    if not isinstance(values, list):
        raise TypeError("values")
    try:
        with open("file.txt", encoding="UTF-8") as file:
            print(f"{file}")
    except (ValueError, TypeError):
        # Helper function
        return sum(1 for value in values if value > 0)
    return 0


if __name__ == "__main__":
    print(calculate([1, 2]))
`
	id := submit(python, "check", sample)
	for _, account := range []struct {
		cookie *http.Cookie
		status int
	}{{nil, http.StatusUnauthorized}, {learner, http.StatusForbidden}} {
		if w := request(h, "GET", path(id), "", account.cookie); w.Code != account.status {
			t.Fatalf("unauthorized access: %d %s", w.Code, w.Body)
		}
	}
	report := analyze(id)
	if report.Status != "analyzed" || report.Score != 110 || !report.ReviewSuggested || len(report.Findings) != 13 {
		t.Fatalf("unexpected analysis: %+v", report)
	}
	if doc := report.Findings[0]; doc.Points != 25 || len(doc.Lines) != 1 || doc.Lines[0] != 5 {
		t.Fatalf("unexpected docstring evidence: %+v", doc)
	}
	w := request(h, "GET", path(id), "", teacher)
	var teacherReport codereview.Report
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &teacherReport) != nil ||
		teacherReport.Status != report.Status || teacherReport.Score != report.Score {
		t.Fatalf("teacher review: %d %s", w.Code, w.Body)
	}
	const exactly50 = `"""Описание.

Returns:
    bool: результат.
"""
print(any([True]))
`
	if report := analyze(submit(python, "check", exactly50)); report.Score != 50 || report.ReviewSuggested {
		t.Fatalf("threshold must be strict: %+v", report)
	}
	automaticID := submit(automatic, "check", exactly50)
	if report := analyze(automaticID); report.Status != "analyzed" || report.Score != 50 {
		t.Fatalf("check with automated tests should also be analyzed: %+v", report)
	}
	if _, err := db.DB.Exec(`UPDATE exercises SET kind='written' WHERE id=?`, automatic); err != nil {
		t.Fatal(err)
	}
	if report := analyze(automaticID); report.Status != "analyzed" || report.Score != 50 {
		t.Fatalf("changing the exercise should preserve analysis for the old Python submission: %+v", report)
	}
	setDifficulty("Практика")
	if report := analyze(id); report.Score != 110 || report.ReviewSuggested {
		t.Fatalf("suggestion must be limited to basic exercises: %+v", report)
	}
	negative := analyze(submit(python, "check", "# print(42)\na=\"Args:\"\nfor i in range(len(a)):\n    print(a[i])\n"))
	if negative.Score != -80 || len(negative.Findings) != 4 {
		t.Fatalf("unexpected penalties: %+v", negative)
	}
	if invalid := analyze(submit(python, "check", "def broken(:")); invalid.Status != "insufficient_data" || invalid.Reason != "invalid_python" {
		t.Fatalf("syntax error should leave the manual review available: %+v", invalid)
	}
	if large := analyze(submit(python, "check", strings.Repeat("value = value + 1\n", 1500))); large.Status != "insufficient_data" || large.Reason != "ast_limit" {
		t.Fatalf("oversized AST should leave the manual review available: %+v", large)
	}
	if report := analyze(submit(written, "check", sample)); report.Status != "not_applicable" || report.Reason != "written_response" {
		t.Fatalf("written answer should skip Python analysis: %+v", report)
	}
	if w := request(h, "GET", path(submit(python, "run", sample)), "", teacher); w.Code != 404 {
		t.Fatalf("trial run visible to teacher: %d", w.Code)
	}

	if _, err := db.DB.Exec(`UPDATE exercises SET kind='python' WHERE id=?`, python); err != nil {
		t.Fatal(err)
	}
	if report := analyze(id); report.Status != "analyzed" {
		t.Fatalf("changing the exercise should preserve the original review type: %+v", report)
	}
	publicURL := fmt.Sprintf("/api/submissions/%d", id)
	w = request(h, "GET", publicURL, "", learner)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"superseded"`) ||
		strings.Contains(w.Body.String(), `"score"`) || strings.Contains(w.Body.String(), `"findings"`) {
		t.Fatalf("analysis leaked into the student's report: %d %s", w.Code, w.Body)
	}
	latest := submit(python, "check", sample)
	publicURL = fmt.Sprintf("/api/submissions/%d", latest)
	reviewURL := fmt.Sprintf("/api/teacher/submissions/%d/review", latest)
	if w := request(h, "PATCH", reviewURL, `{"status":"passed","feedback":"Зачтено"}`, admin); w.Code != http.StatusOK {
		t.Fatalf("admin decision failed: %d %s", w.Code, w.Body)
	}
	w = request(h, "GET", publicURL, "", learner)
	if !strings.Contains(w.Body.String(), `"status":"passed"`) || strings.Contains(w.Body.String(), `"findings"`) {
		t.Fatalf("unexpected result after teacher decision: %d %s", w.Code, w.Body)
	}
}
