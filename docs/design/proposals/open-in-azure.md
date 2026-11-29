# An "Open in the Azure portal" link on an app registration's page (#340)

**Status: accepted by the owner on 2026-11-28, with every recommendation: D1, no Azure icon or styling; D2, "Open in the Azure portal"; D3, the header's line; D4, the trademark notice in `README.md`; D5, `portal.azure.com` only. Built, with the URL form of §3.1 that the owner confirmed from a working app.** [`direction.md` §3](../direction.md#3-component-patterns) (the app registration page) is the guide to it as it is.

**Mockup:** [`open-in-azure/index.html`](open-in-azure/index.html). Open it in a browser: no server, no network. It shows three places for the link, each in light and in dark, at the page's width and on a phone. ![The three placements](open-in-azure/placement.png)

Code references are as of `da6a7a07`. Microsoft's pages were read on 2026-11-28.

## Summary

- **The words are allowed; the logo isn't.** Microsoft's published terms let anyone name its products in text. They don't let a product use its logos or icons without a licence. So the link says "Open in the Azure portal" and carries the usual external-link icon, with no Azure icon and no Azure colours.
- **It's a link in the header's line,** not a button. The action group doesn't change.
- **The URL's form isn't documented by Microsoft.** The owner confirmed one from an app of theirs where it works, with the tenant, application (client) and object IDs. The two candidates this proposal first had are kept as a fallback.

## Decisions for the owner

| # | Decision | Recommendation |
|---|---|---|
| D1 | No Azure icon and no Azure styling. #340 asks for both (§1) | Agree. To use the icon, ask Microsoft for permission in writing first (trademarks@microsoft.com) |
| D2 | The label: "Open in the Azure portal", not "Open in Azure" (§1.3) | "Open in the Azure portal" |
| D3 | Where it sits: the header's line, the action group, or the ⋯ menu (§2) | The header's line |
| D4 | Add Microsoft's trademark notice to `README.md` (§1.4) | Yes |
| D5 | Sovereign clouds: only `portal.azure.com` for now (§3.3) | Yes |

## 1. What Microsoft allows

### 1.1 The name: allowed, in text

[Microsoft Trademark and Brand Guidelines](https://www.microsoft.com/en-us/legal/intellectualproperty/trademarks) say names may be used to refer to Microsoft's products:

- "Use without alteration in text to refer to Microsoft and its products and services."
- "Truthfully and accurately refer to Microsoft and its products and services."
- "Use as adjectives before nouns."
- "If your product, service, or solution integrates with a Microsoft technology, clearly communicate the relationship."
- "Use less prominently than your own brand or company name unless you have a strategic partnership agreement."

And they forbid:

- "Don't use Microsoft's Brand Assets as nouns or verbs."
- "Don't imply an affiliation, endorsement, sponsorship, or approval with or by Microsoft."

A link that says where it goes, in plain text at body size, is that kind of use.

### 1.2 The icon: not allowed without a licence

The same page:

- "our logos, app and product icons, illustrations, photographs, videos, and designs can never be used without an express license."
- "Don't use Microsoft's logos, icons, or designs, in any manner."
- For apps: "Without a license arrangement with Microsoft, everything about your app (including developer name, app name, logo, description, screenshots...) must be unique to you and free of Microsoft's Brand Assets."

The downloadable Azure icons don't change that. Their terms, on [Azure architecture icons](https://learn.microsoft.com/en-us/azure/architecture/icons/), are:

- "Microsoft permits the use of these icons in architectural diagrams, training materials, or documentation. You can copy, distribute, and display the icons only for the permitted use unless granted explicit permission by Microsoft. Microsoft reserves all other rights."
- "Don't use Microsoft product icons to represent your product or service."

A product's interface isn't a diagram, training material or documentation. [Microsoft Entra architecture icons](https://learn.microsoft.com/en-us/entra/architecture/architecture-icons) has the same terms.

Microsoft does publish one ready-made button for others to use, [Deploy to Azure](https://learn.microsoft.com/en-us/azure/azure-resource-manager/templates/deploy-to-azure-button). It's an image Microsoft hosts, for a link that deploys a template. It isn't a licence to use the Azure logo elsewhere, and there's no such button for opening a resource.

**So:** no Azure "A", no Azure or Entra service icon, and no button coloured to look like Azure's own, which would suggest Microsoft made or backs the link. The guidelines also say: "If your proposed use falls outside of these Trademark Guidelines... the use is not permitted unless you seek approval". Permission is the only route to the icon. (D1)

This is a reading of Microsoft's published terms, not legal advice.

### 1.3 The label

**"Open in the Azure portal"**, with lucide's `ExternalLink` icon after it.

- It names the product the link opens, the Azure portal, with "Azure" as an adjective before a noun, as the guidelines ask. "Open in Azure" uses it as a noun. Microsoft's own button says "Deploy to Azure", so "Open in Azure" is unlikely to be challenged, but the longer label is the one the guidelines describe, and it's more exact. (D2)
- It reads as "go to Azure" from its words and the icon, which is the Help menu's sign for a link that leaves Lookout.

### 1.4 The trademark notice

The guidelines list as a Do: "Include a trademark footnote to give notice that you are using Microsoft's trademarks". Lookout's `README.md` has none. Add one line at its end (D4):

> Microsoft, Azure and Microsoft Entra are trademarks of the Microsoft group of companies. Lookout is not affiliated with or endorsed by Microsoft.

## 2. Where it sits (D3)

`direction.md` §3: a detail page has one action group, in its header, with everything you can do to the object. This link does nothing to the object. It goes somewhere else. The header's line is where the page already links the app registration to what it belongs to: it names its Entra tenant and write mode, and links its Team.

**Recommended (A): the last part of that line.** "Contoso · Read and write · Payments · Open in the Azure portal ↗".

- A text link (`linkStyles`): `--link`, underlined, with the 13px icon after the text. It's the only part of the line in the link colour, so it's seen at a glance.
- It can't be taken for one of Lookout's actions, as it isn't a button.
- The action group, already Create a Rotation binding, Claim and Request or Release, and ⋯, gets no longer.
- On a phone the line wraps, and the link keeps to one line of its own (`whitespace-nowrap`).
- No page rule changes, and no exception is needed.

The other two, both in the mockup:

- **B, a ghost button in the action group,** after a divider. Always in view, but it lengthens a group that already sends its utilities behind ⋯ for lack of room, and it looks like Lookout's own action.
- **C, an item in the ⋯ menu,** with `DropdownMenuExternalLink`, as the Help menu has. No rule changes either, but it takes two presses and isn't seen until the menu is open, which isn't "at a glance".

### 2.1 Details

- `<a href target="_blank" rel="noopener noreferrer">`.
- Accessible name: "Open in the Azure portal (opens in a new tab)", the last part in a `sr-only` span, as `DropdownMenuExternalLink` does. The page's heading already names the app registration, and the page has one such link. In a list, where there'd be one a row, the name would start the same and add the app registration's name.
- Focus: the `--ring` outline, as every link.
- Contrast: `--link` on `--bg`, 8.1:1 in light and 10.5:1 in dark for the default scheme. `contrast.test.ts` already checks that pair in every colour scheme and both themes, so a new scheme can't break it.
- It shows for every app registration, a connection's included, where it follows the sentence about the connection.
- It doesn't show once the app registration is Deleted in Entra: the portal has no such page for it then. It doesn't show unless the tenant, application (client) and object IDs are all GUIDs (§3.2).

## 3. The link

### 3.1 The form

Microsoft documents no deep link to an app registration. Its pages give only UI steps ("Entra ID > App registrations"), and say to change directory with the Settings icon. Nothing read on Microsoft Learn shows a URL with `Microsoft_AAD_RegisteredApps`.

What is documented:

- The Microsoft Entra admin center takes a tenant ID as its path, to open in that tenant: `https://entra.microsoft.com/<tenant id>`. "A direct link is tenant-specific. In other words, it includes a tenant ID or verified domain so the guest can be authenticated in your tenant". ([Redemption experience](https://learn.microsoft.com/en-us/entra/external-id/redemption-experience))
- App registrations of a tenant without delta queries are in the same blade: "The new experience shows all Azure AD B2C app registrations and Microsoft Entra app registrations in one place." ([App registrations training guide](https://learn.microsoft.com/en-us/azure/active-directory-b2c/app-registrations-training-guide))

Outside Microsoft's pages, the CLI for Microsoft 365's [`app open`](https://pnp.github.io/cli-microsoft365/cmd/app/app-open) command builds the same blade's URL from the application ID, with no tenant.

**The form Lookout uses, confirmed by the owner from a working app** (an app of their own that links to app registrations this way):

```
https://portal.azure.com/#@<tenant-id>/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>/objectId/<object-id>/isMSAApp~/false
```

- `<tenant-id>` is the Entra tenant's ID, `<app-id>` the application (client) ID, and `<object-id>` the application object's ID, which Lookout already mirrors from Graph (`AppRegistration.objectId`, the application's `id`).
- `Overview` is the blade's page.

**Fallback.** Before the owner's form, this proposal had two candidates, built from the tenant ID and the application (client) ID alone, which differ in where the tenant goes. They're kept, in a comment in `azurePortal.ts` too, in case the confirmed form stops working:

| # | Form | Source |
|---|---|---|
| 1 | `https://portal.azure.com/#@<tenant-id>/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>` | #340 |
| 2 | `https://portal.azure.com/<tenant-id>#view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>` | The tenant as the path, the form documented for the Entra admin center |

**The owner checks the confirmed form by hand on the demo,** against every check below. It can't be automated: it needs a signed-in browser. The pull request records the result of each check.

| # | Signed in to the portal as | Expected |
|---|---|---|
| 1 | A member of that tenant, with it as the current directory | The app registration's Overview |
| 2 | An account in two tenants, with the *other* one current | The portal changes directory, then shows the Overview |
| 3 | A guest in that tenant | The same as 2 |
| 4 | Nobody | Sign-in, then the Overview |
| 5 | A member of a tenant Lookout syncs without delta queries | The Overview |
| 6 | Someone with no access to that tenant | The portal's own error. Lookout can do nothing more |

If it fails, try the fallback forms in turn and keep the first that passes. If none passes checks 2 and 3, use the one that passes 1, 4 and 5, and say in the pull request that the portal doesn't change directory by URL.

### 3.2 The helper

One function, in the web app, which already holds the three IDs on `AppRegistration` (`entraTenantId`, `appId`, `objectId`). No API change.

- `web/src/azurePortal.ts`: `azurePortalAppRegistrationUrl({ entraTenantId, appId, objectId }): string | undefined`.
- It returns `undefined` unless all three are GUIDs (`/^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$/i`), and lower-cases them. So nothing but three GUIDs is ever put in the URL, and the page shows no link without them.
- The host is one constant, `https://portal.azure.com`.
- `azurePortal.test.ts`: the exact URL for a sample set of IDs; `undefined` for a missing, an empty, a malformed and a non-GUID value of each; upper-case input comes out lower-case.

### 3.3 Sovereign clouds (D5)

Lookout signs in and calls Microsoft Graph in the public cloud only (`AuthorityURL` in `server/internal/azure/graphclient.go` defaults to `login.microsoftonline.com`, with no setting). Only Key Vault's DNS suffixes can be extended (`LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`). So every app registration Lookout holds is in the public cloud, and `portal.azure.com` is right for all of them.

When Lookout gains a setting for another cloud, the helper's host follows that setting. Azure Government's portal is `https://portal.azure.us` ([Microsoft's page](https://learn.microsoft.com/en-us/azure/azure-government/documentation-government-get-started-connect-with-portal)).

## 4. Follow-ups, not in this change

- The same link in each row of the app registration lists. It would need a place in a row that's already full.
- An Entra tenant's page, to the tenant's overview, and a Key Vault connection's page, to its app registration with the same helper.
- A Registered vault's page can't have one yet: the portal's link to a vault needs its subscription and resource group, and Lookout holds only its URI.

## 5. Size

**S**, one pull request:

1. `azurePortal.ts` and its test.
2. The link in `TenantAndTeam` and after a connection's sentence, in `web/src/pages/org/AppRegistrationPage.tsx`, with a component test for when it shows.
3. The checks of §3.1 by hand, recorded in the pull request.
4. `direction.md`, the app registration page's paragraph: "a line of its Entra tenant, write mode and Team, then a text link, Open in the Azure portal, which opens it there in a new tab".
5. The trademark notice in `README.md`.
