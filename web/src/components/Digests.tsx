import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import type {
  DigestCadence,
  DigestWeekday,
  Me,
  OrganizationDigest,
  TeamDigest,
} from "../api/client";
import {
  orgTimeZoneQuery,
  organizationDigestQuery,
  setOrgTimeZone,
  setOrganizationDigest,
  setTeamDigest,
  teamDigestQuery,
} from "../api/queries";
import {
  Button,
  Card,
  ErrorAlert,
  Field,
  Input,
  Loading,
  Pill,
  Section,
  Select,
  Skeleton,
  Time,
} from "./ui";

const cadences: [DigestCadence, string][] = [
  ["off", "Off"],
  ["daily", "Daily"],
  ["weekly", "Weekly"],
];

const weekdays: [DigestWeekday, string][] = [
  ["monday", "Monday"],
  ["tuesday", "Tuesday"],
  ["wednesday", "Wednesday"],
  ["thursday", "Thursday"],
  ["friday", "Friday"],
  ["saturday", "Saturday"],
  ["sunday", "Sunday"],
];

/** Every IANA time zone the browser knows, with UTC, and `current` if it doesn't know it. */
function timeZoneOptions(current: string): string[] {
  const zones = new Set(Intl.supportedValuesOf("timeZone"));
  zones.add("UTC");
  zones.add(current);
  return [...zones].sort();
}

/** When a digest goes out, as the person edits it. */
interface Schedule {
  cadence: DigestCadence;
  time: string;
  weekday: DigestWeekday;
}

/** The cadence, time of day and, for a weekly digest, weekday of a digest. */
function ScheduleFields({
  value,
  onChange,
  disabled,
}: {
  value: Schedule;
  onChange: (s: Schedule) => void;
  disabled: boolean;
}) {
  return (
    <>
      <Field label="How often" className="w-32">
        <Select
          value={value.cadence}
          disabled={disabled}
          onChange={(e) => {
            onChange({ ...value, cadence: e.target.value as DigestCadence });
          }}
        >
          {cadences.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </Select>
      </Field>
      {value.cadence !== "off" && (
        <Field label="Time of day" className="w-32">
          <Input
            type="time"
            required
            value={value.time}
            disabled={disabled}
            onChange={(e) => {
              onChange({ ...value, time: e.target.value });
            }}
          />
        </Field>
      )}
      {value.cadence === "weekly" && (
        <Field label="Day" className="w-36">
          <Select
            value={value.weekday}
            disabled={disabled}
            onChange={(e) => {
              onChange({ ...value, weekday: e.target.value as DigestWeekday });
            }}
          >
            {weekdays.map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
      )}
    </>
  );
}

function TimeZoneSelect({
  label,
  value,
  onChange,
  disabled,
}: {
  label: string;
  value: string;
  onChange: (tz: string) => void;
  disabled: boolean;
}) {
  return (
    <Field label={label} className="w-64 max-w-full">
      <Select
        value={value}
        disabled={disabled}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      >
        {timeZoneOptions(value).map((tz) => (
          <option key={tz} value={tz}>
            {tz}
          </option>
        ))}
      </Select>
    </Field>
  );
}

/** Says when a digest next goes out, if it's on. */
function NextDigest({ at }: { at: string | null }) {
  return (
    <p className="mt-3 text-sm text-fg-2">
      {at === null ? (
        "It’s off."
      ) : (
        <>
          The next one is due <Time at={at} />, unless it would be empty.
        </>
      )}
    </p>
  );
}

/**
 * A Team's Team digest settings: the Team settings Digest tab. Team owners
 * and Organization admins change them; everyone else sees them.
 */
export function TeamDigestPanel({ orgSlug, teamId }: { orgSlug: string; teamId: string }) {
  const digest = useQuery(teamDigestQuery(orgSlug, teamId));
  return (
    <Card
      title="Team digest"
      description="A summary email to every Team member: what happened to this Team’s claimed app registrations since the last one, and what’s due before the next. It lists everything, even what people were already emailed about. An empty digest isn’t sent."
    >
      {digest.isPending && <Loading />}
      <ErrorAlert error={digest.error} />
      {digest.data && (
        <TeamDigestForm
          key={JSON.stringify(digest.data)}
          orgSlug={orgSlug}
          teamId={teamId}
          saved={digest.data}
        />
      )}
    </Card>
  );
}

/** When a digest goes out, in a sentence: "Mondays at 08:00, Europe/London." */
function describeSchedule(d: TeamDigest): string {
  if (d.cadence === "off") return "It’s off.";
  const day = weekdays.find(([v]) => v === d.weekday)?.[1] ?? d.weekday;
  const when = d.cadence === "daily" ? "Every day" : `${day}s`;
  return `${when} at ${d.time}, ${d.timeZone}.`;
}

/**
 * The Team digest in brief, for the Team page's rail: how often it goes out
 * and when it's next due. onEdit opens the Digest tab.
 */
export function TeamDigestCard({
  orgSlug,
  teamId,
  onEdit,
}: {
  orgSlug: string;
  teamId: string;
  onEdit: () => void;
}) {
  const digest = useQuery(teamDigestQuery(orgSlug, teamId));
  const d = digest.data;
  return (
    <Card
      title="Team digest"
      actions={
        d && (
          <Pill tone={d.cadence === "off" ? "neutral" : "success"} dot={d.cadence !== "off"}>
            {cadences.find(([v]) => v === d.cadence)?.[1]}
          </Pill>
        )
      }
      footer={
        d?.canManage ? (
          <Button size="xs" variant="ghost" aria-label="Edit the Team digest" onClick={onEdit}>
            Edit
          </Button>
        ) : undefined
      }
    >
      {digest.isError ? (
        <p className="text-sm text-fg-2">Couldn’t load the Team digest.</p>
      ) : d === undefined ? (
        <>
          <span className="sr-only">Loading…</span>
          <Skeleton className="h-4 w-4/5" />
          <Skeleton className="mt-2 h-3 w-2/5" />
        </>
      ) : (
        <div className="text-sm">
          <p className="text-fg-2">
            {describeSchedule(d)}
            {d.cadence !== "off" && " It goes to every Team member."}
          </p>
          {d.nextDigestAt !== null && (
            <p className="mt-1.5 text-xs text-fg-3">
              Next: <Time at={d.nextDigestAt} />
            </p>
          )}
        </div>
      )}
    </Card>
  );
}

/** Whether a draft schedule is the saved one, so there's nothing to save. */
function sameSchedule(a: Schedule, b: Schedule): boolean {
  return a.cadence === b.cadence && a.time === b.time && a.weekday === b.weekday;
}

function TeamDigestForm({
  orgSlug,
  teamId,
  saved,
}: {
  orgSlug: string;
  teamId: string;
  saved: TeamDigest;
}) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<Schedule>({
    cadence: saved.cadence,
    time: saved.time,
    weekday: saved.weekday,
  });
  const save = useMutation({
    mutationFn: (s: Schedule) => setTeamDigest(orgSlug, teamId, s),
    onSuccess: (d) => {
      queryClient.setQueryData(teamDigestQuery(orgSlug, teamId).queryKey, d);
    },
  });
  return (
    <form
      aria-label="Team digest"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}
    >
      <p className="text-sm text-fg-2">
        Times are in the Organization’s time zone,{" "}
        <strong className="font-semibold text-fg">{saved.timeZone}</strong>.
        {saved.canManage ? "" : " Only Team owners and Organization admins can change it."}
      </p>
      <div className="mt-3 flex flex-wrap items-end gap-3">
        <ScheduleFields
          value={draft}
          onChange={setDraft}
          disabled={!saved.canManage || save.isPending}
        />
        {saved.canManage && (
          <Button
            type="submit"
            variant="primary"
            disabled={sameSchedule(draft, saved)}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            Save
          </Button>
        )}
      </div>
      <NextDigest at={saved.nextDigestAt} />
      <ErrorAlert error={save.error} />
    </form>
  );
}

/**
 * The Account settings section where a member opts in to, or out of, the
 * Organization digest of each of their Organizations.
 */
export function OrganizationDigestSection({ me }: { me: Me }) {
  const [chosen, setSlug] = useState<string>();
  const slug = me.organizations.some((o) => o.slug === chosen)
    ? chosen
    : (me.defaultOrganizationSlug ?? me.organizations[0]?.slug);
  // Without an Organization there's no digest; the page says how to join one.
  if (slug === undefined) return null;
  return (
    <Section
      title="Organization digest"
      description="A summary email of a whole Organization, sent only to you: what happened since the last one, and what’s due before the next. It’s off until you opt in. An empty digest isn’t sent."
    >
      <Field label="Digest of" className="w-64 max-w-full">
        <Select
          value={slug}
          onChange={(e) => {
            setSlug(e.target.value);
          }}
        >
          {me.organizations.map((o) => (
            <option key={o.slug} value={o.slug}>
              {o.name}
            </option>
          ))}
        </Select>
      </Field>
      <OrganizationDigestSettings key={slug} orgSlug={slug} />
    </Section>
  );
}

function OrganizationDigestSettings({ orgSlug }: { orgSlug: string }) {
  const digest = useQuery(organizationDigestQuery(orgSlug));
  return (
    <>
      {digest.isPending && <Loading />}
      <ErrorAlert error={digest.error} />
      {digest.data && (
        <OrganizationDigestForm
          key={JSON.stringify(digest.data)}
          orgSlug={orgSlug}
          saved={digest.data}
        />
      )}
    </>
  );
}

function OrganizationDigestForm({
  orgSlug,
  saved,
}: {
  orgSlug: string;
  saved: OrganizationDigest;
}) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<Schedule & { timeZone: string }>({
    cadence: saved.cadence,
    time: saved.time,
    weekday: saved.weekday,
    timeZone: saved.timeZone,
  });
  const save = useMutation({
    mutationFn: (d: Schedule & { timeZone: string }) => setOrganizationDigest(orgSlug, d),
    onSuccess: (d) => {
      queryClient.setQueryData(organizationDigestQuery(orgSlug).queryKey, d);
    },
  });
  return (
    <form
      aria-label="Organization digest"
      className="mt-3"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}
    >
      <div className="flex flex-wrap items-end gap-3">
        <ScheduleFields
          value={draft}
          onChange={(s) => {
            setDraft({ ...draft, ...s });
          }}
          disabled={save.isPending}
        />
        {draft.cadence !== "off" && (
          <TimeZoneSelect
            label="Time zone"
            value={draft.timeZone}
            onChange={(timeZone) => {
              setDraft({ ...draft, timeZone });
            }}
            disabled={save.isPending}
          />
        )}
        <Button
          type="submit"
          variant="primary"
          disabled={sameSchedule(draft, saved) && draft.timeZone === saved.timeZone}
          loading={save.isPending}
          loadingLabel="Saving…"
        >
          Save
        </Button>
      </div>
      <NextDigest at={saved.nextDigestAt} />
      <ErrorAlert error={save.error} />
    </form>
  );
}

/**
 * The Organization's time zone, which Team digests are scheduled in. Only
 * Organization admins change it.
 */
export function OrganizationTimeZoneSection({ orgSlug }: { orgSlug: string }) {
  const timeZone = useQuery(orgTimeZoneQuery(orgSlug));
  return (
    <Section
      title="Time zone"
      description="Team digests go out at their time of day in this time zone. Each member chooses their own for their Organization digest."
    >
      {timeZone.isPending && <Loading />}
      <ErrorAlert error={timeZone.error} />
      {timeZone.data !== undefined && (
        <TimeZoneForm key={timeZone.data} orgSlug={orgSlug} saved={timeZone.data} />
      )}
    </Section>
  );
}

function TimeZoneForm({ orgSlug, saved }: { orgSlug: string; saved: string }) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(saved);
  const save = useMutation({
    mutationFn: (tz: string) => setOrgTimeZone(orgSlug, tz),
    onSuccess: async (tz) => {
      queryClient.setQueryData(orgTimeZoneQuery(orgSlug).queryKey, tz);
      // Team digests' next send times move with it.
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
    },
  });
  return (
    <form
      aria-label="Time zone"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}
    >
      <div className="flex flex-wrap items-end gap-3">
        <TimeZoneSelect
          label="Organization time zone"
          value={draft}
          onChange={setDraft}
          disabled={save.isPending}
        />
        <Button
          type="submit"
          variant="primary"
          disabled={draft === saved}
          loading={save.isPending}
          loadingLabel="Saving…"
        >
          Save
        </Button>
      </div>
      <ErrorAlert error={save.error} />
    </form>
  );
}
