// Package migrations embeds the SQL schema so the server can apply it
// idempotently at startup — no separate migration step to forget.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
