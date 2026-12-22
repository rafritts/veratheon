// Package sqlite is the one place that knows how a workspace file is opened.
//
// A workspace file is always a plain, self-contained SQLite file in rollback
// journal mode: no write-ahead log, no side files. That is what is uploaded,
// what is cached, and what a customer downloads.
package sqlite

import (
	"context"
	"database/sql"
	"net/url"

	"github.com/rafritts/veratheon-tyrant/internal/obs"

	_ "modernc.org/sqlite" // the driver
)

// OpenWork opens a file a checkout is building. Exactly one connection: the
// checkout is the only writer, and one connection keeps every statement on
// the same transaction state.
//
// Durability on the local disk is switched off on purpose. The local file is
// never the only copy of anything acknowledged; the upload is what counts.
func OpenWork(path string) (*sql.DB, error) {
	q := url.Values{}
	// Defensive mode, as SQLite advises for running untrusted SQL: the
	// driver sets it only at open. Untrusted schemas are turned off per
	// call by Harden.
	q.Add("_defensive", "1")
	q.Add("_pragma", "journal_mode(DELETE)")
	q.Add("_pragma", "synchronous(OFF)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, obs.E(obs.Internal, "open work file", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// OpenRead opens an installed workspace file for reading. Installed files
// are replaced by rename and never changed in place, so the connection is
// opened immutable: no locks, no side files, nothing written.
func OpenRead(path string) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_defensive", "1")
	q.Add("mode", "ro")
	q.Add("immutable", "1")
	q.Add("_pragma", "query_only(ON)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, obs.E(obs.Internal, "open file for reading", err)
	}
	return db, nil
}

// Verify checks that the file at path is a sound SQLite database. It is the
// check run on every file pulled from the store, and on a retained copy
// before it is restored.
func Verify(path string) error {
	db, err := OpenRead(path)
	if err != nil {
		return err
	}
	defer db.Close()
	return VerifyDB(context.Background(), db)
}

// VerifyDB runs the integrity check on an open database.
func VerifyDB(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA quick_check")
	if err != nil {
		return obs.E(obs.WorkspaceDamaged, "run integrity check", err)
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return obs.E(obs.WorkspaceDamaged, "read integrity check", err)
		}
		if line != "ok" {
			// The check's text can name tables, so it is not put in the error.
			return obs.E(obs.WorkspaceDamaged, "integrity check reported problems", nil)
		}
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.WorkspaceDamaged, "integrity check", err)
	}
	return nil
}
