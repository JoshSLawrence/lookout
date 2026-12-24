# Contributing to Lookout

Thanks for helping. This page covers how to set up, what a pull request
needs, and where to report a security issue.

## Set up

Follow the [quick start](README.md#quick-start): install
[mise](https://mise.jdx.dev/getting-started.html) and Docker, then run
`mise trust`, `mise install` and `mise run setup`. Setup installs the
dependencies, the pre-commit hooks and a `.env`. The [Tasks](README.md#tasks)
table lists what you can run; `mise tasks` lists everything.

Read [`GLOSSARY.md`](GLOSSARY.md) before naming things, and use its terms in
code, API paths, UI text and tests. [`docs/adr/`](docs/adr) records the
decisions behind the design; if a change goes against one, say so in the pull
request.

## Before you open a pull request

Run the linters, and the tests your change affects, from the repository root.
You don't have to run the full suites: CI runs everything on the pull request,
and nothing merges until it passes.

```sh
mise run lint                # every linter, whatever you changed
mise run test:go --changed   # then the checks that fit your change
```

| What you changed | What to run |
| --- | --- |
| Go code, SQL queries or migrations | `mise run test:go --changed` |
| The API: `openapi.yaml`, or how a handler validates or answers | `mise run test:contract` and `mise run test:go --changed` |
| The web app | `mise run test:web`, and `mise run test:e2e <spec>` for the pages it changes |
| A component in `web/src/components/ui/` | The same, with `mise run test:e2e components visual` |
| A colour token | The same, and `mise run test:go --changed`, as the emails use the tokens too |
| An email template | `mise run test:emails` and `mise run test:go ./internal/notify` |
| `mise-tasks/`, or `ci.yml` or `release.yml` in `.github/workflows/` | `mise run test:shell` |
| A Compose file | `mise run test:compose` |
| Go or web dependencies | That side's tests, and `mise run audit:go` or `mise run audit:web` |

A pass on a Mac doesn't prove that CI will pass. Linux's fonts are wider, for one,
and have overflowed layouts that fitted on a Mac.

- Add or update tests for what you change. Don't skip, delete or loosen a
  failing test to get a pass; a failing test is a finding.
- Start each Go test of a package that checks it (`internal/paralleltest`), such
  as `httpapi`, with `parallel(t)` or `t.Parallel()`, so that it runs beside the
  others. One that can't goes in the package's list of serial tests, with why.
- Check a query's time with `perftest.CheckBudget`, in a test whose name ends in
  `Performance`. `mise run test:go` runs those again without the race detector,
  where their budgets count: over its budget a query logs, and past three times
  it, fails. A busy machine can slow a query that much, so check its plan with
  EXPLAIN as well; that's what catches a slower one.
- `mise run test:go` starts a Postgres of its own for the integration tests.
  To use another, set `LOOKOUT_TEST_DATABASE_URL` to a server whose user can
  create databases and roles, with the `pg_trgm` and `unaccent` extensions
  installed, as the official `postgres` image has them: every test database
  gets both, as a deployment's does.
- Fix what a linter reports rather than suppressing it. If a suppression is
  really the right answer, explain why in the pull request.
- `openapi.yaml` is the source of truth for the API. After changing it or a
  SQL query, run `mise run gen` and commit the generated code.
- After a deliberate UI change, run `mise run test:e2e:update-snapshots`,
  or name the spec files to re-render only theirs, such as
  `mise run test:e2e:update-snapshots visual`, and review the changed
  screenshots before committing them. After a
  deliberate change to the colour tokens, run
  `mise run test:e2e --update-snapshots --all` instead: a small change to every
  colour can stay inside the screenshots' tolerance, so the first rewrites
  only some of the baselines, and the rest keep the old colours. Exact
  colours are checked apart from the screenshots, in
  `web/e2e/components.spec.ts`.

## Run tests while you work

Run only what your change could break. These narrow a suite to that, while you
work and before you open a pull request.

```sh
mise run test:go --changed           # the Go packages that your change could affect
mise run test:go ./internal/httpapi  # packages you name
mise run test:e2e key-vaults         # spec files whose paths match
mise run test:e2e --no-build --grep 'rotation' # tests whose titles match, with the images there are
```

- `test:go --changed` compares with where your branch left `origin/main`
  (`--base` names another), uncommitted and untracked files included. It runs
  the packages that changed and those whose tests are built from them, and the
  tests that could read files outside their own package. When it can't place a change
  for certain, such as one to `go.mod`, `openapi.yaml` or `mise.toml`, it runs
  every package and says why.
- `--no-build` tests the images as they were last built, so leave it out after
  changing `server/` or `web/src`. Naming specs or `--grep` leaves out the email
  samples.
- The full runs never skip a test or take a result from a cache.

### Several checkouts at once

Worktrees and agents can run suites side by side, on one machine, with no set-up.

- **Ports.** In a linked Git worktree, the mise tasks use host ports and a
  Compose subnet of that worktree's own (ports 20016 to 24079), and say which. They
  stay the same for as long as the worktree exists. The main checkout and CI
  use the usual ones (8080 and so on). What you set in `.env` or the environment
  wins. If a port is taken, the task fails and names the variable to set.
  `docker compose up`, run directly, reads only `.env`, so in a worktree start
  the stack with a mise task, or set the ports it prints in `.env`.
- **Load.** Two heavy suites (`test:go` in full, with `httpapi` or
  with more than a few quick packages, `test:e2e`, `test:contract` and `test:emails`) run at once on a machine; on 18 cores or more, one for every
  6. Another waits, and says for which. How many tests a suite runs at
  once depends on how many suites there are when it starts: alone, it gets the
  whole machine. A suite that's killed never leaves a lock behind. CI has no limit.

| Variable | What it does |
| --- | --- |
| `LOOKOUT_TEST_LIMIT=off` | Run now, without waiting or sharing |
| `LOOKOUT_TEST_SUITES` | How many heavy suites run at once |
| `LOOKOUT_TEST_JOBS` | How many cores a suite may use, whatever else runs. Playwright gets half as many workers |
| `LOOKOUT_TEST_WAIT` | How many seconds to wait before failing (3600) |
| `LOOKOUT_TEST_STATE_DIR` | Where the locks and the worktrees' numbers are (`~/.cache/lookout`) |

**Agents:** use the mise tasks rather than `go test`, `playwright` or
`docker compose up`, so that the limit counts your run. Don't set ports, a
`COMPOSE_PROJECT_NAME` or `LOOKOUT_TEST_LIMIT=off` unless you're told to. A suite
that's waiting for another isn't stuck: it prints a line each minute, so run it in the
background if your commands time out. Stop your worktree's stacks when you've
finished: `docker compose down --volumes`, and
`docker compose --file compose.go-test.yaml down`.

## Web UI

[`docs/design/direction.md`](docs/design/direction.md) is the design system:
colour, type, spacing, components and motion, in light and dark themes.

- Use only its semantic colour tokens, such as `bg-surface`, `text-fg-2` and
  `--accent`, never raw palette classes (`bg-stone-100`) or hex values. To add
  a colour, add a token for both themes in `web/src/index.css` and in
  `direction.md` in the same change; a test fails if the two disagree.
- Build pages from the components in `web/src/components/ui/`. In
  development, `/dev/components` shows each one in every variant; when you add
  or change a component, add it there too.
- Follow the page rules in `direction.md` (§3, Page rules) when you add or
  change a page or section. They're defaults: if a feature truly needs something
  different, explain why in the pull request. If the same exception comes up
  twice, change the rule there in that pull request.

### See the UI at scale

The scale demo is a fake-mode stack with one large Organization in it, to see
how pages cope with long lists, long names and many of everything: Contoso
has about 10,000 members, 300 Teams, 5,000 app registrations, 13,000 client
secrets, 500 Rotation bindings and 44,000 audit entries.

```sh
mise run demo:scale            # build, start and seed it, then say how to sign in
mise run demo:scale            # again: re-date its syncs and rotations in progress to now
mise run demo:scale --build    # rebuild it from this checkout, as after changing web/ or pulling main, keeping its data
mise run demo:scale --reseed   # remove it and its data, and seed it from scratch
mise run demo:scale:down       # remove its containers, volume, images and passwords
```

Open <http://localhost:18600> and pick an identity on the fake sign-in page:

| Persona | What they see |
| --- | --- |
| Avery Operator | Platform operator and Contoso's Organization admin: everything |
| Blake Member | Team owner of Payments Platform (about 500 members and 420 app registrations) and one more Team, and a member of two others |
| Dana Invitee | A member of three Teams, in two Organizations, so she has the Organization switcher |

To switch persona, open <http://localhost:18600/api/v1/auth/login>.

- **Apart from the other stacks.** It's compose.yaml's stack with
  `compose.scale.yaml`, under the Compose project `lookout-scale`, on ports
  18600 (web), 54600 (Postgres), 18625 and 18626 (Mailpit), with the subnet
  172.16.255.0/24, which no worktree gets. `LOOKOUT_SCALE_PROJECT`,
  `LOOKOUT_SCALE_WEB_PORT`, `LOOKOUT_SCALE_POSTGRES_PORT`,
  `LOOKOUT_SCALE_MAILPIT_UI_PORT`, `LOOKOUT_SCALE_MAILPIT_SMTP_PORT` and
  `LOOKOUT_SCALE_SUBNET` change them, to run another beside it; the project
  must be `lookout-scale` or `lookout-scale-<name>`. It reads nothing from
  `.env` and always runs in fake mode, so it never reaches Entra, Key Vault,
  Microsoft Graph or real email. Its database passwords and master key are
  made when it starts, in `$XDG_STATE_HOME/lookout/scale-demo/`, by default
  `~/.local/state/lookout/scale-demo/`. Its tasks refuse, and never stop or
  remove, a project with containers that another checkout started or that
  `compose.scale.yaml` didn't start.
- **Seeded, then still.** The worker is off, so nothing syncs, rotates, cleans
  up or sends email. What you do in the UI still writes to the database; email
  it would send waits in the job queue. The bootstrap makes the Organizations
  and connections through the API, and SQL in `server/internal/scaledemo` makes
  the rest. `TestSeedApplies` applies that SQL to a freshly migrated database,
  so a migration that breaks it fails `mise run test:go`. When you change the
  schema, fix the seed in the same change. If `--build` brings migrations
  that the seeded data can't take, it says so: run `--reseed`.
- **Known gaps.** Two of the six Entra tenants, Northwind Traders and a second
  B2C one, aren't fake Graph tenants, so the seed gives them a copy of
  Contoso's encrypted connection client secret: anything that used it, such as
  a sync from the tenant's page, would fail. Running `mise run demo:scale`
  again re-dates only the last syncs and the dozen rotations in progress,
  which show as in progress for 70 minutes; everything else, such as expiry
  dates and the audit log, ages from when it was seeded, until `--reseed`.
  Only `--reseed` and `demo:scale:down` remove a seed that finished; a plain
  run starts over only when it finds no data, or a seed that its passwords
  file shows never finished, and otherwise stops and says what to do. A
  project left with only its database volume, and no containers, is checked
  by its name alone: `--reseed` and `demo:scale:down` remove a
  `lookout-scale` or `lookout-scale-<name>` volume whichever checkout made it.
  A second `mise run demo:scale` that starts while another is still seeding
  the same stack starts it over.

## Commits and pull requests

- Write commit messages and pull request titles as
  [Conventional Commits](https://www.conventionalcommits.org/), such as
  `feat(web): …`, `fix(api): …` or `docs: …`. Mark a breaking change with `!`.
- Name branches the same way, such as `feat/team-filters`.
- Pull requests merge only by squashing, so the title becomes the commit on
  `main`. Keep each one to a single change.
- A pull request merges once it's up to date with `main` and CI passes. CI
  checks that:
  - the linters pass (Go, TypeScript, ESLint, Prettier, the OpenAPI spec,
    GitHub Actions workflows, shell scripts and the Helm chart), along with
    the shell helper tests and the Compose hardening checks;
  - the Go tests and the web unit tests pass;
  - regenerating code from `openapi.yaml` and the SQL queries changes nothing;
  - the API matches its contract (Schemathesis);
  - the Playwright end-to-end, screenshot and accessibility tests pass;
  - the commit history contains no secrets.

  A pull request that changes only documentation runs just the secret scan.
  Checks for known vulnerabilities run every night, and on a pull request only
  if it changes something that can alter their result: Go or web dependencies,
  `mise.toml` or `mise.lock`, the workflows, or the checks themselves (the
  `audits` filter in `.github/workflows/ci.yml`). There a finding fails `lint`,
  and so blocks the merge. They check that the code reaches no known
  vulnerability in the Go modules (govulncheck), that the web app's production
  dependencies have no known high or critical one (`pnpm audit`), and that the
  workflows use no known-vulnerable action (zizmor's online audits).

  A separate image scan, which isn't a required check, runs Trivy on the
  built images when they or the lockfiles change, and weekly.

### Before you merge or deploy

CI also runs on `main` each night. Before merging a pull request or deploying,
check that the newest scheduled run passed:

```sh
gh run list --workflow ci.yml --branch main --event schedule --limit 5
```

If it failed, stop: merge and deploy nothing until someone has looked into it.
After a night with no new commit on `main`, the run only checks for known
vulnerabilities, so its pass doesn't clear a failed test from the night before.

## Release

Pushing a `v*` tag, such as `v1.2.3`, to a commit on `main` releases it
(`.github/workflows/release.yml`). The workflow, in this order:

1. checks that the tag is a version and its commit is on `main`;
2. runs all of CI on that commit;
3. builds the server and web images for amd64 and arm64, and pushes them to
   ghcr.io without a tag, by digest;
4. scans those digests, on both platforms, as `mise run audit:images` does;
5. tags both images with the version (`1.2.3`, `1.2` and `latest`; a
   pre-release such as `v1.2.3-rc.1` gets only `1.2.3-rc.1`).

If it fails before step 5, no version's tag points at a new image. At most,
untagged images are left on ghcr.io: nothing uses them, and you can delete them
from the package's page. If the cause was a passing one, re-run the failed jobs.
If the code or an image needs a fix, merge it to `main` and release that commit
as the next version. If step 5 itself fails, one image may have its tags without
the other: re-run the failed jobs at once, which tags both and builds nothing.

A tag runs the workflow as it was in the tagged commit, so don't tag a commit
from before these checks were added.

## Security issues

Don't report a vulnerability in a public issue. Report it privately, as
[`SECURITY.md`](SECURITY.md) describes.

## Conduct

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).
