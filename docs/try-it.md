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
- <http://localhost:8025>, Mailpit, which catches the email Lookout sends.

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

- **Other people.** Open <http://localhost:8080/api/v1/auth/login> to pick
  another identity: a Platform operator, someone whose Entra tenant isn't
  registered, two people from another Entra tenant to invite
  (`dana@fabrikam.example` and `robin@fabrikam.example`), someone whose email
  claim copies Dana's address but whose UPN doesn't, and a personal Microsoft
  account.
- **More Entra tenants.** [Fake mode](setup/entra-connection.md#fake-mode) lists
  the others, with different write modes.
- **Vaults that fail.** Vaults named `lookout-fake-unreachable`,
  `lookout-fake-firewall`, `lookout-fake-forbidden` and
  `lookout-fake-write-fails` fail as their names say. A Key Vault connection
  gets a token with any client secret but `lookout-fake-rejected-secret`.
- **A large Organization.** The
  [scale demo](../CONTRIBUTING.md#see-the-ui-at-scale) has thousands of app
  registrations and members.

## Stop it

`docker compose down` keeps your data; `docker compose down --volumes` deletes
it.

Ready to run it for real? Follow [Self-hosting Lookout](self-hosting.md).
