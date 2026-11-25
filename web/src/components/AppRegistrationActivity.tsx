import type { AppRegistration } from "../api/client";
import { ActivityLog } from "./Activity";

/**
 * An app registration's Activity, its page's last tab: every audit entry
 * related to it, over its whole history, including before the Team that
 * claims it now claimed it, less other Teams' claim requests for a member who
 * isn't an Organization admin. For Team members of that Team and Organization
 * admins, which the app registration's canSeeActivity says.
 */
export function AppRegistrationActivity({
  orgSlug,
  app,
}: {
  orgSlug: string;
  app: Pick<AppRegistration, "id" | "displayName">;
}) {
  return (
    <>
      <p className="mb-3 max-w-[72ch] text-sm text-fg-2">
        Everything Lookout recorded about this app registration, including before its Team claimed
        it. Entries can’t be edited or deleted.
      </p>
      <ActivityLog
        orgSlug={orgSlug}
        label={`Activity of ${app.displayName}`}
        of={{ appRegistrationId: app.id }}
        options={{ teams: true }}
      />
    </>
  );
}
