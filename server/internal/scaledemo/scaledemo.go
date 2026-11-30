// Package scaledemo holds the SQL that fills the scale demo, a local
// fake-mode stack with a large Organization in it, for seeing how the web UI
// copes at scale. `mise run demo:scale` runs it (mise-tasks/demo/scale); see
// "See the UI at scale" in CONTRIBUTING.md.
//
// The stack is filled in three steps, all as the owner role:
//
//  1. Prepare, on the freshly migrated database, before anything else writes
//     to it: it keeps the low audit log IDs free for the seed's history.
//  2. The task's bootstrap, through the API as the fake Platform operator:
//     the Organizations, Entra tenants, Key Vault connections and Mail
//     connection, whose client secrets only the API can encrypt.
//  3. Seed, by SQL: everything else.
//
// Refresh brings what's dated relative to now, such as the last sync and the
// rotations in progress, back to now, for a stack that was seeded a while ago.
//
// Nothing in Lookout imports this package. Its test applies the SQL to a
// freshly migrated database, so a migration that breaks the seed fails it.
package scaledemo

import _ "embed"

// Prepare is the SQL to run once the database is migrated, before the API
// writes anything to it.
//
//go:embed prepare.sql
var Prepare string

// Seed is the SQL that fills the stack, after the bootstrap.
//
//go:embed seed.sql
var Seed string

// Refresh is the SQL that re-dates a seeded stack's recent activity to now.
//
//go:embed refresh.sql
var Refresh string
