// Links into the Azure portal, built only from IDs Lookout already holds.
// Lookout signs in and calls Microsoft Graph in the public cloud alone, so
// the portal is always the public one. When Lookout gains a setting for
// another cloud, the host follows it, such as https://portal.azure.us for
// Azure Government (docs/design/proposals/open-in-azure.md, §3.3).

const portal = "https://portal.azure.com";

/** A GUID, as Entra writes tenant, application (client) and object IDs. */
const guid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;

const isGuid = (id: string | null | undefined): id is string => !!id && guid.test(id);

/** The IDs of an app registration that its page in the portal needs. */
export interface PortalAppRegistration {
  /** The Entra tenant's ID. */
  entraTenantId: string | null | undefined;
  /** The application (client) ID. */
  appId: string | null | undefined;
  /** The application object's ID. */
  objectId: string | null | undefined;
}

/**
 * The Azure portal's page of an app registration, its Overview, in its Entra
 * tenant: the portal changes to that directory first. Undefined unless all
 * three IDs are GUIDs, so nothing else is ever put in the URL, and the page
 * shows no link without one.
 *
 * Microsoft documents no link to an app registration. This form, with the
 * application object's ID and isMSAApp~/false, is the one the owner has
 * working in another app. Should it stop working, the design's two earlier
 * candidates, with the application (client) ID alone, are:
 *
 *   https://portal.azure.com/#@<tenant-id>/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>
 *   https://portal.azure.com/<tenant-id>#view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/<app-id>
 */
export function azurePortalAppRegistrationUrl({
  entraTenantId,
  appId,
  objectId,
}: PortalAppRegistration): string | undefined {
  if (!isGuid(entraTenantId) || !isGuid(appId) || !isGuid(objectId)) return undefined;
  const tenant = entraTenantId.toLowerCase();
  const app = appId.toLowerCase();
  const object = objectId.toLowerCase();
  return `${portal}/#@${tenant}/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/${app}/objectId/${object}/isMSAApp~/false`;
}
