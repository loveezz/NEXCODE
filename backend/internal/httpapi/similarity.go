package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"nexcode/internal/codesim"
	"time"
)

func (a *API) scheduleSimilarity(submissionID int64) {
	if !a.Similarity {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := a.Store.EnqueueSimilarity(ctx, submissionID, codesim.Version, codesim.QueueCapacity); err != nil {
		slog.Warn("Code similarity scheduling failed", "submission_id", submissionID, "error", err)
	}
}

func (a *API) similarity(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Millisecond)
	defer cancel()
	result, err := codesim.Read(ctx, a.Store, id(r), a.Similarity)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "Отправка не найдена")
	case err != nil:
		slog.Warn("Similarity read failed", "submission_id", id(r), "error", err)
		fail(w, 503, "Сравнение решений временно недоступно")
	default:
		w.Header().Set("Cache-Control", "no-store")
		write(w, 200, result)
	}
}
