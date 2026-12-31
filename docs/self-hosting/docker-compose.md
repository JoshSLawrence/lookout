# Running with Docker Compose

[`compose.yaml`](../../compose.yaml) runs the whole stack. By itself it runs in
fake mode, builds the images from your checkout, and adds Mailpit to catch
email. For a real deployment, add an override file that switches to real
mode, mounts the secrets as files, drops Mailpit, and puts TLS in front.

Use the `secrets/master_key` and `secrets/signin_client_secret` files from
[steps 1 and 2](../self-hosting.md#1-create-the-sign-in-app-registration), next to `compose.yaml`; in a checkout, Git ignores `secrets/`
and `.env`. Compose mounts them as they are, so let the server image's user,
UID `65532`, read them:

```sh
sudo chown 65532:65532 secrets/master_key secrets/signin_client_secret
sudo chmod 400 secrets/master_key secrets/signin_client_secret
```

Write `.env` next to `compose.yaml`. Compose reads it for both files.

```sh
LOOKOUT_AZURE=real
LOOKOUT_PUBLIC_BASE_URL=https://lookout.contoso.example
LOOKOUT_SIGNIN_CLIENT_ID=00000000-0000-0000-0000-000000000000
LOOKOUT_SIGNIN_CLIENT_SECRET_FILE=/run/secrets/signin_client_secret
LOOKOUT_MASTER_KEY_FILE=/run/secrets/master_key
LOOKOUT_PLATFORM_OPERATORS=00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
# Set before the first start: Postgres takes them only when it creates its
# volume. Three different long random passwords, such as openssl rand -hex 32
# prints: the superuser's, the owner role's (migrate) and the app role's (api
# and worker).
POSTGRES_PASSWORD=<random password>
POSTGRES_OWNER_PASSWORD=<another random password>
POSTGRES_APP_PASSWORD=<another random password>
# The image tag to build or pull. Use the release you deploy.
LOOKOUT_IMAGE_TAG=0.1.1
LOOKOUT_VERSION=0.1.1
```

Then `compose.production.yaml`:

```yaml
# Real mode: secrets from files, no Mailpit, and Caddy terminating TLS.
x-real: &real
  secrets: [master_key, signin_client_secret]

services:
  # migrate reads only the database settings, so it needs no secrets.
  api:
    <<: *real
    depends_on: !override
      migrate:
        condition: service_completed_successfully
  worker:
    <<: *real
    depends_on: !override
      migrate:
        condition: service_completed_successfully
  mailpit:
    profiles: [development]

  # Any TLS-terminating proxy works. Caddy gets a certificate for the name
  # from Let's Encrypt, which needs public DNS and ports 80 and 443.
  caddy:
    image: caddy:2.10.2-alpine
    command: ["caddy", "reverse-proxy", "--from", "lookout.contoso.example", "--to", "web:8080"]
    ports: ["80:80", "443:443"]
    volumes: [caddy-data:/data, caddy-config:/config]
    restart: unless-stopped
    depends_on: [web]

secrets:
  master_key:
    file: ./secrets/master_key
  signin_client_secret:
    file: ./secrets/signin_client_secret

volumes:
  caddy-data:
  caddy-config:
```

Start it:

```sh
docker compose -f compose.yaml -f compose.production.yaml up -d
```

Notes:

- **Postgres keeps its data** in the `postgres-data` volume, which survives
  `docker compose down` but not `down --volumes`. Back it up (see
  [Backups](operations.md#backups)). It's published only on `127.0.0.1:54329`, for
  `pg_dump` from the host.
- **To use an external Postgres** instead, create the
  [database roles](database.md) in it. In the override file, under
  `environment`, set `LOOKOUT_MIGRATE_DATABASE_URL_FILE` for `migrate` and
  `LOOKOUT_DATABASE_URL_FILE` for `api` and `worker`, each naming a URL with
  `sslmode=verify-full` in a [file](configuration.md#database-password-from-a-file) mounted as
  another secret, mounted only into the service that uses it, and set
  `LOOKOUT_MIGRATE_DATABASE_URL` and `LOOKOUT_DATABASE_URL` to `""` to clear
  `compose.yaml`'s; give `postgres` `profiles: [development]` so it doesn't
  start; and give `migrate` `depends_on: !reset {}`.
- **TLS terminates in front of `web`**, which publishes plain HTTP on
  `127.0.0.1:8080` for a proxy on the host. Whatever terminates TLS must serve
  the name in `LOOKOUT_PUBLIC_BASE_URL`, and pass the browser's `Host` header
  through unchanged, as Caddy does by default; consider adding an HSTS header
  there. `api` sends sign-in started on any other host name to
  `LOOKOUT_PUBLIC_BASE_URL`, once. Behind a proxy that rewrites `Host`, as
  plain nginx `proxy_pass` or a host override does, it starts sign-in after
  that one redirect anyway, and logs a warning naming the `Host` it got.
- **Prebuilt images.** `compose.yaml` builds both images from your checkout,
  so check out the release tag you deploy. To pull the published
  `ghcr.io/joshslawrence/lookout-server` and `lookout-web` images instead, add
  these two lines to each of `migrate`, `api`, `worker` and `web` in the
  override. Write them out in each: Compose ignores a `!reset` that a YAML
  anchor brings in.

  ```yaml
    build: !reset null
    pull_policy: missing
  ```

  You don't need a checkout then, only two files from the release, next to
  your `.env`, `secrets/` and override. Take them from its tag, as they can
  change with it:

  ```sh
  version=0.1.1
  for file in compose.yaml compose/postgres/init-roles.sh; do
    curl -fsSL --create-dirs -o "$file" \
      "https://raw.githubusercontent.com/JoshSLawrence/lookout/v$version/$file"
  done
  chmod +x compose/postgres/init-roles.sh
  ```

  To upgrade, fetch both files again for the new version, set
  `LOOKOUT_IMAGE_TAG` to it, and run `docker compose pull` before `up`.
