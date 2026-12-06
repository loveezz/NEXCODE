package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

func ValidStudentLogin(login string) bool {
	return len(login) > 0 && len(login) <= 72 && strings.IndexFunc(login, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func StudentPasswordHash(login string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(login), bcrypt.DefaultCost)
	return string(hash), err
}

func saveInitialStudent(tx *sql.Tx, uid int64, login string) error {
	hash, err := StudentPasswordHash(login)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO student_credentials(user_id,login,password_hash) VALUES(?,?,?)`, uid, login, hash)
	return err
}

// ProvisionRosterStudent attaches existing work to a roster entry when the
// name has one unassigned profile in the same group. Otherwise it creates one.
func ProvisionRosterStudent(tx *sql.Tx, inviteID int64, name, group, code, initialHash string) error {
	var uid int64
	err := tx.QueryRow(`SELECT id FROM users WHERE invite_code_id=? AND role='student'`, inviteID).Scan(&uid)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = tx.QueryRow(`SELECT MIN(id) FROM users WHERE full_name=? AND group_name=? AND role='student' AND invite_code_id IS NULL HAVING COUNT(*)=1`, name, group).Scan(&uid)
	if err == nil {
		_, err = tx.Exec(`UPDATE users SET invite_code_id=? WHERE id=?`, inviteID, uid)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := tx.Exec(`INSERT INTO users(full_name,group_name,invite_code_id,role) VALUES(?,?,?,'student')`, name, group, inviteID)
	if err != nil {
		return err
	}
	uid, err = res.LastInsertId()
	if err != nil {
		return err
	}
	if initialHash == "" {
		initialHash, err = StudentPasswordHash(code)
		if err != nil {
			return err
		}
	}
	var existing int64
	err = tx.QueryRow(`SELECT user_id FROM student_credentials WHERE login=?`, code).Scan(&existing)
	if err == nil {
		return provisionNumericLogin(tx, uid)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`INSERT INTO student_credentials(user_id,login,password_hash) VALUES(?,?,?)`, uid, code, initialHash)
	return err
}

func provisionNumericLogin(tx *sql.Tx, uid int64) error {
	login := strconv.FormatInt(uid, 10)
	for suffix := 0; ; suffix++ {
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM student_credentials WHERE login=?)`, login).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return saveInitialStudent(tx, uid, login)
		}
		login = fmt.Sprintf("student-%d-%d", uid, suffix+1)
	}
}

func (s *Store) migrateStudents() error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var migrated bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM settings WHERE key='student_passwords_v1')`).Scan(&migrated); err != nil || migrated {
		return err
	}
	if _, err = tx.Exec(`UPDATE users SET group_name='АРХИВ' WHERE role='student' AND trim(group_name)='';
		INSERT OR IGNORE INTO groups(name) SELECT DISTINCT group_name FROM users WHERE role='student';
		DELETE FROM sessions WHERE kind='student';
		UPDATE users SET session_uuid=NULL WHERE role='student'`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT u.id FROM users u LEFT JOIN student_credentials c ON c.user_id=u.id WHERE u.role='student' AND c.user_id IS NULL ORDER BY u.id`)
	if err != nil {
		return err
	}
	var missing []int64
	for rows.Next() {
		var uid int64
		if err = rows.Scan(&uid); err != nil {
			rows.Close()
			return err
		}
		missing = append(missing, uid)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, uid := range missing {
		if err = provisionNumericLogin(tx, uid); err != nil {
			return err
		}
	}
	rows, err = tx.Query(`SELECT i.id,i.full_name,g.name,i.code FROM invite_codes i JOIN groups g ON g.id=i.group_id ORDER BY i.id`)
	if err != nil {
		return err
	}
	type rosterEntry struct {
		id                int64
		name, group, code string
	}
	var roster []rosterEntry
	for rows.Next() {
		var entry rosterEntry
		if err = rows.Scan(&entry.id, &entry.name, &entry.group, &entry.code); err != nil {
			rows.Close()
			return err
		}
		roster = append(roster, entry)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, entry := range roster {
		if err = ProvisionRosterStudent(tx, entry.id, entry.name, entry.group, entry.code, ""); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO settings(key,value) VALUES('student_passwords_v1','1')`); err != nil {
		return err
	}
	return tx.Commit()
}
