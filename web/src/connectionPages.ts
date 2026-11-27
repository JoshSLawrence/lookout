import type { LinkProps } from "@tanstack/react-router";

/**
 * A connection's kind, as the API names it, or `vault`, a Registered vault:
 * what the Overview and the audit log link to.
 */
export type ConnectionObject = "entra" | "mail" | "key_vault" | "vault";

/**
 * The page of one connection or Registered vault, by its ID: an Entra
 * connection's is its Entra tenant's page (by tenant ID), a Key Vault
 * connection's and a Registered vault's their own, and the Mail
 * connection's the Email page, where it lives. Undefined without the ID
 * it needs.
 */
export function connectionPage(
  orgSlug: string,
  object: ConnectionObject,
  id: string | undefined,
): LinkProps | undefined {
  if (object === "mail") return { to: "/o/$orgSlug/email", params: { orgSlug } };
  if (id === undefined || id === "") return undefined;
  switch (object) {
    case "entra":
      return { to: "/o/$orgSlug/entra-tenants/$tenantId", params: { orgSlug, tenantId: id } };
    case "key_vault":
      return {
        to: "/o/$orgSlug/key-vaults/connections/$connectionId",
        params: { orgSlug, connectionId: id },
      };
    case "vault":
      return { to: "/o/$orgSlug/key-vaults/$vaultId", params: { orgSlug, vaultId: id } };
  }
}

/**
 * The list of a kind of connection, or of the Registered vaults, and its
 * link's words: for those the Overview has no room to link one by one. The
 * Mail connection, there being one, is its own.
 */
export function connectionList(
  orgSlug: string,
  object: ConnectionObject,
): { link: LinkProps; label: string } {
  switch (object) {
    case "entra":
      return {
        link: { to: "/o/$orgSlug/entra-tenants", params: { orgSlug } },
        label: "Open Entra tenants",
      };
    case "mail":
      return {
        link: { to: "/o/$orgSlug/email", params: { orgSlug } },
        label: "Open the Mail connection",
      };
    case "key_vault":
      return {
        link: { to: "/o/$orgSlug/key-vaults/connections", params: { orgSlug } },
        label: "Open the Key Vault connections",
      };
    case "vault":
      return {
        link: { to: "/o/$orgSlug/key-vaults", params: { orgSlug } },
        label: "Open Key Vaults",
      };
  }
}
