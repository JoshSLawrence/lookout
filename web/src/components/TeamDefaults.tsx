import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

import {
  ValidationFailedError,
  type OrganizationDefaults,
  type TeamDefaultValues,
  type TeamRotationDefaults,
} from "../api/client";
import {
  orgDefaultsQuery,
  setTeamRotationDefaults,
  teamRotationDefaultsQuery,
} from "../api/queries";
import { validateTeamDefaults, type LifetimeDays } from "../rotationPolicy";
import { RotationValueList } from "./RotationValues";
import { Button, Card, DaysSetting, ErrorAlert, Select, Setting, Skeleton, Time } from "./ui";

/**
 * A Team's Defaults tab: what its Rotation bindings use unless one sets
 * its own. Its Team owners and Organization admins change them; its Team
 * members see what's in force and where each value comes from.
 */
export function TeamDefaultsPanel({
  orgSlug,
  teamId,
  teamName,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
}) {
  const team = useQuery(teamRotationDefaultsQuery(orgSlug, teamId));
  const org = useQuery(orgDefaultsQuery(orgSlug));
  if (team.isError || org.isError) {
    return (
      <>
        <ErrorAlert error={team.error} />
        <ErrorAlert error={org.error} />
      </>
    );
  }
  if (!team.data || !org.data) return <PanelSkeleton />;
  if (!team.data.canManage) return <TeamDefaultsSummary defaults={team.data} />;
  return (
    <TeamDefaultsForm
      key={teamId}
      orgSlug={orgSlug}
      teamId={teamId}
      teamName={teamName}
      saved={team.data}
      org={org.data}
    />
  );
}

const title = "Rotation bindings";
const intro =
  "What this Team’s Rotation bindings use unless one sets its own. A blank value follows the Organization default.";

function PanelSkeleton() {
  return (
    <Card title={title} description={intro}>
      <span className="sr-only">Loading the Team’s defaults…</span>
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="mt-4 first:mt-0">
          <Skeleton className="h-3 w-1/5" />
          <Skeleton className="mt-2 h-[34px] w-56" />
        </div>
      ))}
    </Card>
  );
}

/** For a Team member: what's in force, and where each value comes from. */
function TeamDefaultsSummary({ defaults }: { defaults: TeamRotationDefaults }) {
  return (
    <Card
      title={title}
      description="What this Team’s Rotation bindings use unless one sets its own."
      footer={
        <p className="text-sm text-fg-3">Team owners and Organization admins change these.</p>
      }
    >
      <RotationValueList values={defaults.effective} />
    </Card>
  );
}

/** What the person has typed: blank follows the Organization default. */
interface Draft {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
}

const fields = [
  ["lifetime", "lifetimeDays"],
  ["threshold", "rotationThresholdDays"],
  ["headsUp", "headsUpOffsetDays"],
  ["deletionWarning", "deletionWarningOffsetDays"],
] as const;

function draftOf(own: TeamDefaultValues): Draft {
  const text = (n: number | null | undefined) => (n === null || n === undefined ? "" : String(n));
  return {
    lifetime: text(own.lifetimeDays),
    threshold: text(own.rotationThresholdDays),
    headsUp: text(own.headsUpOffsetDays),
    deletionWarning: text(own.deletionWarningOffsetDays),
  };
}

/** Each Organization default, by the draft's name for it. */
function orgValues(d: OrganizationDefaults) {
  return {
    lifetime: d.lifetime,
    threshold: d.rotationThreshold,
    headsUp: d.headsUpOffset,
    deletionWarning: d.deletionWarningOffset,
  };
}

const notANumber =
  "Enter a whole number of days, or leave it blank to follow the Organization default.";

/**
 * The Team's own values, from the draft, or a message per field that isn't
 * a number. One the Organization Locks is never sent: the Team can't set it.
 */
function parse(draft: Draft, org: OrganizationDefaults) {
  const o = orgValues(org);
  const own: TeamDefaultValues = {};
  const errors: Record<string, string[]> = {};
  for (const [key, field] of fields) {
    const text = draft[key].trim();
    if (o[key].locked || text === "") {
      own[field] = null;
      continue;
    }
    if (!/^\d{1,4}$/.test(text)) {
      errors[field] = [notANumber];
      continue;
    }
    own[field] = Number(text);
  }
  return { own, errors };
}

function TeamDefaultsForm({
  orgSlug,
  teamId,
  teamName,
  saved,
  org,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  saved: TeamRotationDefaults;
  org: OrganizationDefaults;
}) {
  const queryClient = useQueryClient();
  const unsavedId = useId();
  const [draft, setDraft] = useState(() => draftOf(saved.own));
  const [savedNow, setSavedNow] = useState(false);
  const save = useMutation({
    mutationFn: (own: TeamDefaultValues) =>
      setTeamRotationDefaults(orgSlug, teamId, own, saved.version),
    onSuccess: async (d) => {
      setDraft(draftOf(d.own));
      queryClient.setQueryData(teamRotationDefaultsQuery(orgSlug, teamId).queryKey, d);
      // Every binding of the Team that follows a value changed with it.
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
    },
  });
  const update = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
    setSavedNow(false);
    save.reset();
  };

  const o = orgValues(org);
  const { own, errors } = parse(draft, org);
  if (Object.keys(errors).length === 0) {
    const team = Object.fromEntries(Object.entries(own).filter(([, v]) => v !== null));
    for (const v of validateTeamDefaults(org, team).violations) {
      (errors[v.field] ??= []).push(v.message);
    }
  }
  // The API has the last word, in case it knows a rule this page doesn't,
  // such as the passwordLifetime policies of the Team's Entra tenants.
  if (save.error instanceof ValidationFailedError) {
    for (const v of save.error.violations) {
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  const invalid = Object.keys(errors).length > 0;
  const changed = JSON.stringify(draft) !== JSON.stringify(draftOf(saved.own));

  /** The help of a value the Organization Locks, which the Team can't change. */
  const lockedHelp = (days: number): ReactNode => (
    <span className="inline-flex items-center gap-1">
      <Lock aria-hidden size={12} />
      Locked by the Organization defaults. Every Team uses {days} days.
    </span>
  );
  const days = (
    key: "threshold" | "headsUp" | "deletionWarning",
    field: (typeof fields)[number][1],
    label: string,
    help: string,
  ) => {
    const value = o[key];
    return (
      <DaysSetting
        label={label}
        help={
          value.locked
            ? lockedHelp(value.days)
            : `${help} Organization default: ${String(value.days)}.`
        }
        value={value.locked ? String(value.days) : draft[key]}
        disabled={value.locked}
        placeholder={`Organization default: ${String(value.days)}`}
        width="max-w-56"
        errors={errors[field]}
        onChange={(text) => {
          update({ [key]: text });
        }}
      />
    );
  };

  return (
    <form
      noValidate
      aria-label={`Team defaults of ${teamName}`}
      onSubmit={(e) => {
        e.preventDefault();
        if (invalid || !changed) return;
        save.mutate(own, {
          onSuccess: () => {
            setSavedNow(true);
          },
        });
      }}
    >
      <Card
        title={title}
        description={intro}
        footer={
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <Button
                type="submit"
                variant="primary"
                disabled={invalid || !changed}
                loading={save.isPending}
                loadingLabel="Saving…"
                aria-describedby={changed ? unsavedId : undefined}
              >
                Save Team defaults
              </Button>
              <FormStatus
                changed={changed}
                savedNow={savedNow}
                defaults={saved}
                unsavedId={unsavedId}
              />
            </div>
            {!(save.error instanceof ValidationFailedError) && <ErrorAlert error={save.error} />}
          </div>
        }
      >
        <Setting
          label="Lifetime"
          help={
            o.lifetime.locked
              ? lockedHelp(o.lifetime.days)
              : "How long each new client secret stays valid."
          }
          errors={errors.lifetimeDays}
          input={(props) => (
            <Select
              {...props}
              className="max-w-56"
              disabled={o.lifetime.locked}
              value={o.lifetime.locked ? String(o.lifetime.days) : draft.lifetime}
              onChange={(e) => {
                update({ lifetime: e.target.value });
              }}
            >
              {o.lifetime.locked ? (
                <option value={o.lifetime.days}>{o.lifetime.days} days</option>
              ) : (
                <>
                  <option value="">{`Organization default (${String(o.lifetime.days)} days)`}</option>
                  {lifetimeChoices(org, draft.lifetime).map((d) => (
                    <option key={d} value={d}>
                      {d} days
                    </option>
                  ))}
                </>
              )}
            </Select>
          )}
        />
        {days(
          "threshold",
          "rotationThresholdDays",
          "Rotation threshold (days)",
          "How many days before the current client secret expires Lookout rotates it.",
        )}
        {days(
          "headsUp",
          "headsUpOffsetDays",
          "Heads-up offset (days)",
          "How many days before a managed client secret expires the Heads-up goes out.",
        )}
        {days(
          "deletionWarning",
          "deletionWarningOffsetDays",
          "Deletion-warning offset (days)",
          "How many days before a superseded client secret expires the Deletion warning goes out.",
        )}
      </Card>
    </form>
  );
}

/**
 * The Lifetimes the Team may choose: the Organization's allowed ones, and
 * one it chose before that the Organization no longer allows, so the form
 * shows what's saved, and says why it can't stay.
 */
function lifetimeChoices(org: OrganizationDefaults, chosen: string): LifetimeDays[] {
  const allowed = [...org.lifetime.allowedDays];
  const n = Number(chosen) as LifetimeDays;
  if (chosen !== "" && !allowed.includes(n)) allowed.push(n);
  return allowed.sort((a, b) => a - b);
}

/**
 * Beside Save: what's saved, who last changed it and when, and while the
 * form differs from it, that it's not saved yet, in the element unsavedId
 * names, which describes Save. Once saved, that it is, and what follows.
 */
function FormStatus({
  changed,
  savedNow,
  defaults,
  unsavedId,
}: {
  changed: boolean;
  savedNow: boolean;
  defaults: TeamRotationDefaults;
  unsavedId: string;
}) {
  if (savedNow && !changed) {
    return (
      <p role="status" className="text-sm text-fg-2">
        Saved. Rotation bindings that follow a value use the new one from their next rotation.
      </p>
    );
  }
  return (
    <p className="text-sm text-fg-2">
      {defaults.updatedAt ? (
        <>
          Last changed{defaults.updatedBy ? ` by ${defaults.updatedBy.displayName}` : ""},{" "}
          <Time at={defaults.updatedAt} />.
        </>
      ) : (
        "Every value follows the Organization default."
      )}
      {changed && (
        <>
          {" "}
          <span id={unsavedId} className="font-medium text-fg">
            Not saved yet.
          </span>{" "}
          Rotation bindings that follow a value change with it.
        </>
      )}
    </p>
  );
}
