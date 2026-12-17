package store

import (
	"database/sql"
	"encoding/json"
	_ "modernc.org/sqlite"
	"strings"
	"time"
)

type Store struct{ DB *sql.DB }
type User struct {
	ID              int64  `json:"id"`
	Login           string `json:"login"`
	Name            string `json:"name"`
	Role            string `json:"role"`
	Blocked         bool   `json:"blocked"`
	Created         string `json:"created_at"`
	FullName        string `json:"full_name"`
	GroupName       string `json:"group_name"`
	InviteCodeID    *int64 `json:"invite_code_id"`
	LastLoginAt     string `json:"last_login_at"`
	LastLoginIP     string `json:"last_login_ip"`
	InitialPassword bool   `json:"initial_password,omitempty"`
}
type Lab struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Position    int    `json:"position"`
	Source      string `json:"source"`
	DocumentURL string `json:"document_url,omitempty"`
	GroupID     *int64 `json:"group_id"`
}
type Exercise struct {
	ID         int64  `json:"id"`
	LabID      int64  `json:"lab_id"`
	Title      string `json:"title"`
	Statement  string `json:"statement"`
	Template   string `json:"template"`
	Tests      string `json:"tests,omitempty"`
	TimeoutMS  int    `json:"timeout_ms"`
	MemoryMB   int    `json:"memory_mb"`
	Difficulty string `json:"difficulty"`
	Position   int    `json:"position"`
	Status     string `json:"status"`
	TestCount  int    `json:"test_count"`
	Kind       string `json:"kind"`
	CatalogKey string `json:"catalog_key,omitempty"`
}
type Submission struct {
	ID         int64           `json:"id"`
	UserID     int64           `json:"user_id"`
	ExerciseID int64           `json:"exercise_id"`
	Code       string          `json:"code"`
	Mode       string          `json:"mode"`
	Status     string          `json:"status"`
	Report     json.RawMessage `json:"report"`
	Created    string          `json:"created_at"`
	Title      string          `json:"title"`
	Login      string          `json:"login,omitempty"`
	HasImage   bool            `json:"has_image,omitempty"`
}

type SubmissionSummary struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	ExerciseID int64  `json:"exercise_id"`
	Mode       string `json:"mode"`
	Status     string `json:"status"`
	Review     string `json:"review,omitempty"`
	Created    string `json:"created_at"`
	Title      string `json:"title"`
	Login      string `json:"login,omitempty"`
}

type SubmissionPage struct {
	Submissions []SubmissionSummary `json:"submissions"`
	NextBefore  int64               `json:"next_before"`
}

type ExerciseProgress struct {
	ID          int64
	LabID       int64
	Title       string
	Status      string
	ElapsedMS   int64
	SubmittedMS *int64
}

// GroupAccess is used with lab alias l and the requesting account ID.
const GroupAccess = `(l.group_id IS NULL OR EXISTS(
	SELECT 1 FROM users viewer LEFT JOIN groups viewer_group ON viewer_group.name=viewer.group_name
	WHERE viewer.id=? AND (viewer.role<>'student' OR viewer_group.id=l.group_id)
))`

func (s *Store) Labs() ([]Lab, error) {
	return s.LabsFor(0)
}

func (s *Store) LabsFor(uid int64) ([]Lab, error) {
	rows, err := s.DB.Query(`SELECT l.id,l.title,l.description,l.position,l.source,l.document_url,l.group_id FROM labs l
		WHERE l.archived=0 AND (?=0 OR `+GroupAccess+`) ORDER BY l.position,l.id`, uid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Lab{}
	for rows.Next() {
		var l Lab
		if err = rows.Scan(&l.ID, &l.Title, &l.Description, &l.Position, &l.Source, &l.DocumentURL, &l.GroupID); err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	return result, rows.Err()
}

const exerciseFields = `e.id,e.lab_id,e.title,e.statement,e.template,e.tests,e.timeout_ms,e.memory_mb,e.difficulty,e.position,e.kind,e.catalog_key`

func scanExercise(row interface{ Scan(...any) error }) (e Exercise, err error) {
	err = row.Scan(&e.ID, &e.LabID, &e.Title, &e.Statement, &e.Template, &e.Tests, &e.TimeoutMS, &e.MemoryMB, &e.Difficulty, &e.Position, &e.Kind, &e.CatalogKey)
	if e.Kind == "python" {
		for _, line := range strings.Split(e.Tests, "\n") {
			if strings.TrimSpace(line) != "" {
				e.TestCount++
			}
		}
	}
	return
}
func (s *Store) Exercise(id int64) (Exercise, error) {
	return scanExercise(s.DB.QueryRow(`SELECT `+exerciseFields+` FROM exercises e JOIN labs l ON l.id=e.lab_id WHERE e.id=? AND l.archived=0 AND e.archived=0`, id))
}
func (s *Store) ExerciseFor(id, uid int64) (Exercise, error) {
	return scanExercise(s.DB.QueryRow(`SELECT `+exerciseFields+` FROM exercises e JOIN labs l ON l.id=e.lab_id
		WHERE e.id=? AND l.archived=0 AND e.archived=0 AND `+GroupAccess, id, uid))
}

func (s *Store) Exercises(uid int64) ([]Exercise, error) {
	rows, err := s.DB.Query(`WITH submission_progress AS (
		SELECT exercise_id,
			MAX(CASE WHEN mode='check' AND private_run=0 AND json_extract(report,'$.review') IS NULL AND status IN ('passed','warnings') THEN 1 ELSE 0 END) AS passed,
			MAX(CASE WHEN mode='check' AND private_run=0 AND json_extract(report,'$.review') IS NULL AND status='passed' THEN 1 ELSE 0 END) AS clean,
			1 AS started
		FROM submissions WHERE user_id=? GROUP BY exercise_id
	), latest_check AS (
		SELECT s.exercise_id,s.status FROM submissions s
		JOIN (SELECT exercise_id,MAX(id) AS id FROM submissions WHERE user_id=? AND (mode='review' OR (mode='check' AND json_extract(report,'$.review') IS NOT NULL)) GROUP BY exercise_id) latest ON latest.id=s.id
	), draft_progress AS (
		SELECT exercise_id,1 AS started FROM drafts WHERE user_id=?
	)
	SELECT `+exerciseFields+`,CASE
		WHEN latest.status IN ('review','revision','passed') THEN latest.status
		WHEN COALESCE(p.clean,0)=1 THEN 'passed'
		WHEN COALESCE(p.passed,0)=1 THEN 'warnings'
		WHEN COALESCE(p.started,0)=1 OR COALESCE(d.started,0)=1 OR v.exercise_id IS NOT NULL THEN 'in_progress'
		ELSE 'not_started' END
	FROM exercises e JOIN labs l ON l.id=e.lab_id
	LEFT JOIN submission_progress p ON p.exercise_id=e.id
	LEFT JOIN latest_check latest ON latest.exercise_id=e.id
	LEFT JOIN draft_progress d ON d.exercise_id=e.id
	LEFT JOIN exercise_visits v ON v.exercise_id=e.id AND v.user_id=?
	WHERE l.archived=0 AND e.archived=0 AND (?=0 OR `+GroupAccess+`) ORDER BY l.position,e.position,e.id`, uid, uid, uid, uid, uid, uid)
	if err != nil {
		return nil, err
	}
	es := []Exercise{}
	for rows.Next() {
		var e Exercise
		if err = rows.Scan(&e.ID, &e.LabID, &e.Title, &e.Statement, &e.Template, &e.Tests, &e.TimeoutMS, &e.MemoryMB, &e.Difficulty, &e.Position, &e.Kind, &e.CatalogKey, &e.Status); err != nil {
			rows.Close()
			return nil, err
		}
		if e.Kind == "python" {
			for _, line := range strings.Split(e.Tests, "\n") {
				if strings.TrimSpace(line) != "" {
					e.TestCount++
				}
			}
		}
		es = append(es, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return es, nil
}
func (s *Store) StudentProgress() (map[int64][]ExerciseProgress, error) {
	rows, err := s.DB.Query(`WITH submission_progress AS (
		SELECT user_id,exercise_id,
			MAX(CASE WHEN mode='check' AND private_run=0 AND json_extract(report,'$.review') IS NULL AND status IN ('passed','warnings') THEN 1 ELSE 0 END) AS passed,
			MAX(CASE WHEN mode='check' AND private_run=0 AND json_extract(report,'$.review') IS NULL AND status='passed' THEN 1 ELSE 0 END) AS clean,
			1 AS started
		FROM submissions GROUP BY user_id,exercise_id
	), latest_check AS (
		SELECT s.user_id,s.exercise_id,s.status,json_extract(s.report,'$.exercise_elapsed_ms') AS elapsed_ms FROM submissions s
		JOIN (SELECT user_id,exercise_id,MAX(id) AS id FROM submissions WHERE (mode='review' OR (mode='check' AND json_extract(report,'$.review') IS NOT NULL)) GROUP BY user_id,exercise_id) latest ON latest.id=s.id
	), draft_progress AS (
		SELECT user_id,exercise_id,1 AS started FROM drafts GROUP BY user_id,exercise_id
	)
	SELECT u.id,e.id,e.lab_id,e.title,CASE
		WHEN latest.status IN ('review','revision','passed') THEN latest.status
		WHEN COALESCE(p.clean,0)=1 THEN 'passed'
		WHEN COALESCE(p.passed,0)=1 THEN 'warnings'
		WHEN COALESCE(p.started,0)=1 OR COALESCE(d.started,0)=1 OR v.exercise_id IS NOT NULL THEN 'in_progress'
		ELSE 'not_started' END,COALESCE(v.elapsed_ms,0),latest.elapsed_ms
	FROM users u CROSS JOIN exercises e JOIN labs l ON l.id=e.lab_id
	LEFT JOIN submission_progress p ON p.user_id=u.id AND p.exercise_id=e.id
	LEFT JOIN latest_check latest ON latest.user_id=u.id AND latest.exercise_id=e.id
	LEFT JOIN draft_progress d ON d.user_id=u.id AND d.exercise_id=e.id
	LEFT JOIN exercise_visits v ON v.exercise_id=e.id AND v.user_id=u.id
	WHERE u.role='student' AND l.archived=0 AND e.archived=0 AND (l.group_id IS NULL OR l.group_id=(SELECT id FROM groups WHERE name=u.group_name))
	ORDER BY u.id,l.position,e.position,e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]ExerciseProgress{}
	for rows.Next() {
		var uid int64
		var e ExerciseProgress
		if err = rows.Scan(&uid, &e.ID, &e.LabID, &e.Title, &e.Status, &e.ElapsedMS, &e.SubmittedMS); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], e)
	}
	return out, rows.Err()
}

func (s *Store) Submissions(uid, exercise int64, all bool, student, before int64, limit int) (SubmissionPage, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	query := `SELECT s.id,s.user_id,s.exercise_id,s.mode,s.status,COALESCE(json_extract(s.report,'$.review'),''),s.created_at,e.title,u.full_name FROM submissions s JOIN exercises e ON e.id=s.exercise_id JOIN users u ON u.id=s.user_id JOIN labs l ON l.id=e.lab_id WHERE 1=1`
	args := []any{}
	if !all {
		query += ` AND s.user_id=? AND ` + GroupAccess
		args = append(args, uid, uid)
	} else {
		query += ` AND s.private_run=0`
		if student > 0 {
			query += ` AND s.user_id=?`
			args = append(args, student)
		}
	}
	if exercise > 0 {
		query += ` AND s.exercise_id=?`
		args = append(args, exercise)
	}
	if before > 0 {
		query += ` AND s.id<?`
		args = append(args, before)
	}
	query += ` ORDER BY s.id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return SubmissionPage{}, err
	}
	defer rows.Close()
	out := SubmissionPage{Submissions: []SubmissionSummary{}}
	for rows.Next() {
		var v SubmissionSummary
		if err = rows.Scan(&v.ID, &v.UserID, &v.ExerciseID, &v.Mode, &v.Status, &v.Review, &v.Created, &v.Title, &v.Login); err != nil {
			return SubmissionPage{}, err
		}
		out.Submissions = append(out.Submissions, v)
	}
	if err = rows.Err(); err != nil {
		return SubmissionPage{}, err
	}
	if len(out.Submissions) > limit {
		out.Submissions = out.Submissions[:limit]
		out.NextBefore = out.Submissions[len(out.Submissions)-1].ID
	}
	return out, nil
}
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
