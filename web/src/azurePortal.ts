// Links into the Azure portal, built only from IDs Lookout already holds.
// Lookout signs in and calls Microsoft Graph in the public cloud alone, so
// the portal is always the public one. When Lookout gains a setting for
// another cloud, the host follows it, such as https://portal.azure.us for
// Azure Government (docs/design/proposals/open-in-azure.md, §3.3).

const portal = "https://portal.azure.com";

/** A GUID, as Entra writes tenant and application (client) IDs. */
const guid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;

/**
 * The Azure portal's page of an app registration, its Overview, in its Entra
 * tenant: the portal changes to that directory first. Undefined unless both
 * IDs are GUIDs, so nothing else is ever put in the URL, and the page shows
 * no link without one.
 *
 * Microsoft documents no link to an app registration. This is the form #340
 * gives, with the tenant after `#@`. The other in use puts the tenant in the
 * path, as the Microsoft Entra admin center's documented links do:
 *
 *   https://portal.azure.com/<tenant-id>#view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>
 *
 * The pull request that added this records which the checks by hand chose.
 */
export function azurePortalAppRegistrationUrl(
  tenantId: string | null | undefined,
  appId: string | null | undefined,
): string | undefined {
  if (!tenantId || !appId || !guid.test(tenantId) || !guid.test(appId)) return undefined;
  const tenant = tenantId.toLowerCase();
  const app = appId.toLowerCase();
  return `${portal}/#@${tenant}/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/${app}`;
}
