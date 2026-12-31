# Running on Kubernetes

The Helm chart in [`charts/lookout`](../../charts/lookout) runs Lookout on
Kubernetes 1.29 or later:

- `migrate` as a **Job** that Helm runs before each install and upgrade (a
  `pre-install,pre-upgrade` hook), as the owner role. The new `api` and
  `worker` roll out only once it succeeds.
- `api`, `worker` and `web` as **Deployments**, with Services for `api` and
  `web`. All three are stateless; one replica each is enough, and more are
  safe.
- Optionally, a **role setup Job** that creates the
  [database roles](database.md) before `migrate`, and an **Ingress**.
- **NetworkPolicies**, so only `web` reaches `api`, and only Lookout's
  database clients reach Postgres.

Every pod runs as a non-root user with a read-only root filesystem, no
capabilities, the `RuntimeDefault` seccomp profile and no service account
token, which meets the `restricted` Pod Security Standard. Probes use
`/readyz` and `/healthz`.

**The chart never holds a secret.** You create the Secrets; the chart mounts
each key as a file that a `_FILE` variable names, into only the pods that
use it: `api` gets the app role's database URL, the master key and the
sign-in client secret; `worker` the app role's database URL and the master
key; `migrate` the owner role's database URL alone.

## 1. Create the Secrets

In the `lookout` namespace, with Postgres outside the cluster and its
[database roles](database.md) created, create the Secrets from the files
of [steps 1 and 2](../self-hosting.md#1-create-the-sign-in-app-registration) and the two roles' database URLs, so no secret is in a
manifest or your shell history:

```sh
kubectl create namespace lookout
db='db.contoso.example:5432/lookout?sslmode=verify-full'
printf 'App role password: '; read -rs pw; echo
(umask 077 && printf 'postgres://lookout_app:%s@%s\n' "$pw" "$db" > secrets/database_url)
printf 'Owner role password: '; read -rs pw; echo
(umask 077 && printf 'postgres://lookout_owner:%s@%s\n' "$pw" "$db" > secrets/migrate_database_url); unset pw
kubectl -n lookout create secret generic lookout \
  --from-file=master-key=secrets/master_key \
  --from-file=signin-client-secret=secrets/signin_client_secret \
  --from-file=database-url=secrets/database_url
# The owner role's URL, in a Secret of its own: only migrate mounts it.
kubectl -n lookout create secret generic lookout-migrate \
  --from-file=database-url=secrets/migrate_database_url
```

In practice, keep the Secrets' values out of your cluster's manifests too,
for example with External Secrets or the Key Vault provider for the Secrets
Store CSI driver syncing them into Kubernetes Secrets. The chart only needs
each Secret's name and key.

## 2. Write your values

`values.yaml` in the chart describes every value. A real deployment needs
these, in `lookout-values.yaml`:

```yaml
config:
  publicBaseUrl: https://lookout.contoso.example
  signinClientId: 00000000-0000-0000-0000-000000000000
  platformOperators: 00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
  # The cluster's pod CIDR, which web reaches api from, plus any proxy in
  # front of web that isn't in it. See "Client IPs" in configuration.md.
  trustedProxies: 10.244.0.0/16
secrets:
  databaseUrl: { name: lookout, key: database-url }
  migrateDatabaseUrl: { name: lookout-migrate, key: database-url }
  masterKey: { name: lookout, key: master-key }
  signinClientSecret: { name: lookout, key: signin-client-secret }
image:
  # Pin the images you deploy. The tag defaults to the chart's appVersion.
  server: { tag: 0.1.1 }
  web: { tag: 0.1.1 }
ingress:
  enabled: true
  className: nginx
  # The host defaults to config.publicBaseUrl's.
  tlsSecretName: lookout-tls
networkPolicy:
  postgres:
    # Where Postgres is. Empty allows port 5432 to any address.
    to:
      - ipBlock: { cidr: 10.20.0.4/32 }
```

The chart refuses to render, saying what to set, if a value it needs is
missing, and `values.schema.json` rejects values of the wrong shape.

## 3. Install

From a checkout of the release you deploy:

```sh
helm install lookout ./charts/lookout --namespace lookout --values lookout-values.yaml --wait --timeout 15m
```

Helm runs `migrate` first, then rolls out the rest. To upgrade, check out
the new release, update the image tags, and run `helm upgrade` with the same
arguments: `migrate` runs again first, and if it fails, the upgrade stops
before `api` and `worker` change. Its Job stays for a day
(`migrate.ttlSecondsAfterFinished`), so you can read its logs with
`kubectl -n lookout logs job/lookout-migrate`.

Notes:

- **Creating the database roles with the chart.** Instead of running the
  [database roles](database.md) SQL yourself, set
  `database.roleSetup.enabled: true` for the first install. A Job then runs
  that SQL before `migrate`, with the `postgres` image, as a Postgres
  administrator. It connects to Lookout's database, which must exist, with
  a [libpq service file](https://www.postgresql.org/docs/current/libpq-pgservice.html)
  rather than a URL, so the administrator's password is never on a command
  line. It also needs the two roles' passwords, the same ones as in the
  database URLs:

  ```sh
  printf 'Administrator password: '; read -rs pw; echo
  (umask 077 && printf '[lookout-admin]\nhost=db.contoso.example\nport=5432\ndbname=lookout\nuser=postgres\npassword=%s\nsslmode=verify-full\n' "$pw" > secrets/pg_service.conf); unset pw
  kubectl -n lookout create secret generic lookout-postgres-admin \
    --from-file=pg_service.conf=secrets/pg_service.conf
  printf 'Owner role password: '; read -rs owner; echo
  printf 'App role password: '; read -rs app; echo
  (umask 077 && printf '%s' "$owner" > secrets/owner_password && printf '%s' "$app" > secrets/app_password); unset owner app
  kubectl -n lookout create secret generic lookout-role-passwords \
    --from-file=owner-password=secrets/owner_password \
    --from-file=app-password=secrets/app_password
  ```

  ```yaml
  database:
    roleSetup:
      enabled: true
      # The service file, and the [section] in it to use.
      adminServiceFile: { name: lookout-postgres-admin, key: pg_service.conf }
      adminService: lookout-admin
      ownerPassword: { name: lookout-role-passwords, key: owner-password }
      appPassword: { name: lookout-role-passwords, key: app-password }
  ```

  It creates only the roles that don't exist yet, and search's extensions,
  `pg_trgm` and `unaccent`, if they don't, and sets both roles'
  passwords; psql hashes them first, so Postgres never receives or logs them
  in plain text. Once the install succeeds, turn it off, and delete both
  Secrets and their files, so nothing in the cluster holds administrator
  credentials. It can't upgrade a deployment from before the
  roles existed: see
  [Upgrading to separate database roles](upgrading.md#upgrading-to-separate-database-roles).
- **nginx needs fully qualified names.** nginx resolves
  `LOOKOUT_API_UPSTREAM` with its own resolver, which doesn't apply the pod's
  DNS search domains. The chart sets it to the `api` Service's fully
  qualified name, `http://<release>-api.<namespace>.svc.cluster.local:8081`,
  and `LOOKOUT_DNS_RESOLVER` to the cluster DNS Service,
  `kube-dns.kube-system.svc.cluster.local`, which nginx looks up once as it
  starts. If your cluster's DNS domain isn't `cluster.local`, set
  `clusterDomain`; if its DNS Service isn't `kube-dns` in `kube-system`, set
  `web.dnsResolver` to its name or IP. To proxy elsewhere, set
  `web.apiUpstream`.
- **TLS and the Ingress.** Whatever terminates TLS must serve the name in
  `config.publicBaseUrl` and pass the browser's `Host` header through
  unchanged, as ingress controllers do by default. `web` already sends the
  Content Security Policy and other security headers; consider adding an
  HSTS header at the ingress controller. Without `ingress.enabled`, point
  your own Ingress or Gateway API route at the `<release>-web` Service, port
  8080.
- **NetworkPolicies** need a CNI that enforces them, such as Calico or
  Cilium. With `networkPolicy.enabled` (the default), the chart allows:

  | Pods                          | May be reached by                    | May reach |
  | ----------------------------- | ------------------------------------ | --------- |
  | `web`                         | anyone on 8080, or `webFrom`         | `api` on 8081, and cluster DNS |
  | `api`                         | `web`, and `apiMetricsFrom`, on 8081 | cluster DNS, Postgres, and HTTPS (443) |
  | `worker`                      | `metricsFrom` on 8082 only           | cluster DNS, Postgres, and HTTPS (443) |
  | `migrate`, role setup         | nothing                              | cluster DNS and Postgres |

  Narrow them for your cluster: `networkPolicy.postgres.to` to where
  Postgres is, `azureTo` to the addresses of Entra, Graph and your vaults
  (or an egress proxy), and `webFrom` to your ingress controller's
  namespace. If cluster DNS isn't the `k8s-app: kube-dns` pods in
  `kube-system`, as with NodeLocal DNSCache, set `networkPolicy.dns.to`. If
  Postgres runs in Lookout's namespace, set `networkPolicy.postgres.podSelector`
  to its pods' labels, and the chart admits only `api`, `worker`, `migrate`
  and the role setup Job to them. NetworkPolicies add up, so another policy
  selecting the same pods can still allow more.

  The policies the Jobs need are also Helm hooks, created before them, so
  the Jobs can reach DNS and Postgres even in a namespace whose other
  policies deny everything by default. In fake mode with
  `config.fakeMailSmtpAddr` set, `api` and `worker` may also reach that
  address's port, for Mailpit or another SMTP server.
- **Changing a Secret doesn't restart anything.** Lookout reads its files
  once at start-up, so after changing one, restart what uses it:
  `kubectl -n lookout rollout restart deployment/lookout-api deployment/lookout-worker`.
  `api` and `worker` mount the same master key Secret, so they always get
  the same keyring, as [Rotating the master key](rotating-secrets.md#rotating-the-master-key)
  needs.
- **Resources.** The chart requests a little CPU and memory for each pod and
  sets no limits; set `api.resources`, `worker.resources`, `web.resources`
  and `migrate.resources` to suit your cluster. For more replicas, set
  `api.replicas`, `worker.replicas` and `web.replicas`, and consider a
  PodDisruptionBudget.
- **Don't expose `api`'s or `worker`'s ports outside the cluster**, since
  they also serve `/metrics`. To scrape `worker`, list your Prometheus in
  `networkPolicy.metricsFrom`, which opens only `worker`'s health and
  metrics port. Scraping `api` needs `networkPolicy.apiMetricsFrom`, which
  opens all of port 8081, the whole API, and NetworkPolicy can't narrow it
  to `/metrics`. Anything listed there whose address is in
  `config.trustedProxies`, as every pod is when it holds the pod CIDR, can
  also set `X-Forwarded-For` and so pick the client IP that `api`
  rate-limits sign-in by (see [Client IPs](configuration.md#client-ips)). List only your
  Prometheus pods, as narrowly as you can.
- **Argo CD** runs the chart's hooks as `PreSync` hooks, so `migrate` still
  runs first. **Without Helm**, `helm template` renders plain manifests;
  `kubectl apply` ignores the hook annotations, so apply the Jobs first, wait
  for them to complete, then apply the rest. A Job's pod template can't
  change, so delete the last release's Job first.
