package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"nexcode/internal/auth"
	"nexcode/internal/store"
	"time"

	"github.com/google/uuid"
)

func (a *API) presence(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	if u.Role != "student" {
		fail(w, 403, "Доступно только учащимся")
		return
	}
	var v struct {
		Tab     string `json:"tab"`
		UserID  int64  `json:"user_id"`
		Seq     int64  `json:"seq"`
		Visible *bool  `json:"visible"`
	}
	if !decode(w, r, &v) {
		return
	}
	tab, err := uuid.Parse(v.Tab)
	if err != nil || tab.Version() != 4 || tab.String() != v.Tab || v.Seq < 1 || v.Visible == nil || v.UserID != u.ID {
		fail(w, 400, "Некорректный сигнал присутствия")
		return
	}
	if !a.allow("presence:"+session(r), 120, time.Minute) {
		fail(w, 429, "Слишком много сигналов присутствия")
		return
	}
	if err := a.Store.SetPresence(r.Context(), session(r), v.Tab, v.Seq, *v.Visible, time.Now()); err != nil {
		fail(w, 500, "Не удалось обновить присутствие")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}

func (a *API) platformVisit(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	if u.Role != "student" {
		fail(w, 403, "Доступно только учащимся")
		return
	}
	var v struct {
		VisitID string `json:"visit_id"`
	}
	if !decode(w, r, &v) {
		return
	}
	visitID, err := uuid.Parse(v.VisitID)
	if err != nil || visitID.Version() != 4 || visitID.String() != v.VisitID {
		fail(w, 400, "Некорректный идентификатор посещения")
		return
	}
	if !a.allow("platform-visit:"+u.Login, 30, time.Minute) {
		fail(w, 429, "Слишком много запросов посещений")
		return
	}
	if err := a.Store.RecordPlatformVisit(r.Context(), session(r), v.VisitID, a.clientIP(r)); err != nil {
		fail(w, 500, "Не удалось записать посещение")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	if u.Role != "student" {
		fail(w, 403, "Доступно только учащимся")
		return
	}
	var v struct {
		Current      string `json:"current_password"`
		Next         string `json:"new_password"`
		Confirmation string `json:"confirm_password"`
	}
	if !decode(w, r, &v) {
		return
	}
	if v.Current == "" || len(v.Current) > 72 || len(v.Next) < 10 || len(v.Next) > 72 || v.Next != v.Confirmation || v.Next == v.Current || v.Next == u.Login {
		fail(w, 400, "Введите текущий пароль и подтвердите новый пароль длиной от 10 до 72 байт. Новый пароль должен отличаться от текущего и логина.")
		return
	}
	if !a.allow("password-change:"+u.Login, 8, time.Minute) {
		studentLoginLimited(w)
		return
	}
	err := a.Auth.ChangeStudentPassword(u.ID, session(r), v.Current, v.Next)
	if errors.Is(err, auth.ErrDenied) {
		fail(w, 403, "Проверьте текущий пароль")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось изменить пароль")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	err := a.Auth.ResetStudentPassword(id(r))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Учащийся не найден")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось сбросить пароль")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}

func (a *API) moveStudent(w http.ResponseWriter, r *http.Request) {
	var v struct {
		GroupID int64 `json:"group_id"`
	}
	if !decode(w, r, &v) {
		return
	}
	ctx := r.Context()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 500, "Не удалось изменить группу")
		return
	}
	defer tx.Rollback()
	var group string
	if err = tx.QueryRowContext(ctx, `SELECT name FROM groups WHERE id=?`, v.GroupID).Scan(&group); err != nil {
		fail(w, 404, "Группа не найдена")
		return
	}
	var invite sql.NullInt64
	var current string
	if err = tx.QueryRowContext(ctx, `SELECT group_name,invite_code_id FROM users WHERE id=? AND role='student'`, id(r)).Scan(&current, &invite); err != nil {
		fail(w, 404, "Учащийся не найден")
		return
	}
	if current != group {
		_, err = tx.ExecContext(ctx, `UPDATE users SET group_name=?,session_uuid=NULL WHERE id=?`, group, id(r))
		if err == nil && invite.Valid {
			_, err = tx.ExecContext(ctx, `UPDATE invite_codes SET group_id=? WHERE id=?`, v.GroupID, invite.Int64)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id(r))
		}
	}
	if err != nil || tx.Commit() != nil {
		fail(w, 500, "Не удалось изменить группу")
		return
	}
	write(w, 200, map[string]bool{"ok": true})
}

func (a *API) labClock(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	if u.Role != "student" {
		fail(w, 403, "Доступно только учащимся")
		return
	}
	var v struct {
		Tab        string `json:"tab"`
		Visible    *bool  `json:"visible"`
		ExerciseID int64  `json:"exercise_id"`
	}
	if !decode(w, r, &v) {
		return
	}
	token, err := uuid.Parse(v.Tab)
	if err != nil || token.Version() != 4 || token.String() != v.Tab || v.Visible == nil || v.ExerciseID < 0 {
		fail(w, 400, "Некорректный запрос таймера")
		return
	}
	if !a.allow("lab-clock:"+session(r), 90, time.Minute) {
		fail(w, 429, "Слишком много запросов таймера")
		return
	}
	clock, err := a.Store.TickLab(r.Context(), u.ID, id(r), v.ExerciseID, session(r), v.Tab, a.clientIP(r), *v.Visible, time.Now())
	if errors.Is(err, store.ErrInactiveSession) {
		fail(w, 401, "Войдите в аккаунт")
		return
	}
	if errors.Is(err, store.ErrUnavailableLab) {
		fail(w, 404, "Лабораторная или упражнение не найдены")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось сохранить время")
		return
	}
	write(w, 200, clock)
}
