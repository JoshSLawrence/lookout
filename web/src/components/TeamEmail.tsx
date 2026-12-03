import { type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Lock, Plus } from "lucide-react";
import { Fragment, useEffect, useEffectEvent, useRef, useState } from "react";

import {
  ApiError,
  type ExtraAddressAllowedDomains,
  type MyTeamEmail,
  type MyTeamEmailList,
  type TeamEmail,
  type TeamEmailChoice,
  type TeamEmailGroup,
  type TeamEmailReceives,
  type TeamExtraAddress,
} from "../api/client";
import {
  addTeamExtraAddress,
  myTeamEmailQuery,
  removeTeamExtraAddress,
  teamEmailQuery,
} from "../api/queries";
import {
  allowedHelp,
  blockedNote,
  domainProblem,
  noDomainsNote,
  noneAllowed,
} from "../extraAddresses";
import {
  describeDigestSchedule,
  teamEmailGroupKinds,
  teamEmailGroupLabel,
  teamRoleLabel,
} from "../labels";
import {
  extraAddressKey,
  extraAddressPartName,
  extraAddressReceivesOf,
  saveMyTeamEmail,
  teamEmailKey,
  teamEmailPartName,
  teamReceivesOf,
} from "../notificationSettings";
import { stopOutcome, type StopOutcome, type StopSearch } from "../teamEmailStop";
import {
  Button,
  Callout,
  Card,
  Cell,
  Checkbox,
  ConfirmDialog,
  DefinitionList,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Name,
  Pill,
  SAVE_TIMEOUT_MS,
  Skeleton,
  Switch,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  useToast,
  withinTime,
  type SettingsFormState,
} from "./ui";

/** The three groups of a Team's email, in the order every view shows them. */
const groups: TeamEmailGroup[] = ["digest", "routine", "attention"];

/** The Team column and the three switches, side by side once there's room. */
const rowGrid =
  "grid grid-cols-1 gap-x-3.5 gap-y-2.5 px-[18px] py-3 @min-[600px]:grid-cols-[minmax(0,1.5fr)_repeat(3,minmax(0,1fr))] @min-[600px]:items-center @min-[600px]:gap-y-2";

/**
 * The "From your Teams" card on the Notifications page: a row for each Team
 * the signed-in Account is on in the Organization, with a Switch for each
 * group of its email. The switches are settings of the page's form, saved
 * with its one Save, a request for each Team that changed. A Team owner's
 * Needs attention is locked on.
 *
 * An email footer's stop link (stopLink) highlights its Team's row and
 * asks, in a Dialog, before it turns that group off; nothing changes until
 * "Turn off" is pressed, an action, which saves that group off at once,
 * after any save of the form under way, leaving the form's changes as
 * they are. A link
 * it can't act on, for a Team the Account isn't on, a group already off or
 * a Team owner's Needs attention, says why in a Callout instead. Once read,
 * onStopLinkRead takes it out of the URL.
 */
export function YourTeamsEmail({
  orgSlug,
  form,
  stopLink,
  onStopLinkRead,
}: {
  orgSlug: string;
  /** The Notifications page's settings form, which saves the switches. */
  form: SettingsFormState;
  stopLink?: StopSearch;
  onStopLinkRead?: () => void;
}) {
  const mine = useQuery(myTeamEmailQuery(orgSlug));
  const teams = mine.data?.teams;
  const timeZone = mine.data?.timeZone ?? "UTC";
  const owned = teams?.filter((t) => t.role === "owner") ?? [];
  // The link is read once, when the Account's Teams have loaded, and what
  // it asked stays after it leaves the URL.
  const linkKey = stopLink ? JSON.stringify([stopLink.team, stopLink.stop]) : undefined;
  const [readLink, setReadLink] = useState<string>();
  const [outcome, setOutcome] = useState<StopOutcome>();
  // The Team the link named stays marked once the dialog closes, so the
  // switch it changed, or didn't, is easy to find.
  const [highlighted, setHighlighted] = useState<string>();
  if (stopLink && linkKey !== readLink && teams) {
    const read = stopOutcome(stopLink, teams);
    setReadLink(linkKey);
    setOutcome(read);
    setHighlighted(read && "team" in read ? read.team.team.id : undefined);
  }
  const linkRead = useEffectEvent(() => onStopLinkRead?.());
  useEffect(() => {
    if (readLink !== undefined) linkRead();
  }, [readLink]);
  return (
    <Card
      region
      title="From your Teams"
      description="What each of your Teams emails you, and whether you get it."
      bodyClassName="p-0!"
      footer={
        teams !== undefined && teams.length > 0 ? (
          <p className="text-[12.5px] text-fg-2">
            Your Teams’ Team owners and Organization admins can see what you turn off. Your own
            Subscriptions still reach you, and you get each email once, however many Teams and
            Subscriptions include you.
          </p>
        ) : undefined
      }
    >
      {mine.error && (
        <div className="px-[18px] pb-4">
          <ErrorAlert error={mine.error} />
        </div>
      )}
      {mine.isPending && (
        <div className="px-[18px] py-4">
          <span className="sr-only">Loading…</span>
          <Skeleton className="h-4 w-3/5" />
          <Skeleton className="mt-3 h-4 w-2/5" />
        </div>
      )}
      {outcome && outcome.kind !== "confirm" && (
        <div className="px-[18px] pb-4">
          <StopLinkNote outcome={outcome} />
        </div>
      )}
      {teams?.length === 0 && (
        <p className="px-[18px] py-4 text-sm text-fg-2">
          You aren’t on any Team here, so no Team’s email comes to you.{" "}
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
        <div className="@container">
          <div
            aria-hidden
            className={cx(
              rowGrid,
              "hidden bg-surface-2 py-2 text-xs font-medium text-fg-3 @min-[600px]:grid",
            )}
          >
            <span>Team</span>
            {groups.map((g) => (
              <span key={g}>
                {teamEmailGroupLabel[g]}
                <small className="block text-[11.5px] font-normal">{teamEmailGroupKinds[g]}</small>
              </span>
            ))}
          </div>
          <ul aria-label="Your Teams">
            {teams.map((t) => (
              <TeamEmailRow
                key={t.team.id}
                orgSlug={orgSlug}
                form={form}
                team={t}
                timeZone={timeZone}
                highlighted={t.team.id === highlighted}
                confirmStop={
                  outcome?.kind === "confirm" && outcome.team.team.id === t.team.id
                    ? outcome.group
                    : undefined
                }
                onStopClosed={() => {
                  setOutcome(undefined);
                }}
              />
            ))}
          </ul>
          {owned.length > 0 && (
            <p className="flex items-start gap-2.5 border-t border-border px-[18px] py-3 text-[12.5px] text-fg-2">
              <Lock aria-hidden size={14} className="mt-0.5 shrink-0 text-fg-3" />
              {/* A Team's name with no spaces breaks rather than widening the page. */}
              <span className="min-w-0 [overflow-wrap:anywhere]">
                <strong className="font-semibold text-fg">Always sent:</strong> Membership requests
                and Claim request decisions for {listOf(owned.map((t) => t.team.name))}, because
                you’re a Team owner there. A Team digest you send yourself with Send now always
                arrives too.
              </span>
            </p>
          )}
        </div>
      )}
    </Card>
  );
}

/** What each group is called in a sentence: "Turn off the Team digest from Payments?" */
const groupInSentence: Record<TeamEmailGroup, string> = {
  digest: "the Team digest",
  routine: "Routine updates",
  attention: "Needs attention emails",
};

/** What each group is called after "its": "You keep its Team digest". */
const groupAfterIts: Record<TeamEmailGroup, string> = {
  digest: "Team digest",
  routine: "Routine updates",
  attention: "Needs attention emails",
};

/** The emails a group holds, in the stop dialog's sentence. */
const groupEmails: Record<TeamEmailGroup, (team: string) => string> = {
  digest: (team) =>
    `the ${team} Team’s Team digest, on its schedule or sent to everyone with Send now`,
  routine: (team) => `Heads-up, Rotated, Deletion warning and Deleted emails from the ${team} Team`,
  attention: (team) =>
    `Rotation failed, Broken binding, Deleted in Entra, orphaned client secret, Expiry warning and Expired emails from the ${team} Team`,
};

/**
 * The stop dialog's paragraph: what stops, what the member keeps getting
 * from the Team, and that they can turn it back on.
 */
function stopDescription(team: MyTeamEmail, group: TeamEmailGroup): string {
  const name = team.team.name;
  const kept = groups
    .filter((g) => g !== group && (team.receives[g] || team.locked.includes(g)))
    .map((g) => groupAfterIts[g]);
  const keep =
    kept.length === 0
      ? `You’ll get nothing else from it as a Team member.`
      : `You keep its ${listOf(kept)}.`;
  return `You’ll stop getting ${groupEmails[group](name)}. ${keep} You can turn it back on here.`;
}

/**
 * Why a stop link changed nothing: it isn't one Lookout makes, the Account
 * isn't on its Team, the group is off already, or it's a Team owner's
 * Needs attention.
 */
function StopLinkNote({ outcome }: { outcome: Exclude<StopOutcome, { kind: "confirm" }> }) {
  switch (outcome.kind) {
    case "invalid":
      return (
        <Callout tone="warning" role="status" title="Lookout can’t read that link">
          <p>
            It isn’t a link Lookout’s emails use, so nothing was turned off. Use the switches below
            to choose which of your Teams’ email you get.
          </p>
        </Callout>
      );
    case "not-member":
      return (
        <Callout tone="info" role="status" title="That Team isn’t one of yours">
          <p>
            You aren’t on that Team here, so its email doesn’t come to you as a Team member, and
            nothing was turned off. If you still get it, one of your Subscriptions may match it:
            they’re below.
          </p>
        </Callout>
      );
    case "already-off":
      return (
        <Callout
          tone="info"
          role="status"
          title={`You’ve already turned off ${groupInSentence[outcome.group]} from the ${outcome.team.team.name} Team`}
        >
          <p>Nothing changed. Its switch is below, if you want them back.</p>
        </Callout>
      );
    case "locked":
      return (
        <Callout tone="info" role="status" title="Team owners always get these">
          <p>
            You’re a Team owner of the {outcome.team.team.name} Team, so its Needs attention emails
            always come to you: someone who can act on them has to see them. Nothing was turned off.
          </p>
        </Callout>
      );
  }
}

/** Names in a sentence: "Payments", "Payments and Identity", "A, B and C". */
function listOf(names: string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`;
}

function TeamEmailRow({
  orgSlug,
  form,
  team,
  timeZone,
  highlighted = false,
  confirmStop,
  onStopClosed,
}: {
  orgSlug: string;
  form: SettingsFormState;
  team: MyTeamEmail;
  timeZone: string;
  /** Whether a stop link named this Team: its row is marked, and scrolled to. */
  highlighted?: boolean;
  /** The group a stop link asks to turn off, which a Dialog confirms first. */
  confirmStop?: TeamEmailGroup;
  onStopClosed?: () => void;
}) {
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (highlighted) row.current?.scrollIntoView({ block: "center" });
  }, [highlighted]);
  const toast = useToast();
  const queryClient = useQueryClient();
  const teamId = team.team.id;
  /** What the page shows this Team gets: what's saved, with any change over it. */
  const receives = teamReceivesOf(form.values, teamId);
  const switchOf = (group: TeamEmailGroup | undefined) =>
    row.current?.querySelector<HTMLElement>(`[data-group="${group ?? ""}"] [role="switch"]`);
  const off = groups.filter((g) => !receives[g]).length;
  const name = team.team.name;
  // Why its last Save didn't save it, under it, as the bar says too.
  const failed = form.errorOf(teamEmailPartName(name));
  /**
   * Saves a stop link's group off at once, as the dialog was the question:
   * an action, not a change of the form's, whose other changes on the page
   * stay unsaved, for the bar. A save of the form under way ends first, so
   * the two don't race, and this one is built from what it saved. The
   * dialog stays open while it's sent, and says why if it fails. The
   * person came from an email, so a toast says what stopped.
   */
  const turnOff = useMutation({
    mutationFn: async (group: TeamEmailGroup) => {
      // Each wait has a save's time limit, so a hang becomes a failure the
      // dialog says, and it can be closed.
      const saving = form.afterSave();
      if (saving)
        await withinTime(
          saving.catch(() => false),
          SAVE_TIMEOUT_MS,
        );
      const list = queryClient.getQueryData<MyTeamEmailList>(myTeamEmailQuery(orgSlug).queryKey);
      const now = list ? list.teams.find((t) => t.team.id === teamId) : team;
      // The Team has left the list meanwhile, as the Account has left it:
      // there's nothing of it to turn off.
      if (!now) return null;
      return withinTime(
        saveMyTeamEmail(queryClient, orgSlug, teamId, { ...now.receives, [group]: false }),
        SAVE_TIMEOUT_MS,
      );
    },
    onSuccess: (saved, group) => {
      if (!saved) return;
      // Its counts of who gets the Team's email, as after the form's save.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
      onStopClosed?.();
      toast.show({
        title: `${teamEmailGroupLabel[group]} from the ${name} Team turned off.`,
        tone: "success",
      });
    },
  });
  /** What had focus as the stop dialog opened, such as a dialog under it. */
  const openedFrom = useRef<Element | null>(null);
  /**
   * Focus goes to the switch the dialog was about, as it closes, unless
   * another dialog is open under it, such as "Leave without saving?": the
   * switch is then behind that one, so focus goes back where it was in it.
   */
  const focusSwitch = (event: Event) => {
    const target = switchOf(confirmStop);
    const from = openedFrom.current;
    openedFrom.current = null;
    if (target?.closest("[aria-hidden=true], [inert]")) {
      if (from instanceof HTMLElement && from.isConnected) {
        event.preventDefault();
        from.focus({ preventScroll: true });
      }
      return;
    }
    if (target) {
      event.preventDefault();
      target.focus({ preventScroll: true });
    }
  };
  return (
    <li
      ref={row}
      aria-label={name}
      data-highlighted={highlighted || undefined}
      className={cx(
        "scroll-mt-16 border-t border-border first:border-t-0",
        highlighted && "bg-surface-2 shadow-[inset_3px_0_0_var(--accent)]",
      )}
    >
      {confirmStop && (
        <Dialog
          open
          onOpenChange={(open) => {
            // Not while Turn off is sent: the dialog shows how that ends.
            if (!open && !turnOff.isPending) onStopClosed?.();
          }}
          onOpenAutoFocus={() => {
            openedFrom.current = document.activeElement;
          }}
          onCloseAutoFocus={focusSwitch}
          title={`Turn off ${groupInSentence[confirmStop]} from the ${name} Team?`}
          description={stopDescription({ ...team, receives }, confirmStop)}
          footer={
            <>
              <DialogClose>
                <Button disabled={turnOff.isPending}>Keep getting them</Button>
              </DialogClose>
              <Button
                variant="primary"
                loading={turnOff.isPending}
                loadingLabel="Turning off…"
                // Focus stays on it while it's sent, and after a failure.
                keepFocus
                onClick={() => {
                  if (!turnOff.isPending) turnOff.mutate(confirmStop);
                }}
              >
                Turn off
              </Button>
            </>
          }
        >
          {/* Nothing until a try fails, so the dialog has no empty body. */}
          {turnOff.error ? <ErrorAlert error={turnOff.error} /> : undefined}
        </Dialog>
      )}
      <div className={rowGrid}>
        {/* The Team's name, two lines at most, as its page has it whole
            (direction.md, Names); under it, its role's Pill, which never
            shares the name's line, then what its digest does. */}
        <div className="flex min-w-0 flex-col gap-0.5">
          <Name>
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId }}
              search={{ tab: "notifications" }}
              className={cx(dataLinkStyles, "text-[13.5px] font-semibold")}
            >
              {name}
            </Link>
          </Name>
          <p className="text-[12.5px] text-fg-2">
            <Pill tone={team.role === "owner" ? "accent" : "neutral"} className="mr-2 align-[1px]">
              {teamRoleLabel[team.role]}
            </Pill>
            Team digest: {describeDigestSchedule({ ...team.digest, timeZone })}{" "}
            {off === 0 ? "You get everything." : `${String(off)} turned off.`}
          </p>
        </div>
        {groups.map((g) => {
          const locked = team.locked.includes(g);
          return (
            <div
              key={g}
              data-group={g}
              // On a phone, a locked switch's reason goes under its label, in
              // place of what it covers, so the switches line up.
              className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 @min-[600px]:flex [&_[data-switch-reason]]:sr-only @min-[600px]:[&_[data-switch-reason]]:not-sr-only"
            >
              <span aria-hidden className="min-w-0 text-[13px] text-fg @min-[600px]:hidden">
                {teamEmailGroupLabel[g]}
                <small className="block text-xs text-fg-3">
                  {locked ? "Always on for Team owners" : teamEmailGroupKinds[g]}
                </small>
              </span>
              <Switch
                label={`${teamEmailGroupLabel[g]} from ${name}`}
                labelHidden
                checked={locked || receives[g]}
                changed={form.isChanged(teamEmailKey(teamId, g))}
                locked={locked ? "Always on for Team owners" : undefined}
                onCheckedChange={(on) => {
                  form.set(teamEmailKey(teamId, g), on);
                }}
              />
            </div>
          );
        })}
      </div>
      {failed && (
        <div className="-mt-1 px-[18px] pb-3">
          <ErrorAlert error={failed} />
        </div>
      )}
    </li>
  );
}

/**
 * "Who gets this Team's email", on the Team's Notifications tab, for its
 * Team members and Organization admins. A Team member sees how many get
 * each group; Team owners and Organization admins also see each member's
 * choices, read-only, since only the member can change them, and the
 * Team's extra addresses, whose switches are settings of the tab's form.
 */
export function TeamEmailCard({
  orgSlug,
  teamId,
  teamName,
  myId,
  form,
  onRemoving,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  /** The signed-in Account's id, to mark their own row. */
  myId: string | undefined;
  /** The Notifications tab's settings form, which saves the extra addresses' switches. */
  form: SettingsFormState;
  /**
   * Hears an address's removal start, once it's confirmed, and end, if it
   * failed: until then, the form leaves its switches out.
   */
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const email = useQuery(teamEmailQuery(orgSlug, teamId));
  const e = email.data;
  return (
    <Card
      region
      title="Who gets this Team’s email"
      description={
        <>
          Team members get everything unless they turn it off on their own{" "}
          <Link to="/o/$orgSlug/notifications" params={{ orgSlug }} className={linkStyles}>
            Notifications page
          </Link>
          . Team owners always get Needs attention.
          {e?.extraAddresses && " Extra addresses get what a Team owner switches on."}
        </>
      }
      className="mt-4"
    >
      <ErrorAlert error={email.error} />
      {email.isPending && (
        <>
          <span className="sr-only">Loading…</span>
          <Skeleton className="h-4 w-3/5" />
          <Skeleton className="mt-3 h-4 w-2/5" />
        </>
      )}
      {e &&
        (e.choices ? (
          <MemberChoices email={e} choices={e.choices} myId={myId} />
        ) : (
          <>
            <DefinitionList
              items={groups.map((g) => ({
                term: teamEmailGroupLabel[g],
                detail: `${String(e.receiving[g])} of ${teamMembers(e.members)}`,
              }))}
            />
            <p className="mt-3 text-xs text-fg-3">
              Only Team owners and Organization admins see who turned what off.
            </p>
          </>
        ))}
      {e?.extraAddresses && (
        <ExtraAddresses
          orgSlug={orgSlug}
          teamId={teamId}
          teamName={teamName}
          addresses={e.extraAddresses}
          limit={e.extraAddressLimit ?? 20}
          allowed={e.allowedDomains ?? { anyDomain: false, domains: [] }}
          form={form}
          onRemoving={onRemoving}
        />
      )}
    </Card>
  );
}

function teamMembers(n: number): string {
  return n === 1 ? "1 Team member" : `${String(n)} Team members`;
}

const choiceColumns = ["Member", "Team role", ...groups.map((g) => teamEmailGroupLabel[g])];

/**
 * Each Team member's choices, read-only, and how many get each group. A
 * table once there's room for all five columns; under 600px of container
 * width, a block for each member, so no group hides past a scroll edge
 * that a phone doesn't show.
 */
function MemberChoices({
  email,
  choices,
  myId,
}: {
  email: TeamEmail;
  choices: NonNullable<TeamEmail["choices"]>;
  myId: string | undefined;
}) {
  const you = (c: TeamEmailChoice) =>
    c.account.id === myId && <span className="ml-1.5 text-xs text-fg-3">(you)</span>;
  return (
    <div className="@container">
      <div className="hidden @min-[600px]:block">
        <Table
          head={choiceColumns}
          label="Team members’ choices"
          foot={
            <tr>
              <Cell colSpan={2}>Receiving</Cell>
              {groups.map((g) => (
                <Cell key={g} className="tabular-nums">
                  {email.receiving[g]} of {email.members}
                </Cell>
              ))}
            </tr>
          }
        >
          {choices.map((c) => (
            <tr key={c.account.id}>
              <Cell>
                <span className="font-semibold">{c.account.displayName}</span>
                {you(c)}
              </Cell>
              <Cell className="whitespace-nowrap">{teamRoleLabel[c.role]}</Cell>
              {groups.map((g) => (
                <Cell key={g} className="whitespace-nowrap">
                  <ChoiceValue choice={c} group={g} />
                </Cell>
              ))}
            </tr>
          ))}
        </Table>
      </div>
      <div className="@min-[600px]:hidden">
        <ul
          aria-label="Team members’ choices"
          className="overflow-hidden rounded-lg border border-border bg-surface shadow-sm"
        >
          {choices.map((c) => (
            <li
              key={c.account.id}
              aria-label={c.account.displayName}
              className="border-t border-border px-3 py-2.5 first:border-t-0"
            >
              <div className="flex flex-wrap items-baseline gap-x-2">
                <span className="text-[13.5px] font-semibold [overflow-wrap:anywhere]">
                  {c.account.displayName}
                  {you(c)}
                </span>
                <span className="text-xs text-fg-3">{teamRoleLabel[c.role]}</span>
              </div>
              <dl className="mt-1.5 grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1 text-[13px]">
                {groups.map((g) => (
                  <Fragment key={g}>
                    <dt className="text-fg-2">{teamEmailGroupLabel[g]}</dt>
                    <dd className="m-0 text-right">
                      <ChoiceValue choice={c} group={g} />
                    </dd>
                  </Fragment>
                ))}
              </dl>
            </li>
          ))}
        </ul>
        <p className="mt-2 text-xs text-fg-2">
          Receiving:{" "}
          {groups
            .map(
              (g) =>
                `${teamEmailGroupLabel[g]} ${String(email.receiving[g])} of ${String(email.members)}`,
            )
            .join(" · ")}
        </p>
      </div>
    </div>
  );
}

/** One member's choice for one group: On, Off, or a Team owner's Always on. */
function ChoiceValue({ choice, group }: { choice: TeamEmailChoice; group: TeamEmailGroup }) {
  if (choice.locked.includes(group)) {
    return (
      <span className="inline-flex items-center gap-1 text-xs font-medium text-fg-3">
        <Lock aria-hidden size={13} />
        Always on
      </span>
    );
  }
  return choice.receives[group] ? (
    <span className="font-medium text-success-soft-fg">On</span>
  ) : (
    <span className="text-fg-3">Off</span>
  );
}

/**
 * The address column, the three switches and Remove, side by side once
 * there's room. The switches and Remove take the width they need, the
 * same in the header row and every address's, and the address the rest.
 */
const extraRowGrid =
  "grid grid-cols-1 gap-x-3.5 gap-y-2.5 py-3 @min-[600px]:grid-cols-[minmax(0,1fr)_repeat(3,6rem)_4.5rem] @min-[600px]:items-center @min-[600px]:gap-y-2";

/**
 * An email address that breaks, when it must, before its @ rather than
 * inside a word, and inside a part only if that part alone is too long.
 */
export function AddressText({ address }: { address: string }) {
  const at = address.lastIndexOf("@");
  if (at <= 0) return <>{address}</>;
  return (
    <>
      {address.slice(0, at)}
      <wbr />
      {address.slice(at)}
    </>
  );
}

/**
 * A Team's extra addresses, for its Team owners and Organization admins:
 * mailboxes with no Lookout Account that get the groups of the Team's
 * email switched on for them. The switches are settings of the tab's form,
 * saved with its one Save, a request for each address that changed; Add
 * and Remove happen in their dialogs, at once. Nobody else sees them,
 * which the server enforces.
 */
function ExtraAddresses({
  orgSlug,
  teamId,
  teamName,
  addresses,
  limit,
  allowed,
  form,
  onRemoving,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  addresses: TeamExtraAddress[];
  limit: number;
  /** The domains they may be in. */
  allowed: ExtraAddressAllowedDomains;
  form: SettingsFormState;
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  return (
    <section
      aria-labelledby={`extra-addresses-${teamId}`}
      className="mt-5 border-t border-border pt-4"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1 basis-64">
          <h3 id={`extra-addresses-${teamId}`} className="text-sm font-semibold text-fg">
            Extra addresses{" "}
            <span className="ml-1 text-xs font-normal text-fg-3 tabular-nums">
              {addresses.length} of {limit}
            </span>
          </h3>
          <p className="mt-0.5 text-[12.5px] text-fg-2">
            For a distribution list or shared mailbox with no Lookout Account. Only Team owners and
            Organization admins see these.
          </p>
        </div>
        <AddExtraAddress
          orgSlug={orgSlug}
          teamId={teamId}
          teamName={teamName}
          allowed={allowed}
          full={addresses.length >= limit}
        />
      </div>
      {addresses.length === 0 ? (
        <p className="mt-3 text-sm text-fg-2">
          No extra addresses. Team members get its email without one.
        </p>
      ) : (
        <div className="@container mt-2">
          <div
            aria-hidden
            className={cx(
              extraRowGrid,
              "hidden py-2 text-xs font-medium text-fg-3 @min-[600px]:grid",
            )}
          >
            <span>Address</span>
            {groups.map((g) => (
              <span key={g}>{teamEmailGroupLabel[g]}</span>
            ))}
            <span className="sr-only">Actions</span>
          </div>
          <ul aria-label="Extra addresses">
            {addresses.map((a) => (
              <ExtraAddressRow
                key={a.id}
                orgSlug={orgSlug}
                teamId={teamId}
                teamName={teamName}
                address={a}
                form={form}
                onRemoving={onRemoving}
              />
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

/** What an extra address gets, or why it gets nothing, and its last email. */
function ExtraAddressStatus({ address }: { address: TeamExtraAddress }) {
  if (address.blocked === "member") {
    return (
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px] text-fg-2">
        <Pill tone="neutral">Now a Team member</Pill>
        Their own choices apply.
      </p>
    );
  }
  if (address.blocked === "domain") {
    return (
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px] text-fg-2">
        <Pill tone="danger">Blocked: domain not allowed</Pill>
        {blockedNote}
      </p>
    );
  }
  const on = groups.filter((g) => address.receives[g]).length;
  const last = address.lastDelivery;
  return (
    <p className="text-[12.5px] text-fg-2">
      {on === 0 ? "Paused. Gets nothing." : `Gets ${String(on)} of 3.`}{" "}
      {last === null ? (
        "Not emailed yet."
      ) : last.status === "sent" ? (
        <>
          Last sent <Time at={last.at} />.
        </>
      ) : last.status === "failed" ? (
        <span className="text-danger">Last email failed.</span>
      ) : last.status === "unknown" ? (
        "Last email may not have arrived."
      ) : (
        "Sending…"
      )}
    </p>
  );
}

/**
 * Reloads the Team once an address is added or removed, for what that also
 * changes, such as the Team digest's count of recipients.
 */
function refreshAfterExtraAddress(queryClient: QueryClient, orgSlug: string, teamId: string) {
  void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
}

/**
 * The list with added in it, where the server puts it: by address, ignoring
 * case. The reload after puts it exactly where the server does.
 */
function withAdded(list: TeamExtraAddress[], added: TeamExtraAddress): TeamExtraAddress[] {
  const key = (x: TeamExtraAddress) => x.address.toLowerCase();
  const rest = list.filter((x) => x.id !== added.id);
  const at = rest.findIndex((x) => key(x).localeCompare(key(added)) > 0);
  return at === -1 ? [...rest, added] : [...rest.slice(0, at), added, ...rest.slice(at)];
}

function ExtraAddressRow({
  orgSlug,
  teamId,
  teamName,
  address,
  form,
  onRemoving,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  address: TeamExtraAddress;
  form: SettingsFormState;
  /** Hears its removal start, once it's confirmed, and end, whatever it did. */
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const emailKey = teamEmailQuery(orgSlug, teamId).queryKey;
  /** What the page shows this address gets: what's saved, with any change over it. */
  const receives = extraAddressReceivesOf(form.values, address.id);
  const remove = useMutation({
    mutationFn: () => removeTeamExtraAddress(orgSlug, teamId, address.id),
    onSuccess: async () => {
      // A load still in flight may have read it before it was removed.
      await queryClient.cancelQueries({ queryKey: emailKey });
      toast.show({
        title: `Removed ${address.address}.`,
        description: `It gets nothing more from the ${teamName} Team.`,
        tone: "success",
      });
      // Gone at once.
      queryClient.setQueryData<TeamEmail>(emailKey, (old) =>
        old?.extraAddresses
          ? { ...old, extraAddresses: old.extraAddresses.filter((x) => x.id !== address.id) }
          : old,
      );
    },
    onSettled: () => {
      // Gone from the list if it was removed; back in the form if not.
      onRemoving(address.id, false);
      refreshAfterExtraAddress(queryClient, orgSlug, teamId);
    },
  });
  const blocked = address.blocked !== undefined;
  const label = address.address;
  // Why its last Save didn't save it, under it, as the bar says too.
  const failed = form.errorOf(extraAddressPartName(label)) ?? remove.error;
  return (
    <li aria-label={label} className="border-t border-border first:border-t-0">
      <div className={extraRowGrid}>
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-[13.5px] font-semibold [overflow-wrap:break-word]">
            <AddressText address={label} />
          </span>
          <ExtraAddressStatus address={{ ...address, receives }} />
        </div>
        {groups.map((g) => (
          <div
            key={g}
            className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 @min-[600px]:flex"
          >
            <span aria-hidden className="min-w-0 text-[13px] text-fg @min-[600px]:hidden">
              {teamEmailGroupLabel[g]}
              <small className="block text-xs text-fg-3">{teamEmailGroupKinds[g]}</small>
            </span>
            <Switch
              label={`${teamEmailGroupLabel[g]} to ${label}`}
              labelHidden
              checked={receives[g]}
              changed={form.isChanged(extraAddressKey(address.id, g))}
              disabled={blocked || remove.isPending}
              onCheckedChange={(on) => {
                form.set(extraAddressKey(address.id, g), on);
              }}
            />
          </div>
        ))}
        <div className="flex @min-[600px]:justify-end">
          <ConfirmDialog
            label="Remove"
            size="xs"
            triggerVariant="ghost"
            triggerLabel={`Remove ${label}`}
            confirmLabel={`Remove ${label}`}
            description={`It stops getting the ${teamName} Team’s email at once. Lookout doesn’t email it to say so.`}
            disabled={remove.isPending}
            onConfirm={() => {
              // Out of the form at once, with any unsaved change to it, so
              // a Save while it's removed neither counts nor sends it.
              onRemoving(address.id, true);
              remove.mutate();
            }}
          />
        </div>
      </div>
      {failed && (
        <div className="-mt-1 pb-3">
          <ErrorAlert error={failed} />
        </div>
      )}
    </li>
  );
}

/** The groups a new extra address starts with: the Team digest only. */
const newAddressReceives: TeamEmailReceives = { digest: true, routine: false, attention: false };

/**
 * Add an address: a dialog for one email address and the groups it gets,
 * the Team digest only to start. The server checks everything again; the
 * dialog only catches what it can before sending.
 */
function AddExtraAddress({
  orgSlug,
  teamId,
  teamName,
  allowed,
  full,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  allowed: ExtraAddressAllowedDomains;
  /** Whether the Team has as many as it may. */
  full: boolean;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [address, setAddress] = useState("");
  const [receives, setReceives] = useState<TeamEmailReceives>(newAddressReceives);
  const [problem, setProblem] = useState<string | undefined>();
  const add = useMutation({
    mutationFn: () => addTeamExtraAddress(orgSlug, teamId, address.trim(), receives),
    onSuccess: async (added) => {
      const emailKey = teamEmailQuery(orgSlug, teamId).queryKey;
      // A load still in flight may have read the list before it was added.
      await queryClient.cancelQueries({ queryKey: emailKey });
      toast.show({
        title: `Added ${added.extraAddress.address}.`,
        description: added.noticeSent
          ? "Lookout is emailing it now, to say it was added and what it will get."
          : "Lookout told it about this Team’s email in the last day, so it isn’t emailed again.",
        tone: "success",
      });
      setOpen(false);
      // Shown at once, before the reload, with any unsaved change to the
      // others kept, as the form's changes are laid over what's saved.
      queryClient.setQueryData<TeamEmail>(emailKey, (old) =>
        old?.extraAddresses
          ? { ...old, extraAddresses: withAdded(old.extraAddresses, added.extraAddress) }
          : old,
      );
    },
    onSettled: () => {
      refreshAfterExtraAddress(queryClient, orgSlug, teamId);
    },
  });
  // Errors about the address itself go under the field; others in an alert.
  const fieldCodes = [
    "invalid_address",
    "already_listed",
    "is_organization_member",
    "domain_not_allowed",
  ];
  const fieldError =
    problem ??
    (add.error instanceof ApiError && fieldCodes.includes(add.error.code)
      ? add.error.message
      : undefined);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setAddress("");
          setReceives(newAddressReceives);
        }
        setProblem(undefined);
        add.reset();
        setOpen(o);
      }}
      trigger={
        <Button
          size="sm"
          icon={Plus}
          disabled={full || noneAllowed(allowed)}
          title={noneAllowed(allowed) ? noDomainsNote : undefined}
        >
          Add an address
        </Button>
      }
      title={`Add an address to the ${teamName} Team’s email`}
      description="For a distribution list or shared mailbox with no Lookout Account. People who sign in should join the Team instead, so they can choose for themselves."
      form={{
        label: "Add an extra address",
        onSubmit: () => {
          const a = address.trim();
          if (!/^[^\s@<>,]+@[^\s@<>,]+$/.test(a)) {
            setProblem("Enter one email address, such as it-team@contoso.example.");
            return;
          }
          const outside = domainProblem(allowed, a);
          if (outside) {
            setProblem(outside);
            return;
          }
          setProblem(undefined);
          add.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" variant="primary" loading={add.isPending} loadingLabel="Adding…">
            Add address
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <Field label="Email address" help={allowedHelp(allowed)} error={fieldError}>
          <Input
            // Not type=email: the browser would refuse some addresses before
            // the dialog could say why, in its own words.
            inputMode="email"
            autoComplete="off"
            spellCheck={false}
            placeholder={`it-team@${allowed.domains.at(0) ?? "contoso.example"}`}
            value={address}
            onChange={(e) => {
              setAddress(e.target.value);
              setProblem(undefined);
            }}
          />
        </Field>
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-xs font-medium text-fg-2">It gets</legend>
          {groups.map((g) => (
            <Checkbox
              key={g}
              label={teamEmailGroupLabel[g]}
              help={teamEmailGroupKinds[g]}
              checked={receives[g]}
              onChange={(e) => {
                setReceives({ ...receives, [g]: e.target.checked });
              }}
            />
          ))}
        </fieldset>
        <Callout tone="info">
          Lookout emails this address once now, to say it was added, what it will get and who can
          remove it.
        </Callout>
        {fieldError === undefined && <ErrorAlert error={add.error} />}
      </div>
    </Dialog>
  );
}
