// Package store is a scaffold for a planned SQLite state database at
// ~/.busboy/busboy.db, using the pure-Go driver modernc.org/sqlite (no cgo).
// Nothing writes to it yet, so the driver is not linked.
package store

import _ "embed"

// Schema is the planned schema, applied by the first command that writes to the database.
//
//go:embed schema.sql
var Schema string

// DefaultPath is where the database will live.
const DefaultPath = "~/.busboy/busboy.db"
