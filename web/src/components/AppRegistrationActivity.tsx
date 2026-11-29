import { useSearch } from "@tanstack/react-router";

import type { AppRegistration } from "../api/client";
import { appRegistrationActivityFilters } from "../appRegistrationSearch";
import { ActivityLog } from "./Activity";

/**
 * An app registration's Activity, its page's last tab: every audit entry
 * related to it, over its whole history, including before the Team that
 * claims it now claimed it, less other Teams' claim requests for a member who
 * isn't an Organization admin. For Team members of that Team and Organization
 * admins, which the app registration's canSeeActivity says. Its filters
 * live in the page's URL with its tab.
 */
export function AppRegistrationActivity({
  orgSlug,
  app,
}: {
  orgSlug: string;
  app: Pick<AppRegistration, "id" | "displayName">;
}) {
  const filters = appRegistrationActivityFilters(useSearch({ strict: false }));
  return (
    <>
      <p className="mb-3 text-sm text-fg-2">
        Everything Lookout recorded about it, including before its Team claimed it.
      </p>
      <ActivityLog
        orgSlug={orgSlug}
        label={`Activity of ${app.displayName}`}
        of={{ appRegistrationId: app.id }}
        options={{ teams: true }}
        filters={filters}
      />
    </>
  );
}
