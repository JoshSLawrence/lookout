import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronUp } from "lucide-react";
import { useId, useState } from "react";

import type { AppRegistration } from "../api/client";
import { teamsQuery } from "../api/queries";
import { ActivityLog } from "./Activity";
import { Button, Section } from "./ui";

/**
 * An app registration's Activity, as a Section of its page: every audit
 * entry related to it, over its whole history, including before the Team
 * that claims it now claimed it, less other Teams' claim requests for a
 * member who isn't an Organization admin. For Team members of that Team
 * and Organization admins, which the app registration's canSeeActivity
 * says.
 *
 * It starts collapsed, so the page stays short, and loads only once it's
 * first shown; after that, hiding it keeps its filters and entries.
 */
export function AppRegistrationActivity({
  orgSlug,
  app,
}: {
  orgSlug: string;
  app: Pick<AppRegistration, "id" | "displayName">;
}) {
  const panelId = useId();
  const [open, setOpen] = useState(false);
  const [opened, setOpened] = useState(false);
  const teams = useQuery({ ...teamsQuery(orgSlug), enabled: opened });
  return (
    <Section
      title="Activity"
      // Collapsed, it's one short line, so the page stays short.
      description={
        open
          ? "Everything Lookout recorded about this app registration, including before its Team claimed it. Entries can’t be edited or deleted."
          : undefined
      }
      actions={
        <Button
          variant="ghost"
          size="xs"
          icon={open ? ChevronUp : ChevronDown}
          aria-expanded={open}
          aria-controls={panelId}
          onClick={() => {
            setOpen(!open);
            setOpened(true);
          }}
        >
          {open ? "Hide Activity" : "Show Activity"}
        </Button>
      }
    >
      <div id={panelId} hidden={!open}>
        {opened && (
          <ActivityLog
            orgSlug={orgSlug}
            label={`Activity of ${app.displayName}`}
            of={{ appRegistrationId: app.id }}
            options={{ teams: teams.data?.map((t) => ({ value: t.id, label: t.name })) }}
          />
        )}
      </div>
    </Section>
  );
}
