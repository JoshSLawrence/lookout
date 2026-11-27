import { useMutation, useQueryClient } from "@tanstack/react-query";

import type { VaultConnectionUses } from "./api/client";
import { testKeyVaultConnection } from "./api/queries";

// What the Connections tab's table and a Key Vault connection's page do the
// same way.

/** Loads again whatever a Key Vault connection's change changes. */
export function useReload(orgSlug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
}

/** Tests a Key Vault connection, and loads it again with what that found. */
export function useConnectionTest(orgSlug: string, connectionId: string) {
  const reload = useReload(orgSlug);
  return useMutation({
    mutationFn: () => testKeyVaultConnection(orgSlug, connectionId),
    onSuccess: reload,
  });
}

/** Whether nothing reaches a vault with a connection. */
export function unused(u: VaultConnectionUses): boolean {
  return u.vaults.length === 0 && !u.unregisteredVaults && u.unregisteredBindingCount === 0;
}
