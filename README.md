<div align="center">

<img src="assets/icon.svg" width="96" height="96" alt="">

# Lookout

**Know who owns every Entra client secret, and rotate it before it expires.**

[![CI](https://github.com/JoshSLawrence/lookout/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/JoshSLawrence/lookout/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/JoshSLawrence/lookout)](https://github.com/JoshSLawrence/lookout/releases)
[![License: MIT](https://img.shields.io/github/license/JoshSLawrence/lookout)](LICENSE)

[Documentation](docs/README.md) · [Self-hosting](docs/self-hosting.md) · [Contributing](CONTRIBUTING.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme/hero-dark.webp">
  <img src="assets/readme/hero-light.webp" width="900" alt="A walkthrough of Lookout: from a count of expiring client secrets to an app registration, claimed for a Team, bound to a Key Vault secret and rotated.">
</picture>

</div>

Lookout is an open source, self-hosted app that tracks the client secrets on
Microsoft Entra app registrations, assigns each app registration to a Team that
owns it, and rotates client secrets into Azure Key Vault before they expire.

- **See everything.** One searchable list of the app registrations in all your
  Entra tenants, with what's expired, what's about to and what nobody owns.
- **Give each one an owner.** Teams claim app registrations, and get the email
  about them.
- **Rotate automatically.** Lookout creates each new client secret, writes it to
  Key Vault, and deletes the old one once it has expired.
- **Hear about it in time.** Warnings before anything expires, alerts when a
  rotation fails, and daily, weekly or monthly digests.
- **Answer for it later.** An append-only audit log of who did what, which you
  can filter and export.

## Quick start

Try Lookout with sample data. You need Docker, and no Azure account:

```sh
git clone --filter=blob:none https://github.com/JoshSLawrence/lookout.git
cd lookout
docker compose up
```

Open <http://localhost:8080> and sign in as **Avery Operator**.
[Try it with sample data](docs/try-it.md) says what to do next.

This runs in fake mode, where anyone can sign in, so keep it on your own
machine. To run Lookout for real, follow the
[self-hosting guide](docs/self-hosting.md), with Docker Compose or Kubernetes.

## Status

Lookout is young. Until 1.0, a
[release](https://github.com/JoshSLawrence/lookout/releases) can change settings
or the API, so read its notes before you upgrade.

Bug reports and pull requests are welcome: start with
[`CONTRIBUTING.md`](CONTRIBUTING.md). Report a vulnerability privately, as
[`SECURITY.md`](SECURITY.md) describes.

## License

[MIT](LICENSE)

Microsoft, Azure and Microsoft Entra are trademarks of the Microsoft group of
companies. Lookout is not affiliated with or endorsed by Microsoft.
