import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { Fragment } from "react";

import type {
  MyTeamEmail,
  MyTeamEmailList,
  TeamEmail,
  TeamEmailChoice,
  TeamEmailGroup,
  TeamEmailReceives,
} from "../api/client";
import { myTeamEmailQuery, setMyTeamEmail, teamEmailQuery } from "../api/queries";
import {
  describeDigestSchedule,
  teamEmailGroupKinds,
  teamEmailGroupLabel,
  teamRoleLabel,
} from "../labels";
import {
  Card,
  Cell,
  DefinitionList,
  ErrorAlert,
  Pill,
  Skeleton,
  Switch,
  Table,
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
  myId,
}: {
  orgSlug: string;
  teamId: string;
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
