# Try Lookout with sample data

In **fake mode**, Lookout swaps Entra, Microsoft Graph, Key Vault and mail for
in-memory fakes, so you can try it without an Azure account.

> **Keep it on your own machine.** Anyone who can open a fake-mode Lookout can
> sign in to it. Never put one behind a proxy or a tunnel.

## Start it

You need Docker with the Compose plugin.

```sh
git clone --filter=blob:none https://github.com/JoshSLawrence/lookout.git
cd lookout
docker compose up
```

The first start builds the images. Then open:

- <http://localhost:8080>, Lookout;
- <http://localhost:8025>, Mailpit, which catches the email Lookout sends, once
  you've [set up a Mail connection](#try-more).

## Take a tour

1. Sign in as **Avery Operator**, the Platform operator.
2. In the operator console, `/platform`, create an Organization, such as
   `Contoso`. You become its first Organization admin.
3. Open **Entra tenants → Register an Entra tenant** and enter the fake Contoso
   tenant. Its client secret is public, and works only against the fake:

   | Field | Value |
   | --- | --- |
   | Tenant ID | `ec843c53-e1e9-48c9-92cf-65c23f43a754` |
   | Display name | `Contoso` |
   | Client ID | `5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2` |
   | Client secret | `fake-contoso-connection-secret` |

   Its app registrations appear within about a minute.
4. Open **Key Vaults → Register a vault**. Give it a name and a vault URI, such
   as `https://contoso-payments.vault.azure.net/`, choose Contoso's connection,
   and share it with All Teams.
5. Create a Team on the **Teams** page.
6. Open **App registrations**, choose **Contoso Payroll API**, and **Claim** it
   for the Team.
7. **Create a Rotation binding** for its `payroll-prod` client secret. It's
   rotated within seconds: see the new client secret on the **Client secrets**
   tab, and what happened on the **Activity** tab.

## Try more

- **Email.** Open **Email** and enter a Mail connection. Any tenant ID and client
  ID in the form of a GUID will do, such as the two above, with any mailbox
  address, such as `lookout@contoso.example`, and any client secret. From then on,
  Lookout's email arrives in [Mailpit](http://localhost:8025).
- **Other people.** Open <http://localhost:8080/api/v1/auth/login> to pick
  another identity: a Platform operator, someone whose Entra tenant isn't
  registered, two people from another Entra tenant to invite
  (`dana@fabrikam.example` and `robin@fabrikam.example`), someone whose email
  claim copies Dana's address but whose UPN doesn't, and a personal Microsoft
  account. Someone you invite can accept on their Account page, with or without
  the email.
- **More Entra tenants.** [Fake mode](setup/entra-connection.md#fake-mode) lists
  the others, with different write modes.
- **Vaults that fail.** The name in the vault URI decides:
  `https://lookout-fake-unreachable.vault.azure.net/` can't be reached, and
  `lookout-fake-firewall`, `lookout-fake-forbidden` and
  `lookout-fake-write-fails` fail as their names say too. A Key Vault connection
  gets a token with any client secret but `lookout-fake-rejected-secret`.
- **A large Organization.** The
  [scale demo](../CONTRIBUTING.md#see-the-ui-at-scale) has thousands of app
  registrations and members.

## Stop it

`docker compose down` keeps Lookout's database; `docker compose down --volumes`
deletes it. The fake Entra and Key Vault are only in memory, so they start over
whenever the containers restart, and no longer match what Lookout rotated before.

Ready to run it for real? Delete the sample data first, with
`docker compose down --volumes`: its database has the sample passwords and master
key, so a real deployment can't start on it. Then follow
[Self-hosting Lookout](self-hosting.md).
