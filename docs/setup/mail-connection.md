# Set up a Mail connection

Lookout emails people about Invitations and, later, about client secrets that
are about to expire or were rotated. Each Organization sends that email
through its own **Mail connection**: an app registration that can send mail as
one shared mailbox and nothing else
([ADR-0003](../adr/0003-per-tenant-connections.md)).

The Mail connection is deliberately separate from every Entra connection and
from the deployment's sign-in app registration. If one of those identities is
compromised, it can't both create app credentials and send phishing from your
mailbox.

You need:

- an Exchange Online administrator, to create the shared mailbox and scope the
  app registration to it;
- someone who can create app registrations in the Entra tenant, such as an
  Application Administrator;
- an Organization admin in Lookout, to enter the result.

The examples use `contoso.example`. Replace the addresses and IDs with your
own.

## 1. Create a shared mailbox

Lookout sends as a shared mailbox, so no one has to sign in to it and it needs
no license (while it stays under 50 GB and has no archive).

In the Exchange admin center, go to **Recipients** > **Mailboxes** > **Add a
shared mailbox**, or in Exchange Online PowerShell:

```powershell
Connect-ExchangeOnline
New-Mailbox -Shared -Name "Lookout" -DisplayName "Lookout" -Alias lookout `
  -PrimarySmtpAddress lookout@contoso.example
```

Every shared mailbox has a user account in Entra with a password nobody knows.
Block sign-in for it, so it can only ever be used as a mailbox: in the Entra
admin center, open **Users** > **Lookout** > **Edit properties** > **Settings**
and clear **Account enabled**.

## 2. Register the mail app

In the Entra admin center, open **App registrations** and select **New
registration**:

1. Name it, for example, **Lookout mail**.
2. Choose **Accounts in this organizational directory only** (single tenant).
3. Leave the redirect URI empty. Lookout signs in as the app itself, with the
   client-credentials flow, never as a user.
4. Register it, and note the **Application (client) ID** and the **Directory
   (tenant) ID** on its overview page.

Then add a client secret: **Certificates & secrets** > **Client secrets** >
**New client secret**. Choose an expiry of up to 24 months, and copy the
secret's **Value** straight away. Entra shows it only once. Don't copy the
**Secret ID**, which isn't the secret.

The app needs the Microsoft Graph application permission **`Mail.Send`**,
limited to the shared mailbox. How you grant it depends on which of the two
ways in step 3 you use to limit it. Don't grant the app any other permission.

## 3. Limit `Mail.Send` to the shared mailbox

On its own, the Graph `Mail.Send` application permission lets an app send as
**every** mailbox in the tenant. Exchange Online can limit it to one mailbox.
Use RBAC for Applications if you can. Application access policies are the
older way, and Microsoft is replacing them with RBAC for Applications.

### Option A: RBAC for Applications (recommended)

With RBAC for Applications, Exchange grants `Mail.Send` itself, scoped to the
mailbox, through its **Application Mail.Send** role. **Don't** add `Mail.Send`
to the app registration's API permissions in Entra, and don't grant admin
consent for it. Permissions granted in Entra apply to every mailbox and add to
what RBAC for Applications grants, so they would undo the scoping. If you
already granted it, remove it from **API permissions**.

In Exchange Online PowerShell:

1. Tell Exchange about the app's service principal. `-AppId` is the client
   ID. `-ObjectId` is the object ID of its **enterprise application**: find it
   under **Enterprise applications** > **Lookout mail** > **Object ID**, not on
   the app registration page.

   ```powershell
   New-ServicePrincipal -AppId <client ID> -ObjectId <enterprise application object ID> `
     -DisplayName "Lookout mail"
   ```

2. Create a scope that matches only the shared mailbox:

   ```powershell
   New-ManagementScope -Name "Lookout mailbox" `
     -RecipientRestrictionFilter "PrimarySmtpAddress -eq 'lookout@contoso.example'"
   ```

3. Grant the app `Mail.Send` within that scope:

   ```powershell
   New-ManagementRoleAssignment -App <client ID> -Role "Application Mail.Send" `
     -CustomResourceScope "Lookout mailbox"
   ```

4. Check the result. The first command should report the shared mailbox as
   in scope, and the second, for anyone else's mailbox, should not:

   ```powershell
   Test-ServicePrincipalAuthorization -Identity <client ID> -Resource lookout@contoso.example
   Test-ServicePrincipalAuthorization -Identity <client ID> -Resource someone.else@contoso.example
   ```

New assignments can take up to two hours to apply, because Exchange caches
them.

### Option B: an application access policy

With an application access policy, you grant `Mail.Send` in Entra and then
tell Exchange to restrict it.

1. In the app registration, go to **API permissions** > **Add a permission** >
   **Microsoft Graph** > **Application permissions**, add **`Mail.Send`**, and
   select **Grant admin consent**.
2. Create a mail-enabled security group whose only member is the shared
   mailbox:

   ```powershell
   New-DistributionGroup -Name "Lookout senders" -Type Security `
     -PrimarySmtpAddress lookout-senders@contoso.example -Members lookout@contoso.example
   ```

3. Restrict the app to that group's members:

   ```powershell
   New-ApplicationAccessPolicy -AppId <client ID> -AccessRight RestrictAccess `
     -PolicyScopeGroupId lookout-senders@contoso.example `
     -Description "Lookout may send only as its shared mailbox"
   ```

4. Check the result. The first command should say **Granted** and the second
   **Denied**:

   ```powershell
   Test-ApplicationAccessPolicy -Identity lookout@contoso.example -AppId <client ID>
   Test-ApplicationAccessPolicy -Identity someone.else@contoso.example -AppId <client ID>
   ```

A new policy can take 30 minutes or more to apply. Keep the group's
membership to the one mailbox: anyone added to it becomes a mailbox Lookout
can send as.

## 4. Enter the Mail connection in Lookout

1. Make sure the deployment has a master key. Lookout encrypts the client
   secret with AES-256-GCM under it before storing it. Generate one with
   `openssl rand -base64 32`, put it in a file only Lookout can read, and point
   `LOOKOUT_MASTER_KEY_FILE` at that file for both the api and the worker.
   Keep a backup: if the master key is lost, every connection's client secret
   has to be entered again.
2. In Lookout, open the Organization, go to **Email**, whose first tab is the
   **Mail connection**, and enter the tenant ID, client ID, shared mailbox
   address and client secret value. Then select **Save** in the bar that
   appears at the bottom of the window.
3. Under **Send a test email**, send one to yourself, and check that it
   arrives.

Lookout never shows the client secret again. To replace it, enter a new value
and select **Save** in the bar. To change anything else, leave the client secret empty, and Lookout
keeps the stored one.

The Email page's **Deliveries** tab lists the 100 most recent notification
emails, whether each was sent, and why any failed. Lookout keeps them for 90 days.
Each Organization can send 5 test emails a minute. Lookout retries a failure that
might pass, such as Graph being unavailable, with backoff for about four
hours. It doesn't retry one that won't pass without a change, such as a wrong
client secret or a missing permission. But if Graph refuses an email with a
token more than a minute old, from before you granted the permission, Lookout
gets a new token and sends that email once more.

## Troubleshooting

| What the test email or the Deliveries tab says | What to check |
| --- | --- |
| `AADSTS7000215: Invalid client secret provided`, with "Lookout rotated to less than an hour ago" | Entra doesn't accept the client secret Lookout rotated to everywhere yet. A test email uses that one only; other emails go out with the previous one meanwhile, and are tried again. Wait 10 minutes. If it's still shown after an hour, enter a new client secret. |
| `AADSTS7000215: Invalid client secret provided` otherwise | You copied the client secret's **Secret ID**, not its **Value**, or the secret has expired. Create a new client secret and enter its value. If you just created it, wait about 10 minutes first: Entra can refuse a new one now and again until then. |
| `AADSTS700016` or `AADSTS90002` | The client ID or tenant ID is wrong. Copy both from the app registration's overview page. |
| `HTTP 403 (ErrorAccessDenied …)` | The app isn't allowed to send as the mailbox. Check step 3 with `Test-ServicePrincipalAuthorization` or `Test-ApplicationAccessPolicy`, and allow time for a new assignment or policy to apply. |
| `HTTP 404 (ErrorInvalidUser …)` | No mailbox has the sender address. Check its spelling against the shared mailbox's primary SMTP address. |
| `no answer within 20s` | Microsoft didn't answer a test email in time, though it may have accepted it, so the email may still arrive. If it doesn't, check that Lookout's API can reach `login.microsoftonline.com` and `graph.microsoft.com` over HTTPS, and send another. |
| **May have been sent** | Lookout was interrupted, for example by a restart, while sending the email, so it can't tell whether it went. It doesn't send it again, to avoid a second copy. Ask the recipient, and resend the Invitation if needed. |
| `this Organization has no Mail connection` | The email was due before anyone set up the Mail connection. Set it up, then resend the Invitation. |

## Client secret expiry

Lookout rotates the Mail connection's client secret itself (self-rotation),
through the Entra connection of the same Entra tenant, so the mail app
registration never needs permission to change app credentials. For that,
register the mail app registration's Entra tenant in the same Organization,
with an Entra connection that may write to the mail app registration: one
that's Tenant-wide, or Owned-only and an Entra owner of the mail app
registration:

```sh
sp=$(az ad sp show --id <entra-connection-client-id> --query id -o tsv)
az ad app owner add --id <mail-client-id> --owner-object-id "$sp"
```

Lookout finds out which of the mail app registration's client secrets you
entered by its hint, the first three characters Entra shows, reading them
through the Entra connection of the same Entra tenant (from its mirror, or
live if it doesn't mirror the mail app registration). Once it's within the
Organization default rotation threshold, Lookout creates a new client secret
with the Organization default Lifetime, and switches to it only once Entra has
issued a token for it. For an hour, it also keeps the old
one, encrypted, and sends with that if Entra refuses the new one, as it can now
and again for about 10 minutes
([as for an Entra connection](entra-connection.md#3-make-the-connection-an-owner-of-its-own-app-registration)).
It removes the old one from Entra once that expires. Organization admins are emailed when it rotates, and if it keeps
failing.

Whenever Lookout won't rotate, it emails Organization admins instead:

- If the Entra connection can't write to the mail app registration, or an
  Organization admin turns self-rotation off on the Mail connection tab:
  Expiry warnings at the Organization default offsets. Turning it off
  mid-rotation removes the new client secret instead of switching to it.
- If several client secrets share the stored one's hint: Expiry warnings for
  the soonest of them to expire, saying Lookout can't tell which it is.
- If no Entra connection of the Organization can read the mail app
  registration, or no client secret matches: an "Expiry unknown" reminder
  every week, since Lookout can't see when the client secret expires.

Then, before the client secret expires, create a new one on the app
registration, enter it here, send a test email, and delete the old one in
Entra.
