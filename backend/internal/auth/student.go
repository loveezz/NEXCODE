package auth

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
	"nexcode/internal/store"
)

var studentDummyHash, _ = store.StudentPasswordHash("nexcode-student-timing-placeholder")

func (s *Service) StudentLogin(w http.ResponseWriter, login, password, ip, previous string) (store.User, error) {
	var uid int64
	var hash string
	err := s.Store.DB.QueryRow(`SELECT c.user_id,c.password_hash FROM student_credentials c JOIN users u ON u.id=c.user_id
		WHERE c.login=? AND u.role='student' AND u.blocked=0`, login).Scan(&uid, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		bcrypt.CompareHashAndPassword([]byte(studentDummyHash), []byte(password))
		return store.User{}, ErrDenied
	}
	if err != nil {
		return store.User{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return store.User{}, ErrDenied
	}
	tx, err := s.Store.DB.Begin()
	if err != nil {
		return store.User{}, err
	}
	defer tx.Rollback()
	var valid bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM student_credentials c JOIN users u ON u.id=c.user_id JOIN groups g ON g.name=u.group_name
		WHERE c.user_id=? AND c.password_hash=? AND u.role='student' AND u.blocked=0)`, uid, hash).Scan(&valid); err != nil {
		return store.User{}, err
	}
	if !valid {
		return store.User{}, ErrDenied
	}
	sid, expiry, err := s.issueTx(tx, uid, "student", ip, previous)
	if err != nil {
		return store.User{}, err
	}
	if err = tx.Commit(); err != nil {
		return store.User{}, err
	}
	u, err := s.Store.User(uid)
	if err == nil {
		s.cookie(w, sid, expiry)
		s.log(u.FullName, u.GroupName, ip, "success", "student")
	}
	return u, err
}

func (s *Service) ChangeStudentPassword(uid int64, session, current, next string) error {
	var previous string
	err := s.Store.DB.QueryRow(`SELECT password_hash FROM student_credentials WHERE user_id=?`, uid).Scan(&previous)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(previous), []byte(current)) != nil {
		return ErrDenied
	}
	hash, err := store.StudentPasswordHash(next)
	if err != nil {
		return err
	}
	tx, err := s.Store.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE student_credentials SET password_hash=?,initial_password=0 WHERE user_id=? AND password_hash=?
		AND EXISTS(SELECT 1 FROM sessions WHERE id=? AND user_id=? AND expires>?)`, hash, uid, previous, session, uid, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return ErrDenied
	}
	if _, err = tx.Exec(`DELETE FROM sessions WHERE user_id=? AND id<>?`, uid, session); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) ResetStudentPassword(uid int64) error {
	var login string
	if err := s.Store.DB.QueryRow(`SELECT login FROM student_credentials WHERE user_id=?`, uid).Scan(&login); err != nil {
		return err
	}
	hash, err := store.StudentPasswordHash(login)
	if err != nil {
		return err
	}
	tx, err := s.Store.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE student_credentials SET password_hash=?,initial_password=1 WHERE user_id=?`, hash, uid); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM sessions WHERE user_id=?`, uid); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) StudentDenied(login, ip string) {
	var uid sql.NullInt64
	var name, group string
	err := s.Store.DB.QueryRow(`SELECT u.id,u.full_name,u.group_name FROM student_credentials c JOIN users u ON u.id=c.user_id WHERE c.login=?`, login).Scan(&uid, &name, &group)
	if errors.Is(err, sql.ErrNoRows) {
		name = login
	} else if err != nil {
		slog.Error("login audit identity lookup failed")
		return
	}
	s.log(name, group, ip, "denied", "student")
	if _, err = s.Store.DB.Exec(`INSERT INTO login_events(user_id,full_name,group_name,ip,success,reason,kind,created_at) VALUES(?,?,?,?,0,'denied','student',?)`, uid, name, group, ip, store.Now()); err != nil {
		slog.Error("login audit persistence failed")
	}
}
