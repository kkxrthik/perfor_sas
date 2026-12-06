package migrations

import "embed"

// Files embeds all SQL migration files so migrations can run from the compiled binary.
//
//go:embed *.sql
var Files embed.FS
