import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Send } from "lucide-react";
import { useId, useState } from "react";

import type {
  DigestAudience,
  DigestCadence,
  DigestSent,
  DigestWeekday,
  MyTeam,
  OrganizationDigest,
  TeamDigest,
} from "../api/client";
import {
  myTeamsQuery,
  organizationDigestQuery,
  sendOrganizationDigest,
  sendTeamDigest,
  setOrganizationDigest,
  setTeamDigest,
  teamDigestQuery,
} from "../api/queries";
import { teamRoleLabel } from "../labels";
import { timeZoneOptions } from "../timeZones";
import {
  Button,
  Card,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Loading,
  Pill,
  Radio,
  Select,
  Skeleton,
  Time,
  cx,
  linkStyles,
  useToast,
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

/**
 * Says when a digest next goes out, if it's on, in the time zone its
 * schedule is in.
 */
function NextDigest({ at, timeZone }: { at: string | null; timeZone: string }) {
  return (
    <p className="mt-3 text-sm text-fg-2">
      {at === null ? (
        "It’s off."
      ) : (
        <>
          The next one is due <Time at={at} timeZone={timeZone} />, unless it would have nothing to
          report.
        </>
      )}
    </p>
  );
}

function people(n: number): string {
  return n === 1 ? "1 person" : `${String(n)} people`;
}

/**
 * Send now: a button that opens a dialog to choose who the digest goes to,
 * all its recipients or just the signed-in person, and sends it. recipients
 * is how many people "All recipients" is, or null when they can only send
 * it to themselves. The send button says how many it goes to.
 */
function SendDigestNow({
  digestName,
  recipients,
  send,
}: {
  /** "Team digest" or "Organization digest". */
  digestName: string;
  recipients: number | null;
  send: (to: DigestAudience) => Promise<DigestSent>;
}) {
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const canSendToAll = recipients !== null && recipients > 0;
  const [to, setTo] = useState<DigestAudience>("self");
  const group = useId();
  const sendNow = useMutation({
    mutationFn: send,
    onSuccess: (sent) => {
      toast.show({
        title:
          sent.to === "self"
            ? `Sent the ${digestName} to you.`
            : `Sent the ${digestName} to ${people(sent.recipients)}.`,
        description: "It can take a minute or two to arrive.",
        tone: "success",
      });
      setOpen(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Just me to start, so Enter never emails everyone.
        if (o) setTo("self");
        sendNow.reset();
        setOpen(o);
      }}
      trigger={
        <Button size="xs" icon={Send}>
          Send now
        </Button>
      }
      title={`Send the ${digestName} now`}
      description="It says what the next digest would say if it were due now: what happened since the last one, and what’s due before the next. The schedule doesn’t change, and the next digest still covers everything since the last."
      form={{
        label: `Send the ${digestName} now`,
        onSubmit: () => {
          sendNow.mutate(to);
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            variant="primary"
            loading={sendNow.isPending}
            loadingLabel="Sending…"
          >
            {to === "recipients" && recipients !== null
              ? `Send to ${people(recipients)}`
              : "Send to me"}
          </Button>
        </>
      }
    >
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-2 text-xs font-medium text-fg-2">Send to</legend>
        {recipients !== null && (
          <Radio
            name={group}
            label="All recipients"
            help={
              recipients === 0
                ? "Nobody receives it yet."
                : `${people(recipients)}, as the scheduled digest goes.`
            }
            checked={to === "recipients"}
            disabled={!canSendToAll}
            onChange={() => {
              setTo("recipients");
            }}
          />
        )}
        <Radio
          name={group}
          label="Just me"
          help="Only you get it."
          checked={to === "self"}
          onChange={() => {
            setTo("self");
          }}
        />
      </fieldset>
      <ErrorAlert error={sendNow.error} />
    </Dialog>
  );
}

/**
 * A Team's Team digest settings: on the Team page's Notifications tab. Team
 * owners and Organization admins change them; everyone else sees them.
 */
export function TeamDigestPanel({ orgSlug, teamId }: { orgSlug: string; teamId: string }) {
  const digest = useQuery(teamDigestQuery(orgSlug, teamId));
  return (
    <Card
      region
      title="Team digest"
      description="A summary email to every Team member: what needs attention in this Team’s claimed app registrations, then how much happened to them since the last one and how much is due before the next, each count linking to Lookout. It counts everything, even what people were already emailed about. It isn’t sent when there’s nothing to count and nothing needs attention."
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
function describeSchedule(
  d: Pick<TeamDigest, "cadence" | "weekday" | "time" | "timeZone">,
): string {
  if (d.cadence === "off") return "It’s off.";
  const day = weekdays.find(([v]) => v === d.weekday)?.[1] ?? d.weekday;
  const when = d.cadence === "daily" ? "Every day" : `${day}s`;
  return `${when} at ${d.time}, ${d.timeZone}.`;
}

/**
 * The Team digest in brief, for the Team page's rail: how often it goes out
 * and when it's next due. onEdit opens the Notifications tab.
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
      region
      title="Team digest"
      pills={d && <CadencePill cadence={d.cadence} />}
      footer={
        d?.canManage ? (
          <>
            <SendDigestNow
              digestName="Team digest"
              recipients={d.recipients}
              send={(to) => sendTeamDigest(orgSlug, teamId, to)}
            />
            <Button size="xs" variant="ghost" aria-label="Edit the Team digest" onClick={onEdit}>
              Edit
            </Button>
          </>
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
              Next: <Time at={d.nextDigestAt} timeZone={d.timeZone} />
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
      <NextDigest at={saved.nextDigestAt} timeZone={saved.timeZone} />
      <ErrorAlert error={save.error} />
    </form>
  );
}

/**
 * The signed-in member's own Organization digest of one Organization, on
 * its Notifications page: its schedule, which they opt in to and change
 * here, and Send now.
 */
export function OrganizationDigestCard({
  orgSlug,
  orgName,
}: {
  orgSlug: string;
  /** The Organization's name, once it has loaded. */
  orgName: string | undefined;
}) {
  const digest = useQuery(organizationDigestQuery(orgSlug));
  const d = digest.data;
  return (
    <Card
      region
      title="Organization digest"
      pills={d && <CadencePill cadence={d.cadence} />}
      description={`A summary email of all of ${orgName ?? "this Organization"}, sent only to you: what needs attention, then how much happened since the last one and how much is due before the next, each count linking to Lookout. It’s off until you turn it on. It isn’t sent when there’s nothing to count and nothing needs attention.`}
      footer={
        d && (
          <SendDigestNow
            digestName="Organization digest"
            recipients={d.recipients}
            send={(to) => sendOrganizationDigest(orgSlug, to)}
          />
        )
      }
    >
      {digest.isPending && <Loading />}
      <ErrorAlert error={digest.error} />
      {d && <OrganizationDigestForm key={JSON.stringify(d)} orgSlug={orgSlug} saved={d} />}
    </Card>
  );
}

/** How often a digest goes out, as a Pill: green while it's on. */
function CadencePill({ cadence }: { cadence: DigestCadence }) {
  return (
    <Pill tone={cadence === "off" ? "neutral" : "success"} dot={cadence !== "off"}>
      {cadences.find(([v]) => v === cadence)?.[1]}
    </Pill>
  );
}

/**
 * The Team digests a member receives in one Organization: one line for each
 * Team they're on, saying when it goes out and linking to the Team, whose
 * Team owners set it. Read-only: it's the Team's, not theirs.
 */
export function YourTeamDigests({ orgSlug }: { orgSlug: string }) {
  const myTeams = useQuery(myTeamsQuery);
  const teams = myTeams.data?.filter((t) => t.organizationSlug === orgSlug);
  return (
    <Card
      region
      title="From your Teams"
      description="Each Team you’re on emails its Team digest to every Team member. Its Team owners set it on the Team’s Notifications tab."
    >
      <ErrorAlert error={myTeams.error} />
      {myTeams.isPending && (
        <>
          <span className="sr-only">Loading…</span>
          <Skeleton className="h-4 w-3/5" />
          <Skeleton className="mt-3 h-4 w-2/5" />
        </>
      )}
      {teams?.length === 0 && (
        <p className="text-sm text-fg-2">
          You aren’t on any Team here, so no Team digest comes to you.{" "}
          <Link
            to="/o/$orgSlug/teams"
            params={{ orgSlug }}
            search={{ mine: false }}
            className={linkStyles}
          >
            Find a Team
          </Link>
        </p>
      )}
      {teams && teams.length > 0 && (
        <ul aria-label="Your Teams’ digests" className="-my-3">
          {teams.map((t) => (
            <TeamDigestLine key={t.team.id} orgSlug={orgSlug} team={t} />
          ))}
        </ul>
      )}
    </Card>
  );
}

function TeamDigestLine({ orgSlug, team }: { orgSlug: string; team: MyTeam }) {
  const digest = useQuery(teamDigestQuery(orgSlug, team.team.id));
  const d = digest.data;
  return (
    <li
      aria-label={team.team.name}
      className="flex flex-wrap items-center gap-x-4 gap-y-1.5 border-t border-border py-3 first:border-t-0"
    >
      <div className="min-w-0 flex-[1_1_240px]">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: team.team.id }}
            search={{ tab: "notifications" }}
            className={cx(linkStyles, "font-medium [overflow-wrap:anywhere]")}
          >
            {team.team.name}
          </Link>
          <span className="text-xs text-fg-3">{teamRoleLabel[team.role]}</span>
        </div>
        <p className="mt-0.5 text-sm text-fg-2">
          {digest.isError ? (
            "Couldn’t load its Team digest."
          ) : d === undefined ? (
            <>
              <span className="sr-only">Loading…</span>
              <Skeleton className="h-3.5 w-48" />
            </>
          ) : (
            <>
              Team digest: {describeSchedule(d)}
              {d.nextDigestAt !== null && (
                <>
                  {" "}
                  Next: <Time at={d.nextDigestAt} timeZone={d.timeZone} />
                </>
              )}
            </>
          )}
        </p>
      </div>
      {d && <CadencePill cadence={d.cadence} />}
    </li>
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
      <NextDigest at={saved.nextDigestAt} timeZone={saved.timeZone} />
      <ErrorAlert error={save.error} />
    </form>
  );
}
