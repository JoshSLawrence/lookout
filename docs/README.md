# Lookout documentation

Lookout tracks the client secrets on Entra app registrations, assigns each app
registration to a Team that owns it, and rotates client secrets into Key Vault
before they expire.

**New here?** [Try it with sample data](try-it.md), then follow
[Self-hosting Lookout](self-hosting.md).

## Use Lookout

| Page | What it covers |
| --- | --- |
| [Signing in](guide/signing-in.md) | Who gets in, sessions, and where sign-in takes you |
| [Organizations and Teams](guide/organizations-and-teams.md) | Roles, Invitations, and who can do what |
| [App registrations](guide/app-registrations.md) | Finding, claiming, transferring and exempting them |
| [Rotation bindings](guide/rotation-bindings.md) | Rotating client secrets into Key Vault, schedules and defaults |
| [Notifications and digests](guide/notifications.md) | What Lookout emails, and how to choose yours |
| [Audit log and Activity](guide/audit-log.md) | What's recorded, who sees it, and exporting it |

Own an application whose client secret Lookout rotates? Read
[Reading the Key Vault secret from your application](setup/key-vault.md#reading-the-key-vault-secret-from-your-application).

## Run Lookout

| Page | What it covers |
| --- | --- |
| [Self-hosting Lookout](self-hosting.md) | What runs, and setting up from scratch, step by step |
| [Docker Compose](self-hosting/docker-compose.md) | A real deployment on one host |
| [Kubernetes](self-hosting/kubernetes.md) | The Helm chart |
| [Configuration reference](self-hosting/configuration.md) | Every setting, with its default |
| [Database roles](self-hosting/database.md) | The two Postgres roles, on your own or a managed Postgres |
| [Upgrading](self-hosting/upgrading.md) | Moving to a new release |
| [Stopping, restarting and backups](self-hosting/operations.md) | Looking after a deployment |
| [Rotating Lookout's own secrets](self-hosting/rotating-secrets.md) | The sign-in client secret and the master key |
| [Troubleshooting](self-hosting/troubleshooting.md) | Error messages, and what to do about them |

## Connect it to Microsoft

| Page | What it covers |
| --- | --- |
| [Entra connection](setup/entra-connection.md) | Letting Lookout read an Entra tenant, and rotate in it |
| [Key Vault](setup/key-vault.md) | Role, network and firewall access, and registering a vault |
| [Mail connection](setup/mail-connection.md) | Sending email from one shared mailbox |

## Understand and change it

- [`GLOSSARY.md`](../GLOSSARY.md) defines the terms these pages use.
- [`adr/`](adr) records the decisions behind the design.
- [`CONTRIBUTING.md`](../CONTRIBUTING.md) covers development.
- [`design/`](design) holds the design system for the web UI and emails, and past
  design proposals.
