package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"nexcode/internal/store"
	"time"
)

func parseEditorActivity(raw json.RawMessage) store.EditorActivity {
	if len(raw) == 0 || len(raw) > 2048 {
		return store.EditorActivity{}
	}
	var activity store.EditorActivity
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&activity) != nil || !activity.Valid() {
		return store.EditorActivity{}
	}
	return activity
}

func (a *API) recordEditorActivity(id int64, activity store.EditorActivity) {
	if activity.Version == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := a.Store.SaveEditorActivity(ctx, id, activity); err != nil {
		slog.Warn("Editor activity write failed", "submission_id", id, "error", err)
	}
}

func (a *API) editorActivity(w http.ResponseWriter, r *http.Request) {
	activity, err := a.Store.SubmissionEditorActivity(r.Context(), id(r))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "Отправка не найдена")
	case err != nil:
		slog.Warn("Editor activity read failed", "submission_id", id(r), "error", err)
		fail(w, 500, "Ошибка чтения сводки редактора")
	default:
		w.Header().Set("Cache-Control", "no-store")
		write(w, 200, struct {
			Activity *store.EditorActivity `json:"activity"`
		}{activity})
	}
}
