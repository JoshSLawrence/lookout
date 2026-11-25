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

Run the checks CI runs, from the repository root:

```sh
mise run lint       # every linter
mise run test       # Go, web unit, shell helper and Compose hardening tests
mise run test:e2e   # Playwright against the Compose stack, then the email checks
```

- Add or update tests for what you change. Don't skip, delete or loosen a
  failing test to get a pass; a failing test is a finding.
- Start each Go test of a package that checks it (`internal/paralleltest`), such
  as `httpapi`, with `parallel(t)` or `t.Parallel()`, so that it runs beside the
  others. One that can't goes in the package's list of serial tests, with why.
- Check a query's time with `perftest.CheckBudget`, in a test whose name ends in
  `Performance`. `mise run test:go` runs those again without the race detector,
  where their budgets count.
- Fix what a linter reports rather than suppressing it. If a suppression is
  really the right answer, explain why in the pull request.
- `openapi.yaml` is the source of truth for the API. After changing it or a
  SQL query, run `mise run gen` and commit the generated code.
- After a deliberate UI change, run `mise run test:e2e:update-snapshots`
  and review the changed screenshots before committing them.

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
  - the code reaches no known vulnerability in the Go modules (govulncheck),
    and the web app's production dependencies have no known high or
    critical one (`pnpm audit`);
  - the Go tests and the web unit tests pass;
  - regenerating code from `openapi.yaml` and the SQL queries changes nothing;
  - the API matches its contract (Schemathesis);
  - the Playwright end-to-end, screenshot and accessibility tests pass;
  - the commit history contains no secrets.

  A pull request that changes only documentation runs just the secret scan.
  A separate image scan, which isn't a required check, runs Trivy on the
  built images when they or the lockfiles change, and weekly.

## Security issues

Don't report a vulnerability in a public issue. Report it privately, as
[`SECURITY.md`](SECURITY.md) describes.

## Conduct

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).
