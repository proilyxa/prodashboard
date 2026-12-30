package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/proilyxa/prodashboard/internal/auth"
)

const authSchema = `
CREATE TABLE IF NOT EXISTS auth_password (
	id   INTEGER PRIMARY KEY CHECK (id = 1),
	hash TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS auth_sessions (
	id      TEXT PRIMARY KEY,
	created INTEGER NOT NULL
);
`

func (s *Store) LoadAuth() (string, []auth.Session, error) {
	var hash string
	if err := s.db.QueryRow(`SELECT hash FROM auth_password WHERE id = 1`).Scan(&hash); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.db.Query(`SELECT id, created FROM auth_sessions`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var out []auth.Session
	for rows.Next() {
		var id string
		var created int64
		if err := rows.Scan(&id, &created); err != nil {
			return "", nil, err
		}
		out = append(out, auth.Session{ID: id, Created: time.Unix(created, 0)})
	}
	return hash, out, rows.Err()
}

func (s *Store) SetPassword(hash string, keep []auth.Session) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM auth_sessions`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM auth_password`); err != nil {
		return err
	}
	if hash != "" {
		if _, err := tx.Exec(`INSERT INTO auth_password (id, hash) VALUES (1, ?)`, hash); err != nil {
			return err
		}
	}
	for _, k := range keep {
		if _, err := tx.Exec(`INSERT INTO auth_sessions (id, created) VALUES (?, ?)`, k.ID, k.Created.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AddSession(v auth.Session) error {
	_, err := s.db.Exec(`INSERT INTO auth_sessions (id, created) VALUES (?, ?)`, v.ID, v.Created.Unix())
	return err
}

func (s *Store) DeleteSessions(ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM auth_sessions WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
