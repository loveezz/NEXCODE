package store

import (
	"context"
	"database/sql"
)

type SimilarityFingerprint struct {
	ID, ExerciseID, UserID  int64
	Status, Version, Reason string
	Hashes                  []byte
}

func (s *Store) migrateSimilarity() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS submission_similarity (
		submission_id INTEGER PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
		status TEXT NOT NULL CHECK(status IN ('pending','analyzed','insufficient_data','error')),
		version TEXT NOT NULL, hashes BLOB, reason TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS similarity_pending ON submission_similarity(submission_id) WHERE status='pending';
	CREATE INDEX IF NOT EXISTS submissions_exercise_recent ON submissions(exercise_id,id DESC);`)
	return err
}

func (s *Store) EnqueueSimilarity(ctx context.Context, id int64, version string, capacity int) error {
	const query = `INSERT INTO submission_similarity(submission_id,status,version,reason)
		SELECT ?,status,?,CASE WHEN status='error' THEN 'queue_full' ELSE '' END
		FROM (SELECT CASE WHEN COUNT(*) < ? THEN 'pending' ELSE 'error' END AS status
			FROM submission_similarity WHERE status='pending') WHERE true
		ON CONFLICT(submission_id) DO NOTHING`
	_, err := s.DB.ExecContext(ctx, query, id, version, capacity)
	return err
}

func (s *Store) NextSimilarity(ctx context.Context) (id int64, code string, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT a.submission_id,s.code FROM submission_similarity a
		JOIN submissions s ON s.id=a.submission_id WHERE a.status='pending'
		AND s.status NOT IN ('queued','running') ORDER BY a.submission_id LIMIT 1`).Scan(&id, &code)
	return
}

func (s *Store) FinishSimilarity(ctx context.Context, id int64, version, status, reason string, hashes []byte) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE submission_similarity SET status=?,version=?,reason=?,hashes=?
		WHERE submission_id=? AND status='pending'`, status, version, reason, hashes, id)
	return err
}

func (s *Store) SubmissionFingerprint(ctx context.Context, id int64) (entry SimilarityFingerprint, err error) {
	var status, version, reason sql.NullString
	err = s.DB.QueryRowContext(ctx, `SELECT s.id,s.exercise_id,s.user_id,a.status,a.version,a.reason,a.hashes
		FROM submissions s LEFT JOIN submission_similarity a ON a.submission_id=s.id WHERE s.id=? AND s.private_run=0`, id).
		Scan(&entry.ID, &entry.ExerciseID, &entry.UserID, &status, &version, &reason, &entry.Hashes)
	entry.Status, entry.Version, entry.Reason = status.String, version.String, reason.String
	return
}

func (s *Store) SimilarityPeers(ctx context.Context, target SimilarityFingerprint, limit int) ([]SimilarityFingerprint, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id,s.user_id,a.hashes FROM
		(SELECT id,user_id FROM submissions WHERE exercise_id=? AND mode IN ('check','review') AND private_run=0 ORDER BY id DESC LIMIT 256) s
		JOIN submission_similarity a ON a.submission_id=s.id
		WHERE s.user_id<>? AND a.status='analyzed' AND a.version=?
		ORDER BY s.id DESC LIMIT ?`, target.ExerciseID, target.UserID, target.Version, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	peers := make([]SimilarityFingerprint, 0, limit)
	seen := map[int64]bool{}
	for rows.Next() {
		var peer SimilarityFingerprint
		if err = rows.Scan(&peer.ID, &peer.UserID, &peer.Hashes); err != nil {
			return nil, err
		}
		if !seen[peer.UserID] {
			seen[peer.UserID] = true
			peers = append(peers, peer)
		}
	}
	return peers, rows.Err()
}
