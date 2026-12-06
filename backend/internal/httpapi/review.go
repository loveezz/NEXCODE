package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"nexcode/internal/store"
	"strings"
)

func countReturns(ctx context.Context, db rowQueryer, uid, eid int64) (int, error) {
	var returns int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions WHERE user_id=? AND exercise_id=? AND status='revision' AND `+reviewPredicate, uid, eid).Scan(&returns)
	return returns, err
}

func (a *API) exerciseReview(w http.ResponseWriter, r *http.Request) {
	uid, eid := user(r).ID, id(r)
	var state struct {
		ID           int64  `json:"id,omitempty"`
		Status       string `json:"status"`
		Returns      int    `json:"returns"`
		MaxGrade     int    `json:"max_grade"`
		Grade        int    `json:"grade,omitempty"`
		Feedback     string `json:"feedback,omitempty"`
		ReturnReason string `json:"return_reason,omitempty"`
		HasImage     bool   `json:"has_image,omitempty"`
	}
	ctx := r.Context()
	err := a.Store.DB.QueryRowContext(ctx, `WITH attempts AS (
		SELECT id,status,report FROM submissions WHERE user_id=? AND exercise_id=? AND `+reviewPredicate+`
	), latest AS (SELECT id,status,report FROM attempts ORDER BY id DESC LIMIT 1)
	SELECT COALESCE(latest.id,0),COALESCE(latest.status,'not_submitted'),COALESCE(json_extract(latest.report,'$.feedback'),''),
		COALESCE(json_extract(latest.report,'$.grade'),0),
		(SELECT COUNT(*) FROM attempts WHERE status='revision'),
		COALESCE((SELECT json_extract(report,'$.feedback') FROM attempts WHERE status='revision' ORDER BY id DESC LIMIT 1),''),
		EXISTS(SELECT 1 FROM submission_images WHERE submission_id=latest.id)
	FROM exercises e JOIN labs l ON l.id=e.lab_id LEFT JOIN latest ON 1
	WHERE e.id=? AND l.archived=0 AND e.archived=0 AND `+store.GroupAccess, uid, eid, eid, uid).Scan(&state.ID, &state.Status, &state.Feedback, &state.Grade, &state.Returns, &state.ReturnReason, &state.HasImage)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Упражнение не найдено")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось загрузить статус проверки")
		return
	}
	state.MaxGrade = max(2, 5-state.Returns)
	if state.Status == "passed" && state.Grade == 0 {
		state.Grade = state.MaxGrade
	}
	write(w, 200, state)
}

func (a *API) reviewSubmission(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Status   string `json:"status"`
		Feedback string `json:"feedback"`
	}
	if !decode(w, r, &input) {
		return
	}
	if (input.Status != "passed" && input.Status != "revision") || len(input.Feedback) > 8000 {
		fail(w, 400, "Выберите зачёт или доработку. Комментарий может занимать до 8000 байт.")
		return
	}
	ctx := r.Context()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 500, "Не удалось сохранить проверку")
		return
	}
	defer tx.Rollback()
	var mode, status, raw string
	var uid, eid int64
	err = tx.QueryRowContext(ctx, `SELECT mode,status,report,user_id,exercise_id FROM submissions WHERE id=? AND private_run=0`, id(r)).Scan(&mode, &status, &raw, &uid, &eid)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Отправка не найдена")
		return
	}
	var report map[string]any
	if err != nil || json.Unmarshal([]byte(raw), &report) != nil {
		fail(w, 500, "Не удалось прочитать отчёт отправки")
		return
	}
	review, _ := report["review"].(string)
	if mode != "review" && (mode != "check" || review == "") {
		fail(w, 400, "Эта отправка не ожидает решения преподавателя")
		return
	}
	if (review == "accepted" || review == "revision") && status == input.Status {
		write(w, 200, map[string]bool{"ok": true})
		return
	}
	if status != "review" || review != "pending" {
		fail(w, 409, "По этой попытке уже принято решение или отправлен новый вариант")
		return
	}
	returns, err := countReturns(ctx, tx, uid, eid)
	if err != nil {
		fail(w, 500, "Не удалось прочитать историю возвратов")
		return
	}
	if input.Status == "revision" {
		returns++
		report["review"] = "revision"
	} else {
		report["review"] = "accepted"
		report["grade"] = max(2, 5-returns)
	}
	report["returns"] = returns
	report["max_grade"] = max(2, 5-returns)
	report["feedback"] = strings.TrimSpace(input.Feedback)
	report["reviewed_at"] = store.Now()
	report["reviewed_by"] = user(r).ID
	data, _ := json.Marshal(report)
	if _, err = tx.ExecContext(ctx, `UPDATE submissions SET status=?,report=? WHERE id=?`, input.Status, string(data), id(r)); err != nil || tx.Commit() != nil {
		fail(w, 500, "Не удалось сохранить проверку")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}
