import { describe, expect, it } from "vitest";

import { azurePortalAppRegistrationUrl, type PortalAppRegistration } from "./azurePortal";

const guid = "e1e1e1e1-0000-4000-8000-000000000001";
const ids: PortalAppRegistration = {
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  appId: guid,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
};

describe("azurePortalAppRegistrationUrl", () => {
  it("opens the app registration's Overview in its Entra tenant", () => {
    expect(azurePortalAppRegistrationUrl(ids)).toBe(
      "https://portal.azure.com/#@aaaaaaaa-1111-4111-8111-111111111111/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/e1e1e1e1-0000-4000-8000-000000000001/objectId/d1d1d1d1-0000-4000-8000-000000000001/isMSAApp~/false",
    );
  });

  it("lower-cases the IDs", () => {
    expect(
      azurePortalAppRegistrationUrl({
        entraTenantId: "AAAAAAAA-1111-4111-8111-11111111111A",
        appId: "E1E1E1E1-0000-4000-8000-00000000000F",
        objectId: "D1D1D1D1-0000-4000-8000-00000000000C",
      }),
    ).toBe(
      "https://portal.azure.com/#@aaaaaaaa-1111-4111-8111-11111111111a/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/e1e1e1e1-0000-4000-8000-00000000000f/objectId/d1d1d1d1-0000-4000-8000-00000000000c/isMSAApp~/false",
    );
  });

  const fields = ["entraTenantId", "appId", "objectId"] as const;

  describe.each(fields)("with %s", (field) => {
    it.each([
      ["missing", undefined],
      ["null", null],
      ["empty", ""],
    ])("is undefined when it's %s", (_, value) => {
      expect(azurePortalAppRegistrationUrl({ ...ids, [field]: value })).toBeUndefined();
    });

    it.each([
      ["a domain", "contoso.onmicrosoft.com"],
      ["a GUID in braces", `{${guid}}`],
      ["a GUID without hyphens", guid.replaceAll("-", "")],
      ["a GUID one character short", guid.slice(1)],
      ["a GUID with a non-hex character", `g${guid.slice(1)}`],
      ["a GUID with a trailing newline", `${guid}\n`],
      ["a GUID with a path after it", `${guid}/../../evil`],
      ["a GUID with a fragment", `${guid}#x`],
      ["a GUID with a leading space", ` ${guid}`],
      ["a URL", "https://example.com/"],
    ])("is undefined when it's %s", (_, value) => {
      expect(azurePortalAppRegistrationUrl({ ...ids, [field]: value })).toBeUndefined();
    });
  });
});
