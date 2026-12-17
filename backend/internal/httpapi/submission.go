package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"nexcode/internal/engine"
	"nexcode/internal/store"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

const maxImageBytes = 8 << 20
const maxImagePixels = 24_000_000
const reviewPredicate = `(mode='review' OR (mode='check' AND json_extract(report,'$.review') IS NOT NULL))`

func (a *API) run(w http.ResponseWriter, r *http.Request) {
	uid := user(r).ID
	if !a.allow(fmt.Sprintf("run:%d", uid), 15, time.Minute) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Лимит: 15 запусков в минуту")
		return
	}
	e, err := a.Store.ExerciseFor(id(r), uid)
	if err != nil {
		fail(w, 404, "Упражнение не найдено")
		return
	}
	if e.Kind != "python" && e.Kind != "python_review" {
		fail(w, 400, "Запуск доступен для заданий на Python")
		return
	}
	var v struct {
		Code  string  `json:"code"`
		Stdin *string `json:"stdin"`
	}
	if !decode(w, r, &v) || !validateAnswer(w, v.Code) {
		return
	}
	mode, stdin := "check", ""
	if v.Stdin != nil {
		mode, stdin = "run", *v.Stdin
	} else if e.Kind == "python_review" {
		mode = "run"
		if examples, err := engine.ParseTests(e.Tests); err == nil && len(examples) > 0 {
			stdin = examples[0].Stdin
		}
	}
	if len(stdin) > maxStdinBytes {
		fail(w, 400, "Входные данные превышают 32 КБ")
		return
	}
	a.submitMu.Lock()
	defer a.submitMu.Unlock()
	var pending int
	err = a.Store.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM submissions WHERE user_id=? AND status IN ('queued','running')`, uid).Scan(&pending)
	if err != nil {
		fail(w, 500, "Не удалось проверить очередь запусков")
		return
	}
	if pending >= 2 {
		fail(w, 429, "Дождитесь завершения предыдущих запусков")
		return
	}
	if !checkStorageQuota(w, r, a.Store.DB, uid, len(v.Code)) {
		return
	}
	res, err := a.Store.DB.ExecContext(r.Context(), `INSERT INTO submissions(user_id,exercise_id,code,mode,status,private_run)
		SELECT ?,e.id,?,?,'queued',1 FROM exercises e JOIN labs l ON l.id=e.lab_id
		WHERE e.id=? AND e.kind=? AND l.archived=0 AND e.archived=0 AND `+store.GroupAccess,
		uid, v.Code, mode, e.ID, e.Kind, uid)
	if err != nil {
		fail(w, 500, "Не удалось сохранить запуск")
		return
	}
	if changed, _ := res.RowsAffected(); changed == 0 {
		fail(w, 404, "Упражнение не найдено или изменилось")
		return
	}
	sid, _ := res.LastInsertId()
	if !a.Queue.Submit(engine.Job{ID: sid, Exercise: e, Code: v.Code, Mode: mode, Stdin: stdin}) {
		a.Store.DB.Exec(`UPDATE submissions SET status='error',report='{"error":"Очередь заполнена"}' WHERE id=?`, sid)
		fail(w, 503, "Очередь заполнена. Повторите позже")
		return
	}
	write(w, 202, map[string]any{"id": sid, "status": "queued"})
}

func validateAnswer(w http.ResponseWriter, code string) bool {
	switch {
	case len(code) > maxCodeBytes:
		fail(w, 400, "Код или письменный ответ превышает 64 КБ")
	case strings.TrimSpace(code) == "":
		fail(w, 400, "Введите код или письменный ответ")
	default:
		return true
	}
	return false
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func checkStorageQuota(w http.ResponseWriter, r *http.Request, db rowQueryer, uid int64, additional int) bool {
	var storedBytes int64
	err := db.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(length(CAST(s.code AS BLOB))+length(CAST(s.report AS BLOB))+COALESCE(length(i.image),0)),0)
		FROM submissions s LEFT JOIN submission_images i ON i.submission_id=s.id WHERE s.user_id=?`, uid).Scan(&storedBytes)
	if err != nil {
		fail(w, 500, "Не удалось проверить квоту истории")
		return false
	}
	if storedBytes+int64(additional) > maxSubmissionStorage {
		fail(w, 507, "Квота истории отправок исчерпана. Обратитесь к администратору")
		return false
	}
	return true
}

func (a *API) readImage(w http.ResponseWriter, r *http.Request) ([]byte, string, bool) {
	select {
	case a.imageSlots <- struct{}{}:
		defer func() { <-a.imageSlots }()
	default:
		fail(w, 503, "Загрузка временно занята. Повторите попытку.")
		return nil, "", false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageBytes))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		fail(w, 413, "Изображение превышает 8 МБ")
		return nil, "", false
	}
	cfg, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
	contentType := map[string]string{"jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp"}[format]
	if err != nil || decodeErr != nil || contentType == "" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		fail(w, 400, "Загрузите изображение PNG, JPG, JPEG или WEBP размером до 24 мегапикселей")
		return nil, "", false
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		fail(w, 400, "Не удалось прочитать изображение. Проверьте файл.")
		return nil, "", false
	}
	return data, contentType, true
}

func (a *API) submit(w http.ResponseWriter, r *http.Request) {
	uid := user(r).ID
	if !a.allow(fmt.Sprintf("submit:%d", uid), 15, time.Minute) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Лимит: 15 отправок в минуту")
		return
	}
	e, err := a.Store.ExerciseFor(id(r), uid)
	if err != nil {
		fail(w, 404, "Упражнение не найдено")
		return
	}
	var code, contentType string
	var imageData []byte
	var activity store.EditorActivity
	if e.Kind == "image" {
		var ok bool
		imageData, contentType, ok = a.readImage(w, r)
		if !ok {
			return
		}
	} else {
		var input struct {
			Code           string          `json:"code"`
			EditorActivity json.RawMessage `json:"editor_activity"`
		}
		if !decode(w, r, &input) || !validateAnswer(w, input.Code) {
			return
		}
		code = input.Code
		if e.Kind != "written" {
			activity = parseEditorActivity(input.EditorActivity)
		}
	}
	a.submitMu.Lock()
	defer a.submitMu.Unlock()
	ctx := r.Context()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 500, "Не удалось сохранить решение")
		return
	}
	defer tx.Rollback()
	var currentKind string
	err = tx.QueryRowContext(ctx, `SELECT e.kind FROM exercises e JOIN labs l ON l.id=e.lab_id
		WHERE e.id=? AND l.archived=0 AND e.archived=0 AND `+store.GroupAccess, e.ID, uid).Scan(&currentKind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && currentKind != e.Kind) {
		fail(w, 404, "Упражнение не найдено или изменилось")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось прочитать упражнение")
		return
	}

	var previousID int64
	var previousStatus, previousCode string
	var previousImage []byte
	err = tx.QueryRowContext(ctx, `SELECT id,status,code,(SELECT image FROM submission_images WHERE submission_id=s.id)
		FROM submissions s WHERE user_id=? AND exercise_id=? AND `+reviewPredicate+` ORDER BY id DESC LIMIT 1`, uid, e.ID).
		Scan(&previousID, &previousStatus, &previousCode, &previousImage)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 500, "Не удалось прочитать предыдущую отправку")
		return
	}
	if previousStatus == "review" && previousCode == code && bytes.Equal(previousImage, imageData) {
		write(w, 202, map[string]any{"id": previousID, "status": "review", "reused": true})
		return
	}
	if previousStatus == "passed" {
		fail(w, 409, "Преподаватель уже зачёл эту работу")
		return
	}
	if previousStatus == "review" {
		if _, err = tx.ExecContext(ctx, `UPDATE submissions SET status='superseded',report=json_set(report,'$.review','superseded') WHERE id=?`, previousID); err != nil {
			fail(w, 500, "Не удалось обновить предыдущую отправку")
			return
		}
	}
	report := map[string]any{}
	if e.Kind == "python" || e.Kind == "python_review" {
		var raw, mode string
		var runID int64
		err = tx.QueryRowContext(ctx, `SELECT id,mode,report FROM submissions
			WHERE user_id=? AND exercise_id=? AND code=? AND mode IN ('check','run')
			AND json_extract(report,'$.review') IS NULL AND status NOT IN ('queued','running')
			ORDER BY id DESC LIMIT 1`, uid, e.ID, code).Scan(&runID, &mode, &raw)
		if err == nil {
			if err = json.Unmarshal([]byte(raw), &report); err != nil {
				fail(w, 500, "Не удалось прочитать результаты запуска")
				return
			}
			report["run_id"] = runID
			report["run_mode"] = mode
		} else if !errors.Is(err, sql.ErrNoRows) {
			fail(w, 500, "Не удалось прочитать результаты запуска")
			return
		}
	}
	elapsed, err := store.SubmissionTime(ctx, tx, uid, e.LabID, e.ID, session(r), time.Now())
	if err != nil {
		fail(w, 500, "Не удалось сохранить время выполнения задания")
		return
	}
	report["exercise_elapsed_ms"] = elapsed
	report["review"] = "pending"
	raw, _ := json.Marshal(report)
	if !checkStorageQuota(w, r, tx, uid, len(code)+len(imageData)+len(raw)) {
		return
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO submissions(user_id,exercise_id,code,mode,status,report,manual_review_kind)
		VALUES(?,?,?,'review','review',?,?)`, uid, e.ID, code, string(raw), e.Kind)
	if err != nil {
		fail(w, 500, "Не удалось сохранить решение")
		return
	}
	sid, _ := res.LastInsertId()
	if _, err = tx.ExecContext(ctx, `INSERT INTO login_events(user_id,full_name,group_name,ip,success,reason,kind,created_at,exercise_title,submission_id)
		SELECT id,full_name,group_name,?,1,'submit','student',?,?,? FROM users WHERE id=? AND role='student'`,
		a.clientIP(r), store.Now(), e.Title, sid, uid); err != nil {
		fail(w, 500, "Не удалось записать отправку")
		return
	}
	if imageData != nil {
		if _, err = tx.ExecContext(ctx, `INSERT INTO submission_images(submission_id,content_type,image) VALUES(?,?,?)`, sid, contentType, imageData); err != nil {
			fail(w, 500, "Не удалось сохранить изображение")
			return
		}
	}
	if err = tx.Commit(); err != nil {
		fail(w, 500, "Не удалось сохранить решение")
		return
	}
	if e.Kind == "python" || e.Kind == "python_review" {
		a.scheduleSimilarity(sid)
		a.recordEditorActivity(sid, activity)
	}
	write(w, 202, map[string]any{"id": sid, "status": "review"})
}

func (a *API) submissionImage(w http.ResponseWriter, r *http.Request) {
	var data []byte
	var contentType string
	u := user(r)
	err := a.Store.DB.QueryRowContext(r.Context(), `SELECT i.image,i.content_type FROM submission_images i
		JOIN submissions s ON s.id=i.submission_id JOIN exercises e ON e.id=s.exercise_id JOIN labs l ON l.id=e.lab_id
		WHERE s.id=? AND (s.user_id=? OR ?) AND `+store.GroupAccess,
		id(r), u.ID, roleLevel(u.Role) >= 2, u.ID).Scan(&data, &contentType)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Изображение не найдено")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось прочитать изображение")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Write(data)
}
