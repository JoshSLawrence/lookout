import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Lock, Plus } from "lucide-react";
import { Fragment, useState } from "react";

import {
  ApiError,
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
  setMyTeamEmail,
  setTeamExtraAddress,
  teamEmailQuery,
} from "../api/queries";
import {
  describeDigestSchedule,
  teamEmailGroupKinds,
  teamEmailGroupLabel,
  teamRoleLabel,
} from "../labels";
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
  Pill,
  Skeleton,
  Switch,
  Table,
  Time,
  cx,
  linkStyles,
  useToast,
} from "./ui";

/** The three groups of a Team's email, in the order every view shows them. */
const groups: TeamEmailGroup[] = ["digest", "routine", "attention"];

/** The Team column and the three switches, side by side once there's room. */
const rowGrid =
  "grid grid-cols-1 gap-x-3.5 gap-y-2.5 px-[18px] py-3 @min-[600px]:grid-cols-[minmax(0,1.5fr)_repeat(3,minmax(0,1fr))] @min-[600px]:items-center @min-[600px]:gap-y-2";

/**
 * The "From your Teams" card on the Notifications page: a row for each Team
 * the signed-in Account is on in the Organization, with a Switch for each
 * group of its email. Each change saves at once, sending all three, shows
 * at once, and goes back with an error if it fails. A Team owner's Needs
 * attention is locked on.
 */
export function YourTeamsEmail({ orgSlug }: { orgSlug: string }) {
  const mine = useQuery(myTeamEmailQuery(orgSlug));
  const teams = mine.data?.teams;
  const timeZone = mine.data?.timeZone ?? "UTC";
  const owned = teams?.filter((t) => t.role === "owner") ?? [];
  return (
    <Card
      region
      title="From your Teams"
      description="Team owners decide what a Team sends. You decide whether you get it. Everything is on until you turn it off, and a Team’s Team owners and Organization admins can see what you’ve turned off."
      bodyClassName="p-0!"
      footer={
        teams !== undefined && teams.length > 0 ? (
          <p className="text-[12.5px] text-fg-2">
            Changes save as you make them. Your own Subscriptions are separate: if one matches, you
            still get that email.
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
              <TeamEmailRow key={t.team.id} orgSlug={orgSlug} team={t} timeZone={timeZone} />
            ))}
          </ul>
          {owned.length > 0 && (
            <p className="flex items-start gap-2.5 border-t border-border px-[18px] py-3 text-[12.5px] text-fg-2">
              <Lock aria-hidden size={14} className="mt-0.5 shrink-0 text-fg-3" />
              <span>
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

/** Names in a sentence: "Payments", "Payments and Identity", "A, B and C". */
function listOf(names: string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`;
}

/** One change to one group, and all three as they are with it. */
interface Change {
  group: TeamEmailGroup;
  receives: TeamEmailReceives;
}

function TeamEmailRow({
  orgSlug,
  team,
  timeZone,
}: {
  orgSlug: string;
  team: MyTeamEmail;
  timeZone: string;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const teamId = team.team.id;
  const listKey = myTeamEmailQuery(orgSlug).queryKey;
  const mutationKey = ["orgs", orgSlug, "teams", teamId, "email", "me"];
  /** Puts receives in the cached list for this Team, as the page shows it. */
  const show = (receives: TeamEmailReceives) => {
    queryClient.setQueryData<MyTeamEmailList>(listKey, (old) =>
      old
        ? { ...old, teams: old.teams.map((t) => (t.team.id === teamId ? { ...t, receives } : t)) }
        : old,
    );
  };
  const save = useMutation({
    mutationKey,
    // One save at a time for each Team, in the order they were made, so
    // the last press is what's saved however the requests race.
    scope: { id: `team-email-${teamId}` },
    mutationFn: ({ receives }: Change) => setMyTeamEmail(orgSlug, teamId, receives),
    onMutate: async ({ receives }) => {
      // A load in flight would put back what was there before.
      await queryClient.cancelQueries({ queryKey: listKey });
      const before = queryClient
        .getQueryData<MyTeamEmailList>(listKey)
        ?.teams.find((t) => t.team.id === teamId)?.receives;
      show(receives);
      return { before };
    },
    onError: (_error, _change, context) => {
      if (context?.before) show(context.before);
    },
    onSuccess: (_saved, { group, receives }) => {
      toast.show({
        title: `${teamEmailGroupLabel[group]} from ${team.team.name} turned ${receives[group] ? "on" : "off"}.`,
        tone: "success",
      });
    },
    onSettled: () => {
      // Once the last change to this Team is in, load what was saved, and
      // the Team's counts and Team digest recipients, which it changes. Not
      // awaited: a slow load mustn't hold back the toast or the error.
      if (queryClient.isMutating({ mutationKey }) === 1) {
        void queryClient.invalidateQueries({ queryKey: listKey });
        void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
      }
    },
  });
  const off = groups.filter((g) => !team.receives[g]).length;
  const name = team.team.name;
  return (
    <li aria-label={name} className="border-t border-border first:border-t-0">
      <div className={rowGrid}>
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId }}
              search={{ tab: "notifications" }}
              className={cx(linkStyles, "text-[13.5px] font-semibold [overflow-wrap:anywhere]")}
            >
              {name}
            </Link>
            <Pill tone={team.role === "owner" ? "accent" : "neutral"}>
              {teamRoleLabel[team.role]}
            </Pill>
          </div>
          <p className="text-[12.5px] text-fg-2">
            Team digest: {describeDigestSchedule({ ...team.digest, timeZone })}{" "}
            {off === 0 ? "You get everything." : `${String(off)} turned off.`}
          </p>
        </div>
        {groups.map((g) => {
          const locked = team.locked.includes(g);
          return (
            <div
              key={g}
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
                checked={locked || team.receives[g]}
                locked={locked ? "Always on for Team owners" : undefined}
                onCheckedChange={(on) => {
                  save.mutate({ group: g, receives: { ...team.receives, [g]: on } });
                }}
              />
            </div>
          );
        })}
      </div>
      {save.error && (
        <div className="-mt-1 px-[18px] pb-3">
          <ErrorAlert error={save.error} />
        </div>
      )}
    </li>
  );
}

/**
 * "Who gets this Team's email", on the Team's Notifications tab, for its
 * Team members and Organization admins. A Team member sees how many get
 * each group; Team owners and Organization admins also see each member's
 * choices, read-only, since only the member can change them.
 */
export function TeamEmailCard({
  orgSlug,
  teamId,
  teamName,
  myId,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  /** The signed-in Account's id, to mark their own row. */
  myId: string | undefined;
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
          domain={e.extraAddressDomain ?? null}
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
 * email switched on for them. Each switch saves at once. Nobody else sees
 * them, which the server enforces.
 */
function ExtraAddresses({
  orgSlug,
  teamId,
  teamName,
  addresses,
  limit,
  domain,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  addresses: TeamExtraAddress[];
  limit: number;
  /** The only domain they may be in, or null while there's no Mail connection. */
  domain: string | null;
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
          domain={domain}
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
                domain={domain}
              />
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

/** What an extra address gets, or why it gets nothing, and its last email. */
function ExtraAddressStatus({
  address,
  domain,
}: {
  address: TeamExtraAddress;
  domain: string | null;
}) {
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
        {domain === null
          ? "Gets nothing until an Organization admin sets up the Mail connection."
          : `Gets nothing: extra addresses must be at ${domain}.`}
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

/** One change to one group of an extra address, and all three as they are with it. */
interface ExtraChange {
  group: TeamEmailGroup;
  receives: TeamEmailReceives;
}

function ExtraAddressRow({
  orgSlug,
  teamId,
  teamName,
  address,
  domain,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  address: TeamExtraAddress;
  domain: string | null;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const emailKey = teamEmailQuery(orgSlug, teamId).queryKey;
  const mutationKey = ["orgs", orgSlug, "teams", teamId, "email", "addresses", address.id];
  /** Puts receives in the cached list for this address, as the page shows it. */
  const show = (receives: TeamEmailReceives) => {
    queryClient.setQueryData<TeamEmail>(emailKey, (old) =>
      old?.extraAddresses
        ? {
            ...old,
            extraAddresses: old.extraAddresses.map((x) =>
              x.id === address.id ? { ...x, receives } : x,
            ),
          }
        : old,
    );
  };
  const refresh = () => {
    // The Team digest's count of recipients changes too.
    void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
  };
  const save = useMutation({
    mutationKey,
    // One save at a time for each address, in the order they were made.
    scope: { id: `team-extra-address-${address.id}` },
    mutationFn: ({ receives }: ExtraChange) =>
      setTeamExtraAddress(orgSlug, teamId, address.id, receives),
    onMutate: async ({ receives }) => {
      await queryClient.cancelQueries({ queryKey: emailKey });
      const before = queryClient
        .getQueryData<TeamEmail>(emailKey)
        ?.extraAddresses?.find((x) => x.id === address.id)?.receives;
      show(receives);
      return { before };
    },
    onError: (_error, _change, context) => {
      if (context?.before) show(context.before);
    },
    onSuccess: (_saved, { group, receives }) => {
      toast.show({
        title: `${teamEmailGroupLabel[group]} to ${address.address} turned ${receives[group] ? "on" : "off"}.`,
        tone: "success",
      });
    },
    onSettled: () => {
      if (queryClient.isMutating({ mutationKey }) === 1) refresh();
    },
  });
  const remove = useMutation({
    mutationFn: () => removeTeamExtraAddress(orgSlug, teamId, address.id),
    onSuccess: () => {
      toast.show({
        title: `Removed ${address.address}.`,
        description: `It gets nothing more from the ${teamName} Team.`,
        tone: "success",
      });
      refresh();
    },
  });
  const blocked = address.blocked !== undefined;
  const label = address.address;
  return (
    <li aria-label={label} className="border-t border-border first:border-t-0">
      <div className={extraRowGrid}>
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-[13.5px] font-semibold [overflow-wrap:break-word]">
            <AddressText address={label} />
          </span>
          <ExtraAddressStatus address={address} domain={domain} />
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
              checked={address.receives[g]}
              disabled={blocked || remove.isPending}
              onCheckedChange={(on) => {
                save.mutate({ group: g, receives: { ...address.receives, [g]: on } });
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
              remove.mutate();
            }}
          />
        </div>
      </div>
      {(save.error ?? remove.error) && (
        <div className="-mt-1 pb-3">
          <ErrorAlert error={save.error ?? remove.error} />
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
  domain,
  full,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  domain: string | null;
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
    onSuccess: (added) => {
      toast.show({
        title: `Added ${added.extraAddress.address}.`,
        description: added.noticeSent
          ? "Lookout is emailing it now, to say it was added and what it will get."
          : "Lookout told it about this Team’s email in the last day, so it isn’t emailed again.",
        tone: "success",
      });
      setOpen(false);
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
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
        <Button size="sm" icon={Plus} disabled={full || domain === null}>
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
          if (domain !== null && a.slice(a.lastIndexOf("@") + 1).toLowerCase() !== domain) {
            setProblem(
              `Use an address at ${domain}, the domain Lookout sends from, such as a distribution list there.`,
            );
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
        <Field
          label="Email address"
          help={
            domain === null
              ? undefined
              : `Must be at ${domain}, the domain of the Mail connection’s sender mailbox.`
          }
          error={fieldError}
        >
          <Input
            // Not type=email: the browser would refuse some addresses before
            // the dialog could say why, in its own words.
            inputMode="email"
            autoComplete="off"
            spellCheck={false}
            placeholder={domain === null ? "it-team@contoso.example" : `it-team@${domain}`}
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
