// Package migrations embeds Lookout's goose SQL migrations.
//
// Files are numbered sequentially (00001_, 00002_, …). Two branches that add
// the same number collide loudly, so renumber yours when you rebase. Only
// `lookout migrate` applies them; the api and worker never do.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
