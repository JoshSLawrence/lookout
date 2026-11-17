import { useQuery } from "@tanstack/react-query";

import type { AppRegistration } from "../api/client";
import { teamsQuery } from "../api/queries";
import { ActivityCard } from "./Activity";

/**
 * An app registration's Activity: every audit entry related to it, over
 * its whole history, including before the Team that claims it now claimed
 * it. For Team members of that Team and Organization admins, which the
 * app registration's canSeeActivity says.
 */
export function AppRegistrationActivity({
  orgSlug,
  app,
  className,
}: {
  orgSlug: string;
  app: Pick<AppRegistration, "id" | "displayName">;
  className?: string;
}) {
  const teams = useQuery(teamsQuery(orgSlug));
  return (
    <ActivityCard
      className={className}
      orgSlug={orgSlug}
      title="Activity"
      description="Everything Lookout recorded about this app registration, including before its Team claimed it. Entries can’t be edited or deleted."
      label={`Activity of ${app.displayName}`}
      of={{ appRegistrationId: app.id }}
      options={{ teams: teams.data?.map((t) => ({ value: t.id, label: t.name })) }}
    />
  );
}
