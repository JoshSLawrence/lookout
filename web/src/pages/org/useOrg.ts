import { createContext, use } from "react";

import type { MyOrganization } from "../../api/client";

/** The Organization OrgLayout has loaded, for the pages under it. */
export const OrgContext = createContext<MyOrganization | null>(null);

/**
 * The Organization in the URL, as loaded. OrgLayout renders its pages only
 * once it has loaded, and keeps it through a reload that fails, so a page
 * under it always has one.
 */
export function useOrg(): MyOrganization {
  const org = use(OrgContext);
  if (org === null) {
    throw new Error("useOrg is only for pages under OrgLayout, which loads the Organization");
  }
  return org;
}
