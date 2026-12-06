package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"nexcode/internal/codereview"
	"strings"
	"time"
)

func (a *API) codeReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var code, mode, kind, difficulty, rawReport string
	err := a.Store.DB.QueryRowContext(ctx, `SELECT s.code,s.mode,
		COALESCE(NULLIF(s.manual_review_kind,''),e.kind),e.difficulty,s.report
		FROM submissions s JOIN exercises e ON e.id=s.exercise_id WHERE s.id=? AND s.private_run=0`, id(r)).
		Scan(&code, &mode, &kind, &difficulty, &rawReport)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusNotFound, "Отправка не найдена")
		return
	}
	var submission struct {
		Review string `json:"review"`
	}
	if err != nil || json.Unmarshal([]byte(rawReport), &submission) != nil {
		fail(w, http.StatusServiceUnavailable, "Не удалось прочитать отправку")
		return
	}
	if mode != "check" && mode != "review" {
		write(w, http.StatusOK, codereview.Report{Status: "not_applicable"})
		return
	}
	// An automatic check was submitted as Python, even if the exercise was
	// subsequently edited. Manual reviews include written answers as well.
	if submission.Review != "" && kind != "python_review" && kind != "python" {
		write(w, http.StatusOK, codereview.Report{Status: "not_applicable", Reason: "written_response"})
		return
	}
	if a.codeReviewPython == "" {
		fail(w, http.StatusServiceUnavailable, "Анализ кода временно недоступен")
		return
	}
	select {
	case a.codeReviewSlot <- struct{}{}:
		defer func() { <-a.codeReviewSlot }()
	case <-ctx.Done():
		fail(w, http.StatusServiceUnavailable, "Анализ кода временно недоступен")
		return
	}
	basic := strings.EqualFold(strings.TrimSpace(difficulty), "Базовый")
	report, err := codereview.Analyze(ctx, a.codeReviewPython, code, basic)
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("Python review analysis failed", "submission_id", id(r), "error", err)
			fail(w, http.StatusServiceUnavailable, "Анализ кода временно недоступен")
		}
		return
	}
	write(w, http.StatusOK, report)
}
