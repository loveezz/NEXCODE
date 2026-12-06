package codesim

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"nexcode/internal/store"
	"time"
)

const QueueCapacity = 128

func IdleTask(s *store.Store, python string, logger *slog.Logger) func(context.Context) {
	return func(ctx context.Context) {
		if err := processNext(ctx, s, python, logger); err != nil && ctx.Err() == nil {
			logger.Warn("Code similarity storage error", "error", err)
		}
	}
}

func processNext(ctx context.Context, s *store.Store, python string, logger *slog.Logger) error {
	id, code, err := s.NextSimilarity(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	extractCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	tokens, reason, err := TokenStream(extractCtx, python, code)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		logger.Warn("Code similarity extraction error", "submission_id", id, "error", err)
		return s.FinishSimilarity(ctx, id, Version, "error", "extractor_error", nil)
	}
	if reason != "" {
		return s.FinishSimilarity(ctx, id, Version, "insufficient_data", reason, nil)
	}
	hashes := fingerprint(tokens, GramSize, Window)
	switch {
	case len(hashes) == 0:
		return s.FinishSimilarity(ctx, id, Version, "insufficient_data", "short_code", nil)
	case len(hashes) > maxHashes:
		return s.FinishSimilarity(ctx, id, Version, "insufficient_data", "fingerprint_limit", nil)
	default:
		return s.FinishSimilarity(ctx, id, Version, "analyzed", "", encode(hashes))
	}
}
