import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { teamDigestQuery, teamEmailQuery } from "../api/queries";
import {
  extraAddressParts,
  extraAddressSettings,
  teamDigestInvalid,
  teamDigestPart,
  teamDigestSettings,
} from "../notificationSettings";
import { TeamDigestPanel } from "./Digests";
import { TeamEmailCard } from "./TeamEmail";
import { SettingsForm, useSettingsForm, type SettingValues } from "./ui";

/**
 * A Team's Notifications tab: its Team digest and, for its own members and
 * Organization admins, who gets its email. The Team digest's settings and
 * each extra address's switches are one settings form (direction.md §3,
 * Saving settings), whose Save sends the digest if it changed and a request
 * for each address that changed, then reloads once. Adding and removing an
 * address happen in their dialogs, at once, and keep the other changes.
 */
export function TeamNotifications({
  orgSlug,
  teamId,
  teamName,
  showWho,
  myId,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  /** Whether to show who gets its email: for its own members and Organization admins. */
  showWho: boolean;
  /** The signed-in Account's id, to mark their own row. */
  myId: string | undefined;
}) {
  const queryClient = useQueryClient();
  const digest = useQuery(teamDigestQuery(orgSlug, teamId));
  const email = useQuery({ ...teamEmailQuery(orgSlug, teamId), enabled: showWho });
  // The addresses whose switches the save under way has saved, for the
  // reload after: one set for the form's life, added to and read only by
  // the save.
  const [savedAddresses] = useState(() => new Set<string>());
  const form = useSettingsForm<SettingValues>({
    saved: { ...teamDigestSettings(digest.data), ...extraAddressSettings(email.data) },
    parts: [
      // Only for those who can change it, as only they have its fields.
      ...(digest.data?.canManage ? [teamDigestPart(orgSlug, teamId)] : []),
      // Only Team owners and Organization admins get any.
      ...extraAddressParts(queryClient, orgSlug, teamId, email.data, (id) => {
        savedAddresses.add(id);
      }),
    ],
    invalid: teamDigestInvalid,
    // Once, after the last request, if an address saved: the Team, for what
    // that also changes, such as the Team digest's count of recipients, and
    // its Activity. A Team digest's own answer is what's saved of it.
    onSettled: () => {
      if (savedAddresses.size === 0) return Promise.resolve();
      savedAddresses.clear();
      return queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
    },
  });
  return (
    <SettingsForm
      form={form}
      label={`Notifications of ${teamName}`}
      place={`the ${teamName} Team’s Notifications tab`}
    >
      <TeamDigestPanel orgSlug={orgSlug} teamId={teamId} form={form} />
      {showWho && (
        <TeamEmailCard
          orgSlug={orgSlug}
          teamId={teamId}
          teamName={teamName}
          myId={myId}
          form={form}
        />
      )}
    </SettingsForm>
  );
}
