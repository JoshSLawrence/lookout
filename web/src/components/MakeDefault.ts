import { useMutation, useQueryClient } from "@tanstack/react-query";

import { setDefaultOrganization } from "../api/queries";
import { useToast } from "./ui";

/**
 * Makes one of the Account's Organizations its Default Organization, where
 * it lands after signing in: "Make default" on the Account page's Your
 * Organizations table, and "Make … your default" in the Organization
 * switcher. Both say so in the same toast, once the Account is read again.
 */
export function useMakeDefault({ onDone }: { onDone?: (slug: string) => void } = {}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: (org: { slug: string; name: string }) => setDefaultOrganization(org.slug),
    onSuccess: async (_, org) => {
      await queryClient.invalidateQueries({ queryKey: ["me"] });
      toast.show({ title: `${org.name} is now your Default Organization.`, tone: "success" });
      onDone?.(org.slug);
    },
  });
}
