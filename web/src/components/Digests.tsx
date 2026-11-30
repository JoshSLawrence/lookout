import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Send } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

import type {
  DigestAudience,
  DigestCadence,
  DigestSent,
  DigestWeekday,
  OrganizationDigest,
  TeamDigest,
} from "../api/client";
import {
  meQuery,
  organizationDigestQuery,
  sendOrganizationDigest,
  sendTeamDigest,
  setTeamDigest,
  teamDigestQuery,
} from "../api/queries";
import { sameSchedule, scheduleToSave, type Schedule } from "../digests";
import { describeDigestSchedule } from "../labels";
import {
  organizationDigestKeys,
  organizationDigestOf,
  organizationDigestTimeError,
  type OrganizationDigestSettings,
} from "../notificationSettings";
import { timeZoneOptions } from "../timeZones";
import {
  Button,
  Callout,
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
  linkStyles,
  useToast,
  type SettingsFormState,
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

/**
 * The cadence, time of day and, for a weekly digest, weekday of a digest.
 * In a settings form, changed says which differ from what's saved, and
 * timeError why the time can't be saved.
 */
export function ScheduleFields({
  value,
  onChange,
  disabled,
  changed,
  timeError,
}: {
  value: Schedule;
  onChange: (s: Schedule) => void;
  disabled: boolean;
  changed?: (field: keyof Schedule) => boolean;
  timeError?: string;
}) {
  return (
    <>
      <Field label="How often" className="w-32" changed={changed?.("cadence")}>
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
        <Field label="Time of day" className="w-32" changed={changed?.("time")} error={timeError}>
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
        <Field label="Day" className="w-36" changed={changed?.("weekday")}>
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
  changed,
}: {
  label: string;
  value: string;
  onChange: (tz: string) => void;
  disabled: boolean;
  changed?: boolean;
}) {
  return (
    <Field label={label} className="w-64 max-w-full" changed={changed}>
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
 * schedule is in: what's saved. While its form differs from that, it says
 * so beside it, "Not saved yet.", in the element unsavedId names, which
 * describes a Save of its own, where it has one.
 */
export function NextDigest({
  at,
  timeZone,
  unsavedId,
}: {
  at: string | null;
  timeZone: string;
  /** While the form has changes to save, the ID of the line that says so. */
  unsavedId?: string;
}) {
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
      {unsavedId && (
        <>
          {" "}
          <span id={unsavedId} className="font-medium text-fg">
            Not saved yet.
          </span>
        </>
      )}
    </p>
  );
}

function people(n: number): string {
  return n === 1 ? "1 person" : `${String(n)} people`;
}

/**
 * How many recipients a Team digest goes to: "recipients", not "people",
 * since an extra address may be a list with many readers.
 */
function recipientsOf(n: number): string {
  return n === 1 ? "1 recipient" : `${String(n)} recipients`;
}

function extraAddressesOf(n: number): string {
  return n === 1 ? "1 extra address" : `${String(n)} extra addresses`;
}

/**
 * Send now: a button that opens a dialog that sends the digest, built now.
 * Someone who can only send it to themselves gets no choice: the dialog
 * says where it goes, and who else can send it to everyone. Someone who
 * can send it to everyone, whose count is recipients, chooses between
 * "Just me", the default, and everyone who receives it, which warns how
 * many it emails and how many more sends to everyone the hour allows. The
 * send button and the toast say the same number, counted by count.
 */
function SendDigestNow({
  digestName,
  recipients,
  audience,
  count = people,
  sendsLeft = null,
  othersSend,
  send,
  onSent,
}: {
  /** "Team digest" or "Organization digest". */
  digestName: string;
  /** How many everyone is, or null when they can only send it to themselves. */
  recipients: number | null;
  /** Who "Everyone who receives it" is, in place of a count. */
  audience?: ReactNode;
  /** Says how many it goes to: "3 people", by default. */
  count?: (n: number) => string;
  /** How many more sends to everyone this hour allows, from the server. */
  sendsLeft?: number | null;
  /** Who can send it to everyone, for someone who can't: "Organization admins". */
  othersSend: string;
  send: (to: DigestAudience) => Promise<DigestSent>;
  /** After a send, so the counts it changed are read again. */
  onSent?: () => void;
}) {
  const toast = useToast();
  const me = useQuery(meQuery);
  const address = me.data?.account.email ?? me.data?.account.upn ?? null;
  const [open, setOpen] = useState(false);
  const canChoose = recipients !== null;
  const [to, setTo] = useState<DigestAudience>("self");
  const group = useId();
  const sendNow = useMutation({
    mutationFn: send,
    onSuccess: (sent) => {
      toast.show({
        title:
          sent.to === "self"
            ? `Sent the ${digestName} to you.`
            : `Sent the ${digestName} to ${count(sent.recipients)}.`,
        description: `Compiled at ${clock.format(new Date(sent.builtAt))}. It can take a minute or two to arrive.`,
        tone: "success",
      });
      setOpen(false);
      onSent?.();
    },
  });
  const toAll = canChoose && to === "recipients";
  const noneLeft = toAll && sendsLeft === 0;
  const title = canChoose ? `Send the ${digestName} now` : `Send yourself the ${digestName}`;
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
      title={title}
      description={
        canChoose ? (
          "Lookout compiles it now: what the next digest would say if it were due now. Schedules don’t change, and the next digest still covers everything since the last."
        ) : (
          <>
            Lookout compiles it now and emails it to{" "}
            {address === null ? (
              "you"
            ) : (
              <strong className="font-semibold text-fg">{address}</strong>
            )}
            . It says what the next digest would say if it were due now. The schedule doesn’t
            change.
          </>
        )
      }
      form={{
        label: title,
        onSubmit: () => {
          if (!noneLeft) sendNow.mutate(toAll ? "recipients" : "self");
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
            disabled={noneLeft}
            loading={sendNow.isPending}
            loadingLabel="Sending…"
          >
            {toAll ? `Send to ${count(recipients)}` : "Send to me"}
          </Button>
        </>
      }
    >
      {canChoose ? (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-xs font-medium text-fg-2">Send to</legend>
          <Radio
            name={group}
            label="Just me"
            help={address ?? "Only you get it."}
            checked={to === "self"}
            onChange={() => {
              setTo("self");
            }}
          />
          <Radio
            name={group}
            label="Everyone who receives it"
            help={audience ?? (recipients === 0 ? "Nobody receives it yet." : count(recipients))}
            checked={to === "recipients"}
            disabled={recipients === 0}
            onChange={() => {
              setTo("recipients");
            }}
          />
          {toAll && (
            <Callout tone="warning">
              <p>
                This emails {count(recipients)}.{sendsLeftText(sendsLeft)}
              </p>
            </Callout>
          )}
        </fieldset>
      ) : (
        <Callout tone="info">
          <p>Only you get it. {othersSend} can also send it to everyone who receives it.</p>
        </Callout>
      )}
      <ErrorAlert error={sendNow.error} />
    </Dialog>
  );
}

/**
 * A time of day, for when a digest was compiled, with its zone, so it
 * reads against the email's "As of": 14:05 GMT. (Intl won't take
 * timeZoneName with timeStyle.)
 */
const clock = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  timeZoneName: "short",
});

/** How many more sends to everyone the hour allows, after a space. */
function sendsLeftText(left: number | null): string {
  if (left === null) return "";
  if (left === 0) return " No more sends to everyone are allowed this hour.";
  return left === 1
    ? " 1 more send to everyone is allowed this hour."
    : ` ${String(left)} more sends to everyone are allowed this hour.`;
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
      description="A summary of this Team’s app registrations, emailed to every Team member who hasn’t turned it off."
    >
      {digest.isPending && <Loading />}
      <ErrorAlert error={digest.error} />
      {digest.data && (
        <TeamDigestForm
          key={formKey(digest.data)}
          orgSlug={orgSlug}
          teamId={teamId}
          saved={digest.data}
        />
      )}
    </Card>
  );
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
  const queryClient = useQueryClient();
  const query = teamDigestQuery(orgSlug, teamId);
  const digest = useQuery(query);
  const d = digest.data;
  return (
    <Card
      region
      title="Team digest"
      pills={d && <CadencePill cadence={d.cadence} />}
      footer={
        d?.canSendToSelf ? (
          <>
            <SendDigestNow
              digestName="Team digest"
              // A Team member sends it only to themselves.
              recipients={d.canManage ? d.recipients : null}
              audience={<TeamDigestAudience digest={d} />}
              count={recipientsOf}
              sendsLeft={d.sendsToRecipientsLeft}
              othersSend="Team owners and Organization admins"
              send={(to) => sendTeamDigest(orgSlug, teamId, to)}
              onSent={() => {
                void queryClient.invalidateQueries({ queryKey: query.queryKey });
              }}
            />
            {d.canManage && (
              <Button size="xs" variant="ghost" aria-label="Edit the Team digest" onClick={onEdit}>
                Edit
              </Button>
            )}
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
            {describeDigestSchedule(d)}
            {d.cadence !== "off" &&
              (d.extraAddresses === 0
                ? " It goes to every Team member who hasn’t turned it off."
                : ` It goes to every Team member who hasn’t turned it off, and ${extraAddressesOf(d.extraAddresses)}.`)}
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

/**
 * Who a Team's Team digest goes to, for Send now: the Team members who
 * haven't turned it off, of all those Lookout can email, and the extra
 * addresses that get it, all from the Team digest's own counts, so they
 * agree with the send button.
 */
function TeamDigestAudience({ digest: d }: { digest: TeamDigest }) {
  const { members, membersReceiving: receiving, extraAddresses: extra } = d;
  if (receiving + extra === 0)
    return <>Nobody receives this digest. Send it to yourself instead.</>;
  const extras = extra === 0 ? "" : ` and ${extraAddressesOf(extra)}`;
  const off = members - receiving;
  if (receiving === 0) {
    const all = members === 1 ? "The Team’s only member" : `All ${String(members)} Team members`;
    return (
      <>
        {extraAddressesOf(extra)}.{members > 0 && ` ${all} turned the Team digest off.`}
      </>
    );
  }
  if (off <= 0) {
    return (
      <>
        {members === 1 ? "The Team’s only member" : `All ${String(members)} Team members`}
        {extras}.
      </>
    );
  }
  const who = extra === 0 ? "" : off === 1 ? " member" : " members";
  return (
    <>
      {receiving} of the {members} Team members{extras}. {off}
      {who} turned the Team digest off.
    </>
  );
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
  const unsavedId = useId();
  const save = useMutation({
    mutationFn: (s: Schedule) => setTeamDigest(orgSlug, teamId, s),
    onSuccess: (d) => {
      queryClient.setQueryData(teamDigestQuery(orgSlug, teamId).queryKey, d);
    },
  });
  const toSave = scheduleToSave(draft, saved);
  const unsaved = !sameSchedule(toSave, saved);
  return (
    <form
      aria-label="Team digest"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(toSave);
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
        {/* Secondary: the Team page's one primary is Add a member. */}
        {saved.canManage && (
          <Button
            type="submit"
            disabled={!unsaved}
            aria-describedby={unsaved ? unsavedId : undefined}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            Save
          </Button>
        )}
      </div>
      <NextDigest
        at={saved.nextDigestAt}
        timeZone={saved.timeZone}
        unsavedId={unsaved ? unsavedId : undefined}
      />
      <ErrorAlert error={save.error} />
    </form>
  );
}

/**
 * The signed-in member's own Organization digest of one Organization, on
 * its Notifications page: its schedule, which they opt in to and change
 * here, saved with the page's one Save (form), and Send now.
 */
export function OrganizationDigestCard({
  orgSlug,
  orgName,
  form,
}: {
  orgSlug: string;
  /** The Organization's name, once it has loaded. */
  orgName: string | undefined;
  /** The Notifications page's settings form, which saves the digest's settings. */
  form: SettingsFormState;
}) {
  const queryClient = useQueryClient();
  const query = organizationDigestQuery(orgSlug);
  const digest = useQuery(query);
  const d = digest.data;
  return (
    <Card
      region
      title="Organization digest"
      pills={d && <CadencePill cadence={d.cadence} />}
      description={`A summary email of all of ${orgName ?? "this Organization"}, sent only to you.`}
      footer={
        d && (
          <SendDigestNow
            digestName="Organization digest"
            // Only Organization admins get the count, and send it to
            // everyone; a member sends it only to themselves.
            recipients={d.recipients}
            audience={
              d.recipients !== null && (
                <OrganizationDigestAudience
                  members={d.recipients - (d.extraAddresses ?? 0)}
                  extra={d.extraAddresses ?? 0}
                />
              )
            }
            // Extra addresses may be lists, so they're recipients, not people.
            count={d.extraAddresses ? recipientsOf : people}
            sendsLeft={d.sendsToRecipientsLeft}
            othersSend="Organization admins"
            send={(to) => sendOrganizationDigest(orgSlug, to)}
            onSent={() => {
              void queryClient.invalidateQueries({ queryKey: query.queryKey });
            }}
          />
        )
      }
    >
      {digest.isPending && <Loading />}
      <ErrorAlert error={digest.error} />
      {d && <OrganizationDigestFields saved={d} form={form} />}
      {d?.extraAddresses ? (
        // Only Organization admins get the count, and see this.
        <p className="mt-3 text-sm text-fg-2">
          The Organization digest also goes to {extraAddressesOf(d.extraAddresses)}.{" "}
          <Link to="/o/$orgSlug/email/extra-addresses" params={{ orgSlug }} className={linkStyles}>
            Manage
          </Link>
        </p>
      ) : null}
    </Card>
  );
}

/**
 * A Team digest's saved settings, as its form's key: the form starts again
 * from them when they change, but not when only a count does, such as
 * after a send. (The Organization digest's settings are the Notifications
 * page's form's, which lays its changes over what's saved instead.)
 */
function formKey(d: TeamDigest): string {
  return JSON.stringify({ ...d, sendsToRecipientsLeft: null });
}

/**
 * Who the Organization digest goes to, for an Organization admin's Send
 * now: the members who turned it on, each their own, and its extra
 * addresses, from the digest's own counts, so they agree with the send
 * button.
 */
function OrganizationDigestAudience({ members, extra }: { members: number; extra: number }) {
  if (members + extra === 0) return <>Nobody receives it yet.</>;
  const who =
    members === 0
      ? ""
      : members === 1
        ? "The member who turned it on"
        : `The ${String(members)} members who turned it on`;
  const addresses = extra === 0 ? "" : extraAddressesOf(extra);
  const all =
    who === ""
      ? addresses.charAt(0).toUpperCase() + addresses.slice(1)
      : addresses === ""
        ? who
        : `${who}, and ${addresses}`;
  return (
    <>
      {all}.{members > 0 && " Each member gets their own, for their own period."}
    </>
  );
}

/** How often a digest goes out, as a Pill: green while it's on. */
export function CadencePill({ cadence }: { cadence: DigestCadence }) {
  return (
    <Pill tone={cadence === "off" ? "neutral" : "success"} dot={cadence !== "off"}>
      {cadences.find(([v]) => v === cadence)?.[1]}
    </Pill>
  );
}

/**
 * The Organization digest's settings, in the Notifications page's form. A
 * field its cadence hides goes back to what's saved, so a change is always
 * one that shows, and the time zone shows unless it's off.
 */
function OrganizationDigestFields({
  saved,
  form,
}: {
  saved: OrganizationDigest;
  form: SettingsFormState;
}) {
  const k = organizationDigestKeys;
  const shown = organizationDigestOf(form.values);
  const unsavedId = useId();
  const unsaved = Object.values(k).some((key) => form.isChanged(key));
  const show = (next: OrganizationDigestSettings) => {
    const toSave = scheduleToSave(next, saved);
    form.set(k.cadence, toSave.cadence);
    form.set(k.time, toSave.time);
    form.set(k.weekday, toSave.weekday);
    form.set(k.timeZone, next.cadence === "off" ? saved.timeZone : next.timeZone);
  };
  return (
    <>
      <div className="flex flex-wrap items-end gap-3">
        <ScheduleFields
          value={shown}
          onChange={(s) => {
            show({ ...shown, ...s });
          }}
          disabled={false}
          changed={(field) => form.isChanged(k[field])}
          timeError={organizationDigestTimeError(form.values)}
        />
        {shown.cadence !== "off" && (
          <TimeZoneSelect
            label="Time zone"
            value={shown.timeZone}
            onChange={(timeZone) => {
              show({ ...shown, timeZone });
            }}
            disabled={false}
            changed={form.isChanged(k.timeZone)}
          />
        )}
      </div>
      <NextDigest
        at={saved.nextDigestAt}
        timeZone={saved.timeZone}
        unsavedId={unsaved ? unsavedId : undefined}
      />
      <ErrorAlert error={form.errorOf("Organization digest")} />
    </>
  );
}
