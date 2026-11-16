<img src="assets/icon.svg" width="64" height="64" alt="">

# Lookout

Lookout is an open source, self-hosted app that tracks the client secrets on
Entra app registrations, assigns each app registration to a Team that owns it,
and rotates client secrets into Key Vault before they expire.

It's early: the repository currently holds the walking skeleton that later
work builds on. [`GLOSSARY.md`](GLOSSARY.md) defines the domain language and
[`docs/adr/`](docs/adr) records the decisions behind it.

## Quick start

You need [mise](https://mise.jdx.dev/getting-started.html) and Docker.

```sh
mise trust              # once per clone: lets mise run this repo's tasks
mise install            # installs the pinned Go, Node, pnpm and tooling
mise run setup          # installs dependencies, pre-commit hooks and .env
```

Then run the stack, in fake mode, either way:

- **From source:** `mise run dev` starts Postgres and Mailpit in Docker,
  applies migrations, and runs the API, worker and Vite dev server with
  reloading.
- **In containers:** `docker compose up` builds and runs everything.
  Stop it with `docker compose down`.

Either way, open <http://localhost:8080>. Mailpit's inbox is at
<http://localhost:8025>.

## Layout

| Path            | What's there                                                      |
| --------------- | ----------------------------------------------------------------- |
| `openapi.yaml`  | The API contract, and the source of truth for generated code      |
| `server/`       | The Go server: one binary with `api`, `worker` and `migrate` modes |
| `web/`          | The React web app (Vite, TanStack Router and Query, Tailwind)     |
| `compose.yaml`  | Postgres, migrate, api, worker, web and Mailpit                   |
| `compose.test.yaml` | Test-only override that publishes the API for Schemathesis     |
| `mise.toml`     | Pinned tool versions and every task                               |
| `mise-tasks/`   | The scripts behind the longer tasks                               |

## Tasks

Run `mise tasks` for the full list. The main ones:

| Task                    | What it does                                                        |
| ----------------------- | ------------------------------------------------------------------- |
| `mise run dev`          | Run the stack from source                                           |
| `mise run gen`          | Regenerate the Go server, TypeScript client and sqlc code           |
| `mise run lint`         | golangci-lint, ESLint, Prettier, Redocly, actionlint and shellcheck |
| `mise run fmt`          | Format Go, web and shell code                                       |
| `mise run test`         | Go tests (with Postgres from Compose) and web unit tests             |
| `mise run test:e2e`     | Playwright against the Compose stack in fake mode                   |
| `mise run test:contract`| Schemathesis against the API in the Compose stack, in fake mode     |
| `mise run secret-scan`  | Scan the whole commit history for secrets                           |

Generated code is committed. After changing `openapi.yaml` or a SQL query,
run `mise run gen` and commit the result; CI fails if regenerating produces a
diff.

## Configuration

The server reads `LOOKOUT_*` environment variables and refuses to start, with
a message saying what to fix, if any are wrong.

| Variable                     | Default                | Meaning                                                    |
| ---------------------------- | ---------------------- | ---------------------------------------------------------- |
| `LOOKOUT_DATABASE_URL`       | none (required)        | Postgres connection string                                 |
| `LOOKOUT_AZURE`              | `real` (`fake` in Compose) | `fake` uses in-memory Graph, Key Vault, mail and sign-in |
| `LOOKOUT_API_LISTEN_ADDR`    | `:8081`                | Where `lookout api` listens                                |
| `LOOKOUT_WORKER_LISTEN_ADDR` | `:8082`                | Where `lookout worker` serves health and metrics           |
| `LOOKOUT_LOG_LEVEL`          | `info`                 | `debug`, `info`, `warn` or `error`                         |

`.env.example` lists the settings for local development. Each process serves
`/healthz`, `/readyz` and Prometheus `/metrics` on its listen address; the web
container proxies only `/api/` to the API.

## License

[MIT](LICENSE)
