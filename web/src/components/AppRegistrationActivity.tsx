import { useQuery } from "@tanstack/react-query";

import type { AppRegistration } from "../api/client";
import { teamsQuery } from "../api/queries";
import { ActivityLog } from "./Activity";
import { Section } from "./ui";

/**
 * An app registration's Activity, as a Section of its page: every audit
 * entry related to it, over its whole history, including before the Team
 * that claims it now claimed it, less other Teams' claim requests for a
 * member who isn't an Organization admin. For Team members of that Team
 * and Organization admins, which the app registration's canSeeActivity
 * says.
 */
export function AppRegistrationActivity({
  orgSlug,
  app,
}: {
  orgSlug: string;
  app: Pick<AppRegistration, "id" | "displayName">;
}) {
  const teams = useQuery(teamsQuery(orgSlug));
  return (
    <Section
      title="Activity"
      description="Everything Lookout recorded about this app registration, including before its Team claimed it. Entries can’t be edited or deleted."
    >
      <ActivityLog
        orgSlug={orgSlug}
        label={`Activity of ${app.displayName}`}
        of={{ appRegistrationId: app.id }}
        options={{ teams: teams.data?.map((t) => ({ value: t.id, label: t.name })) }}
      />
    </Section>
  );
}
