// Package migrations holds the forward-only changes to Veratheon's own
// tables, applied in order by internal/store. A file is named
// NNNN_<concern>.sql; NNNN is the schema version it brings a file to.
//
// Until launch there are no users and no data, so these files are edited in
// place as the initial schema rather than appended to. After launch a
// shipped file is never changed again.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
