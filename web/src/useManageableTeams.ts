import { useQuery } from "@tanstack/react-query";

import { myOrgTeamsQuery, orgQuery, teamSearchQuery } from "./api/queries";
import type { TeamRef } from "./components/TeamSearch";

/**
 * Which Teams the signed-in Account can claim, request and release for: an
 * Organization admin, every Team; anyone else, the Teams they own. first
 * is the one to offer first, by name, if there's any. Until enabled, it
 * asks for nothing, and manages none but as an Organization admin.
 */
export function useManageableTeams(
  orgSlug: string,
  enabled = true,
): {
  first: TeamRef | undefined;
  canManage: (teamId: string) => boolean;
} {
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  // An admin's first Team is the Organization's: the same search the
  // claim dialog shows first.
  const all = useQuery({ ...teamSearchQuery(orgSlug, ""), enabled: enabled && isAdmin });
  const mine = useQuery({
    ...myOrgTeamsQuery(orgSlug),
    enabled: enabled && org.data !== undefined && !isAdmin,
  });
  const owned = (mine.data?.teams ?? []).filter((t) => t.canManage);
  return {
    first: isAdmin ? all.data?.teams[0] : owned[0],
    canManage: (teamId) => isAdmin || owned.some((t) => t.id === teamId),
  };
}
