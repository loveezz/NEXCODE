package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// EditorActivity is an optional, client-reported summary for teachers.
type EditorActivity struct {
	Version       int `json:"version"`
	Edits         int `json:"edits"`
	Pastes        int `json:"pastes"`
	Undos         int `json:"undos"`
	Redos         int `json:"redos"`
	AddedUnits    int `json:"added_units"`
	RemovedUnits  int `json:"removed_units"`
	ActiveSeconds int `json:"active_seconds"`
}

func (a EditorActivity) Valid() bool {
	if a.Version != 1 || a.Edits < 1 {
		return false
	}
	for _, count := range []int{a.Edits, a.Pastes, a.Undos, a.Redos, a.AddedUnits, a.RemovedUnits} {
		if count < 0 || count > 1_000_000 {
			return false
		}
	}
	return a.Pastes <= a.Edits && a.Undos+a.Redos <= a.Edits &&
		a.ActiveSeconds >= 0 && a.ActiveSeconds <= 28_800
}

func (s *Store) migrateEditorActivity() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS submission_editor_activity (
		submission_id INTEGER PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
		summary TEXT NOT NULL
	)`)
	return err
}

func (s *Store) SaveEditorActivity(ctx context.Context, id int64, activity EditorActivity) error {
	encoded, err := json.Marshal(activity)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO submission_editor_activity(submission_id,summary) VALUES(?,?)`, id, string(encoded))
	return err
}

func (s *Store) SubmissionEditorActivity(ctx context.Context, id int64) (*EditorActivity, error) {
	var raw sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT a.summary FROM submissions s
		LEFT JOIN submission_editor_activity a ON a.submission_id=s.id WHERE s.id=? AND s.private_run=0`, id).Scan(&raw)
	if err != nil || !raw.Valid {
		return nil, err
	}
	var activity EditorActivity
	if err = json.Unmarshal([]byte(raw.String), &activity); err != nil {
		return nil, err
	}
	return &activity, nil
}
