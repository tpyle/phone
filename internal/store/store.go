// Package store keeps rooms in a SQLite database.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // the driver, which needs no CGO
)

// schemaVersion is stored in the database as its user_version.
const schemaVersion = 1

// Store is a database of rooms. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens the database file at path, creating it if needed. The directory
// must exist.
//
// The database stays locked until Close, because two servers with the same rooms
// would overwrite each other's games. If it is locked already, Open waits for up
// to wait, which lets a new server take over from one that is shutting down.
func Open(path string, wait time.Duration) (*Store, error) {
	params := url.Values{"_txlock": {"immediate"}, "_pragma": {
		fmt.Sprintf("busy_timeout(%d)", wait.Milliseconds()),
		"locking_mode(exclusive)",
		"journal_mode(wal)",
		"synchronous(normal)",
		"temp_store(memory)", // containers may have no directory for it
	}}
	name := "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + params.Encode()
	db, err := sql.Open("sqlite", name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// The lock belongs to a connection, so there has to be exactly one.
	db.SetMaxOpenConns(1)
	if err := prepare(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// prepare creates the schema. Its write transaction also acquires the lock.
func prepare(db *sql.DB) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("database has version %d, but this program only knows %d", version, schemaVersion)
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS rooms (
		code TEXT PRIMARY KEY,
		data BLOB NOT NULL
	) STRICT`); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Load returns the data of all rooms by their code.
func (s *Store) Load() (map[string][]byte, error) {
	rows, err := s.db.Query("SELECT code, data FROM rooms")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	rooms := map[string][]byte{}
	for rows.Next() {
		var code string
		var data []byte
		if err := rows.Scan(&code, &data); err != nil {
			return nil, err
		}
		rooms[code] = data
	}
	return rooms, rows.Err()
}

// Save stores the data of a room, replacing what was stored for the code.
func (s *Store) Save(code string, data []byte) error {
	_, err := s.db.Exec(`INSERT INTO rooms (code, data) VALUES (?, ?)
		ON CONFLICT (code) DO UPDATE SET data = excluded.data`, code, data)
	return err
}

// Delete removes a room. Deleting an unknown room is not an error.
func (s *Store) Delete(code string) error {
	_, err := s.db.Exec("DELETE FROM rooms WHERE code = ?", code)
	return err
}

// Close closes and unlocks the database.
func (s *Store) Close() error { return s.db.Close() }
