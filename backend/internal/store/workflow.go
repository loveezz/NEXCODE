package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateWorkflow() error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS login_events_visit ON login_events(user_id,visit_id) WHERE visit_id IS NOT NULL;
		UPDATE submissions AS old SET status='superseded',report=json_set(old.report,'$.review','superseded')
		WHERE old.status='review' AND json_extract(old.report,'$.review')='pending' AND EXISTS(
			SELECT 1 FROM submissions newer WHERE newer.user_id=old.user_id AND newer.exercise_id=old.exercise_id AND newer.id>old.id
			AND (newer.mode='review' OR (newer.mode='check' AND json_extract(newer.report,'$.review') IS NOT NULL))
		);
		UPDATE exercises SET kind='image'
			WHERE kind='written' AND NOT EXISTS(SELECT 1 FROM settings WHERE key='diagram_images_v1')
			AND (lower(ltrim(template)) GLOB 'flowchart *' OR substr(lower(ltrim(template)),1,8) IN ('graph td','graph tb','graph bt','graph lr','graph rl')
				OR (substr(ltrim(template),1,3)=char(96,96,96) AND lower(substr(ltrim(template),4,7))='mermaid') OR ltrim(template) GLOB 'sequenceDiagram*');
		INSERT OR IGNORE INTO settings(key,value) VALUES('diagram_images_v1','1');
		CREATE TABLE IF NOT EXISTS submission_images(
			submission_id INTEGER PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
			content_type TEXT NOT NULL,
			image BLOB NOT NULL
		);
		CREATE TABLE IF NOT EXISTS presence_tabs(
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			tab TEXT NOT NULL, seq INTEGER NOT NULL, visible INTEGER NOT NULL, seen_ms INTEGER NOT NULL,
			PRIMARY KEY(session_id,tab)
		);
		CREATE INDEX IF NOT EXISTS presence_seen ON presence_tabs(seen_ms);
		CREATE TABLE IF NOT EXISTS lab_time(
			user_id INTEGER NOT NULL REFERENCES users(id),
			lab_id INTEGER NOT NULL REFERENCES labs(id) ON DELETE CASCADE,
			elapsed_ms INTEGER NOT NULL DEFAULT 0,
			owner_session TEXT NOT NULL DEFAULT '',
			owner_tab TEXT NOT NULL DEFAULT '',
			last_tick_ms INTEGER NOT NULL DEFAULT 0,
			started_at TEXT NOT NULL,
			PRIMARY KEY(user_id,lab_id)
		);
		CREATE INDEX IF NOT EXISTS lab_time_owner ON lab_time(owner_session) WHERE owner_session<>'';
		CREATE TABLE IF NOT EXISTS exercise_visits(
			user_id INTEGER NOT NULL REFERENCES users(id),
			exercise_id INTEGER NOT NULL REFERENCES exercises(id) ON DELETE CASCADE,
			started_at TEXT NOT NULL,
			PRIMARY KEY(user_id,exercise_id)
		);
	`)
	if err != nil {
		return err
	}

	var exerciseClocksMigrated bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM settings WHERE key='exercise_clocks_v1')`).Scan(&exerciseClocksMigrated); err != nil {
		return err
	}
	if !exerciseClocksMigrated {
		if _, err = tx.Exec(`
			ALTER TABLE lab_time ADD COLUMN owner_exercise_id INTEGER REFERENCES exercises(id) ON DELETE SET NULL;
			ALTER TABLE exercise_visits ADD COLUMN elapsed_ms INTEGER NOT NULL DEFAULT 0;
			DROP TRIGGER IF EXISTS release_lab_on_logout;
			INSERT INTO settings(key,value) VALUES('exercise_clocks_v1','1');
		`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
		CREATE TRIGGER IF NOT EXISTS credit_exercise_time AFTER UPDATE OF elapsed_ms ON lab_time
		WHEN OLD.owner_exercise_id IS NOT NULL AND NEW.elapsed_ms > OLD.elapsed_ms
		BEGIN
			UPDATE exercise_visits SET elapsed_ms=elapsed_ms+NEW.elapsed_ms-OLD.elapsed_ms
			WHERE user_id=OLD.user_id AND exercise_id=OLD.owner_exercise_id;
		END;
		CREATE TRIGGER IF NOT EXISTS release_lab_on_logout AFTER DELETE ON sessions
		BEGIN
			UPDATE lab_time SET
				elapsed_ms=elapsed_ms+CASE WHEN OLD.expires>unixepoch()
					AND CAST(unixepoch('subsec')*1000 AS INTEGER)-last_tick_ms BETWEEN 0 AND 15000
					THEN CAST(unixepoch('subsec')*1000 AS INTEGER)-last_tick_ms ELSE 0 END,
				owner_session='',owner_tab='',last_tick_ms=0,owner_exercise_id=NULL WHERE owner_session=OLD.id;
		END;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const LabLease = 15 * time.Second
const PresenceWindow = 15 * time.Second

type LabClock struct {
	ElapsedMS int64 `json:"elapsed_ms"`
	Active    bool  `json:"active"`
}

var ErrInactiveSession = errors.New("inactive student session")
var ErrUnavailableLab = errors.New("lab unavailable")

func (s *Store) TickLab(ctx context.Context, uid, lab, exercise int64, session, tab, ip string, visible bool, now time.Time) (LabClock, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return LabClock{}, err
	}
	defer tx.Rollback()
	var activeSession bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND user_id=? AND kind='student' AND expires>?)`, session, uid, now.Unix()).Scan(&activeSession); err != nil {
		return LabClock{}, err
	}
	if !activeSession {
		return LabClock{}, ErrInactiveSession
	}
	var available bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM labs l WHERE l.id=? AND l.archived=0 AND `+GroupAccess+`
			AND (?=0 OR EXISTS(SELECT 1 FROM exercises e WHERE e.id=? AND e.lab_id=l.id AND e.archived=0))
	)`, lab, uid, exercise, exercise).Scan(&available)
	if err != nil {
		return LabClock{}, err
	}
	if !available {
		return LabClock{}, ErrUnavailableLab
	}
	if visible {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO lab_time(user_id,lab_id,started_at) VALUES(?,?,?)`, uid, lab, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return LabClock{}, err
		}
		if exercise > 0 {
			// Each mounted exercise clock has a unique tab ID. Heartbeats reuse it.
			if _, err = tx.ExecContext(ctx, `INSERT INTO login_events(user_id,full_name,group_name,ip,success,reason,kind,created_at,visit_id,exercise_title)
				SELECT u.id,u.full_name,u.group_name,?,1,'exercise_open','student',?,?,e.title
				FROM users u JOIN exercises e ON e.id=? WHERE u.id=?
				ON CONFLICT(user_id,visit_id) WHERE visit_id IS NOT NULL DO NOTHING`,
				ip, now.UTC().Format(time.RFC3339Nano), "exercise:"+tab, exercise, uid); err != nil {
				return LabClock{}, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO exercise_visits(user_id,exercise_id,started_at) VALUES(?,?,?)`, uid, exercise, now.UTC().Format(time.RFC3339Nano)); err != nil {
				return LabClock{}, err
			}
		}
	}
	millis := now.UnixMilli()
	lease := LabLease.Milliseconds()
	exerciseID := sql.NullInt64{Int64: exercise, Valid: exercise > 0}
	if visible {
		_, err = tx.ExecContext(ctx, `UPDATE lab_time SET
			elapsed_ms=elapsed_ms+CASE WHEN owner_session=? AND owner_tab=? AND ?-last_tick_ms BETWEEN 0 AND ? THEN ?-last_tick_ms ELSE 0 END,
			owner_session=?,owner_tab=?,last_tick_ms=?,owner_exercise_id=?
			WHERE user_id=? AND lab_id=? AND ((owner_session=? AND owner_tab=? AND last_tick_ms<=?) OR ?-last_tick_ms>? OR owner_session='')`,
			session, tab, millis, lease, millis, session, tab, millis, exerciseID,
			uid, lab, session, tab, millis, millis, lease)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE lab_time SET
			elapsed_ms=elapsed_ms+CASE WHEN ?-last_tick_ms BETWEEN 0 AND ? THEN ?-last_tick_ms ELSE 0 END,
			owner_session='',owner_tab='',last_tick_ms=0,owner_exercise_id=NULL
			WHERE user_id=? AND lab_id=? AND owner_session=? AND owner_tab=? AND owner_exercise_id IS ? AND last_tick_ms<=?`,
			millis, lease, millis, uid, lab, session, tab, exerciseID, millis)
	}
	if err != nil {
		return LabClock{}, err
	}
	var clock LabClock
	err = tx.QueryRowContext(ctx, `SELECT
		COALESCE(CASE WHEN ? IS NULL THEN (SELECT elapsed_ms FROM lab_time WHERE user_id=? AND lab_id=?)
			ELSE (SELECT elapsed_ms FROM exercise_visits WHERE user_id=? AND exercise_id=?) END,0),
		EXISTS(SELECT 1 FROM lab_time WHERE user_id=? AND lab_id=? AND owner_session=? AND owner_tab=?
			AND owner_exercise_id IS ? AND ?-last_tick_ms BETWEEN 0 AND ?)`,
		exerciseID, uid, lab, uid, exerciseID, uid, lab, session, tab, exerciseID, millis, lease).Scan(&clock.ElapsedMS, &clock.Active)
	if err != nil {
		return LabClock{}, err
	}
	return clock, tx.Commit()
}

// SubmissionTime credits the active interval since the last heartbeat in the
// submission transaction. The usual trigger also updates the exercise total.
func SubmissionTime(ctx context.Context, tx *sql.Tx, uid, lab, exercise int64, session string, now time.Time) (*int64, error) {
	ms := now.UnixMilli()
	_, err := tx.ExecContext(ctx, `UPDATE lab_time SET
		elapsed_ms=elapsed_ms+(?-last_tick_ms), last_tick_ms=?
		WHERE user_id=? AND lab_id=? AND owner_exercise_id=? AND owner_session=?
			AND ?-last_tick_ms BETWEEN 0 AND ?`,
		ms, ms, uid, lab, exercise, session, ms, LabLease.Milliseconds())
	if err != nil {
		return nil, err
	}
	var elapsed *int64
	err = tx.QueryRowContext(ctx, `SELECT (SELECT elapsed_ms FROM exercise_visits
		WHERE user_id=? AND exercise_id=?)`, uid, exercise).Scan(&elapsed)
	return elapsed, err
}

// Retain hidden tabs briefly so a delayed heartbeat cannot undo a newer pagehide.
func (s *Store) SetPresence(ctx context.Context, session, tab string, seq int64, visible bool, now time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM presence_tabs WHERE seen_ms<?`, now.Add(-time.Minute).UnixMilli()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO presence_tabs(session_id,tab,seq,visible,seen_ms)
		SELECT id,?,?,?,? FROM sessions WHERE id=? AND kind='student' AND expires>?
		ON CONFLICT(session_id,tab) DO UPDATE SET seq=excluded.seq,visible=excluded.visible,seen_ms=excluded.seen_ms
		WHERE excluded.seq>presence_tabs.seq`, tab, seq, visible, now.UnixMilli(), session, now.Unix())
	return err
}

func (s *Store) RecordPlatformVisit(ctx context.Context, session, visitID, clientIP string) error {
	now := time.Now().UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO login_events(user_id,full_name,group_name,ip,success,reason,kind,created_at,visit_id)
		SELECT u.id,u.full_name,u.group_name,?,1,'platform_visit','student',?,?
		FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.id=? AND s.kind='student' AND s.expires>? AND u.role='student' AND u.blocked=0
		ON CONFLICT(user_id,visit_id) WHERE visit_id IS NOT NULL DO NOTHING`,
		clientIP, now.Format(time.RFC3339Nano), visitID, session, now.Unix())
	return err
}

type LabTime struct {
	LabID     int64  `json:"lab_id"`
	Title     string `json:"title"`
	ElapsedMS int64  `json:"elapsed_ms"`
	StartedAt string `json:"started_at"`
}

func (s *Store) StudentActivity() (map[int64][]LabTime, map[int64]bool, error) {
	now := time.Now()
	rows, err := s.DB.Query(`SELECT u.id,l.id,l.title,COALESCE(t.elapsed_ms,0),COALESCE(t.started_at,'')
		FROM users u CROSS JOIN labs l LEFT JOIN groups g ON g.name=u.group_name
		LEFT JOIN lab_time t ON t.user_id=u.id AND t.lab_id=l.id
		WHERE u.role='student' AND ((l.archived=0 AND (l.group_id IS NULL OR l.group_id=g.id)) OR t.user_id IS NOT NULL)
		ORDER BY l.position,l.id`)
	if err != nil {
		return nil, nil, err
	}
	times := map[int64][]LabTime{}
	for rows.Next() {
		var uid int64
		var lab LabTime
		if err = rows.Scan(&uid, &lab.LabID, &lab.Title, &lab.ElapsedMS, &lab.StartedAt); err != nil {
			rows.Close()
			return nil, nil, err
		}
		times[uid] = append(times[uid], lab)
	}
	if err = rows.Close(); err != nil {
		return nil, nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = s.DB.Query(`SELECT DISTINCT s.user_id FROM presence_tabs p JOIN sessions s ON s.id=p.session_id
		WHERE s.kind='student' AND s.expires>? AND p.visible=1 AND p.seen_ms>?`,
		now.Unix(), now.Add(-PresenceWindow).UnixMilli())
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	online := map[int64]bool{}
	for rows.Next() {
		var uid int64
		if err = rows.Scan(&uid); err != nil {
			return nil, nil, err
		}
		online[uid] = true
	}
	return times, online, rows.Err()
}
