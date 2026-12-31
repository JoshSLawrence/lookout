# Rotating Lookout's own secrets

## Rotating the sign-in client secret

Lookout doesn't rotate the
[sign-in app registration](../self-hosting.md#1-create-the-sign-in-app-registration)'s client
secret. It belongs to the whole deployment rather than to any one
Organization, it's needed before anyone can sign in, and Lookout can't write
to Docker or Kubernetes secrets. Replace it by hand before it expires.

An app registration can have several client secrets at once, so sign-in
never stops: add the new one, switch `api` to it, check sign-in, and only
then delete the old one. Only `api` reads the sign-in client secret, and only
as it starts, so `worker`, `web` and `migrate` need nothing. Sessions live in
Postgres, so restarting `api` signs nobody out.

> **Tip:** if the sign-in app registration lives in an Entra tenant that an
> Organization has registered ([step 6](../self-hosting.md#6-register-an-entra-tenant)), let
> Lookout remind you. Create a Subscription that chooses the sign-in app
> registration, or claim it with a Team, and Lookout emails Expiry warnings
> before its client secret expires, at the Organization's Expiry warning
> offsets: 30, 14 and 7 days before, unless an Organization admin changes
> them.

### 1. Add a new client secret

Keep the old client secret. `--append` adds the new one beside it; without
it, `az ad app credential reset` deletes every other client secret, and
sign-in stops until `api` has the new one. This writes the new value
straight to a file, so it isn't on your screen:

```sh
(umask 077 && az ad app credential reset --id <client-id> \
  --display-name "Lookout sign-in $(date +%F)" --years 1 --append \
  --query password -o tsv > secrets/signin_client_secret.new)
```

In the Entra admin center: the app registration's **Certificates & secrets →
New client secret**. Copy its **Value**, not its Secret ID, and write it to
the file:

```sh
printf 'New sign-in client secret: '; read -rs secret; echo
(umask 077 && printf '%s' "$secret" > secrets/signin_client_secret.new); unset secret
```

### 2. Give `api` the new client secret

**Docker Compose.** Replace the secret file, keeping it readable by UID
`65532`, then recreate `api` alone, so it mounts the new file:

```sh
sudo chown 65532:65532 secrets/signin_client_secret.new
sudo chmod 400 secrets/signin_client_secret.new
mv secrets/signin_client_secret.new secrets/signin_client_secret
docker compose -f compose.yaml -f compose.production.yaml up -d --no-deps --force-recreate api
```

Compose runs one `api` container, so API requests fail for the few seconds
it takes to start. Rotations and emails carry on, since `worker` keeps
running.

**Kubernetes.** Put the new value under the Secret key that `api` mounts
as `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE`, `signin-client-secret` in the
`lookout` Secret of [the example](kubernetes.md). How depends on
how you manage the Secret:

- **Created with `kubectl`**, as in the example: patch that one key from
  a file, so the value isn't in your shell history or the process list:

  ```sh
  (umask 077 && printf '{"data":{"signin-client-secret":"%s"}}' \
    "$(base64 < secrets/signin_client_secret.new | tr -d '\n')" > secrets/signin_patch.json)
  kubectl -n lookout patch secret lookout --type merge --patch-file secrets/signin_patch.json
  rm secrets/signin_patch.json
  mv secrets/signin_client_secret.new secrets/signin_client_secret
  ```

- **Synced from a vault**, for example by External Secrets or the Secrets
  Store CSI driver: store the new value in the vault, and wait for the next
  sync before you restart `api`; External Secrets shows it on the
  `ExternalSecret`'s status.
- **Rendered by Helm, Kustomize or another tool**: change the value at its
  source and apply it as usual.

Kubernetes updates the mounted file in running pods after a while, but `api`
reads it only as it starts, so restart it:

```sh
kubectl -n lookout rollout restart deployment/lookout-api
kubectl -n lookout rollout status deployment/lookout-api
```

A rolling restart starts each new pod, and waits for it to be ready, before
it stops an old one, so sign-in keeps working throughout. Old pods keep
using the old client secret until they stop, which is why it stays valid
until step 4.

### 3. Check sign-in works

Your current session doesn't prove anything: `api` uses the client secret
only when someone signs in. Sign in to Lookout in a private browser window.
If sign-in fails with `AADSTS7000215` in `api`'s `sign-in failed` log line,
`api` doesn't have the new value: check the file, or the Secret key, holds
the client secret's **Value**, then restart `api` again.

### 4. Delete the old client secret

Once every `api` runs with the new client secret, and sign-in works, delete
the old one. List the client secrets to find its key ID, then delete it:

```sh
az ad app credential list --id <client-id> \
  --query "[].{name:displayName, keyId:keyId, expires:endDateTime}" -o table
az ad app credential delete --id <client-id> --key-id <old key ID>
```

In the Entra admin center: the app registration's **Certificates & secrets**,
then delete the old client secret. Note the new one's expiry for next time.

## Rotating the master key

`LOOKOUT_MASTER_KEY` (or the file `LOOKOUT_MASTER_KEY_FILE` names) is a
keyring. A single base64 key is version 1. Several keys are written as
comma-separated `<version>:<base64 key>` entries, and the highest version
encrypts new values while every listed version can still decrypt. Each
stored client secret records the version that encrypted it.

Lookout records a key check value for each version (ADR-0011): a known value
encrypted with that version's key. The first `api` or `worker` to start with
a version records it, and from then on `api` and `worker` refuse to start
with any other key for that version. So once you've started either with a
new key, its key is fixed: give the other the very same keyring. A version
stays tied to its key even after you drop it from the keyring, so always
give a new key a version higher than any you've used before.

1. Generate a new key, `openssl rand -base64 32`, and list it with a higher
   version alongside the current one: `2:<new key>,1:<old key>`. A plain key
   with no version is version 1.
2. Give `api` and `worker` the new value together, and restart both. Until
   both have it, one may encrypt with a key the other doesn't have yet, so
   expect a moment's errors if they restart minutes apart.
3. As `worker` starts, it checks its keyring, then re-encrypts ("reseals")
   every Entra connection's, Mail connection's and Key Vault connection's
   client secret under the newest key, and logs how many it resealed. If the keyring is wrong,
   because a key doesn't open its version's key check value, or a stored
   value was sealed with a version the keyring doesn't list, `worker`
   refuses to start, changing nothing, and says which version. If a client
   secret doesn't open with a verified key, it was tampered with or
   corrupted: `worker` logs an error naming the Organization, Entra tenant or
   Key Vault connection, skips it, and starts anyway, so only that connection
   stops working. The Entra tenant's page, the Email page's Mail connection tab
   or the Key Vault connection's page shows the client secret as
   unreadable, with what to do. The mark clears once Lookout uses the client
   secret successfully again, at a later start, sync, email or rotation, or
   when an Organization admin enters it again.
4. Before dropping the old key, check nothing still uses it. A self-rotation
   in progress keeps its pending value under the key it started with, and
   brings that key version back when it completes, so run this against
   Postgres and wait until it reports nothing:

   ```sql
   SELECT 'entra_tenants', count(*) FROM entra_tenants WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'mail_connections', count(*) FROM mail_connections WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'key_vault_connections', count(*) FROM key_vault_connections WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'self_rotations', count(*) FROM connection_self_rotations WHERE pending_key_version <> 2;
   ```

   If a count isn't zero after a self-rotation finishes, restart `worker`
   again to reseal it. `connection_previous_client_secrets` doesn't matter: it
   holds what a connection falls back to for an hour after a self-rotation, and
   `worker` deletes what it can't reseal.
5. Set the value to `2:<new key>` alone, and restart `api` and `worker`.

Keep the old key's backup until you've confirmed the new one works and a
database backup taken after step 4 exists: older database backups still need
the old key.
