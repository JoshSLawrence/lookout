import { describe, expect, it } from "vitest";

import { azurePortalAppRegistrationUrl } from "./azurePortal";

const tenantId = "aaaaaaaa-1111-4111-8111-111111111111";
const appId = "e1e1e1e1-0000-4000-8000-000000000001";

describe("azurePortalAppRegistrationUrl", () => {
  it("opens the app registration's Overview in its Entra tenant", () => {
    expect(azurePortalAppRegistrationUrl(tenantId, appId)).toBe(
      "https://portal.azure.com/#@aaaaaaaa-1111-4111-8111-111111111111/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/e1e1e1e1-0000-4000-8000-000000000001",
    );
  });

  it("lower-cases the IDs", () => {
    expect(
      azurePortalAppRegistrationUrl(
        "AAAAAAAA-1111-4111-8111-11111111111A",
        "E1E1E1E1-0000-4000-8000-00000000000F",
      ),
    ).toBe(
      "https://portal.azure.com/#@aaaaaaaa-1111-4111-8111-11111111111a/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/e1e1e1e1-0000-4000-8000-00000000000f",
    );
  });

  it.each([
    ["no tenant ID", undefined, appId],
    ["a null tenant ID", null, appId],
    ["an empty tenant ID", "", appId],
    ["no app ID", tenantId, undefined],
    ["a null app ID", tenantId, null],
    ["an empty app ID", tenantId, ""],
  ])("is undefined with %s", (_, tenant, app) => {
    expect(azurePortalAppRegistrationUrl(tenant, app)).toBeUndefined();
  });

  it.each([
    ["a domain for the tenant", "contoso.onmicrosoft.com", appId],
    ["a GUID in braces", `{${tenantId}}`, appId],
    ["a GUID without hyphens", tenantId.replaceAll("-", ""), appId],
    ["a GUID one character short", tenantId.slice(1), appId],
    ["a GUID with a non-hex character", `g${tenantId.slice(1)}`, appId],
    ["a GUID with a trailing newline", tenantId, `${appId}\n`],
    ["a GUID with a path after it", tenantId, `${appId}/../../evil`],
    ["a GUID with a fragment", `${tenantId}#x`, appId],
    ["a GUID with a leading space", tenantId, ` ${appId}`],
    ["a URL", "https://example.com/", appId],
  ])("is undefined with %s", (_, tenant, app) => {
    expect(azurePortalAppRegistrationUrl(tenant, app)).toBeUndefined();
  });
});
