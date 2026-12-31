# Stopping, restarting and backups

## Stopping and restarting

It's safe to stop, restart or upgrade Lookout at any time.

- **Give `worker` up to two minutes to stop, and `api` 45 seconds.** Told to
  stop, by SIGTERM as `docker compose stop` and Kubernetes send it, `worker`
  takes no new jobs and lets those running finish for up to 60 seconds. Then it
  cancels what's left and gives each job 30 seconds to tidy up. Meanwhile its
  `/readyz` answers 503 `stopping`, and `/healthz` and `/metrics` still answer.
  `api` answers 503 `stopping` on `/readyz` too, and goes on taking requests for
  5 seconds, so that Kubernetes stops sending it any; then it takes no new
  connections, and lets the requests it's answering finish for up to 35
  seconds. `compose.yaml` and the Helm chart allow them 120 and 45
  seconds (`stop_grace_period` and `terminationGracePeriodSeconds`): keep at
  least as much in a Compose file or manifests of your own. Don't use
  `docker compose kill` or `docker kill`. A second Ctrl-C or SIGTERM stops a
  process at once, as a kill does.
- **What a stop costs.** A sync that's still running at 60 seconds, such as a
  full sync of a large Entra tenant, is stopped. It shows no error, and its
  Entra tenant is still due, so the next `worker` syncs it as it starts;
  `lookout_entra_syncs_total` counts it with the outcome `stopped`. A rotation
  that's waiting to write to Key Vault gives up as soon as `worker` is told to
  stop, and starts again: its app registration briefly gains and loses a client
  secret in Entra, and the rotation finishes one propagation wait later.
  Neither counts as a failure, and nor does anything else a stop cuts off. A
  self-rotation that's still checking, at 60 seconds, that Entra accepts a
  connection's new client secret removes it, and the connection keeps the one
  it has. A rotation whose Key Vault write still hasn't answered at 60 seconds
  leaves its new client secret in Entra, as Key Vault may yet have it: the next
  rotation that succeeds tracks it as superseded, and one that runs once it's
  surely not being removed records it as current, if Key Vault has it.
- **Killed instead**, as when it runs out of memory or its host loses power,
  `worker` loses nothing, but Lookout is slow to notice: an Entra tenant may not
  sync for up to 32 minutes, a rotation starts again after 34 to 70 minutes
  ([Rotations and the propagation wait](configuration.md#rotations-and-the-propagation-wait)),
  and an email that was being sent shows as Unknown and isn't sent again.

## Backups

Back up three things, separately:

- **Postgres**, which holds everything Lookout knows: Organizations,
  Accounts, Teams, claims, Rotation bindings, Notes, the audit log, the
  encrypted connection client secrets, and the job queue. Use your managed
  database's backups, or `pg_dump`:

  ```sh
  docker compose exec -T postgres pg_dump -U lookout -Fc lookout > "lookout-$(date +%F).dump"
  ```

- **The master key**, kept apart from the database backups, since together
  they open the connection client secrets. Without it, a restored database
  works, but every Entra connection's, Mail connection's and Key Vault
  connection's client secret has to be entered again.
- **The deployment config**: your `.env` and override file, or Helm values, and
  the sign-in client secret, or a way to create a new one.

The client secrets Lookout rotates live only in your Key Vaults
([ADR-0002](../adr/0002-client-secret-values-only-in-memory.md)); keep
soft-delete and purge protection on there. Lookout's copy of each Entra
tenant is rebuilt by sync, so it needs no backup of its own. Restoring an
older backup does lose what Lookout did since: a rotation it made after the
backup looks like a change made outside Lookout, so its binding may show as
broken, to be repaired from the Rotation binding's page.

A backup, or a snapshot you clone, taken in the middle of a rotation can hold
that rotation's attempt to create a client secret without the record that it
succeeded. The restored database then sees an attempt that never resolved,
and its first cleanup run's sweep would take the client secret that rotation
created, which the original deployment may be using, for an orphaned client
secret. So when you restore, or clone, set every Organization's **Orphan
handling** to **Report only** in the restored database before you start the
worker:

```sql
UPDATE organizations SET orphan_handling = 'report_only';
```

After the first cleanup run, ten minutes after the worker starts, check what
it reported, and set Orphan handling back to Delete, on each Organization's
defaults page, where you want it.
