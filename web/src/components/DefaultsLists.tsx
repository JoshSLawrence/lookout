import { Link } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { Fragment, type ReactNode } from "react";

import type { RotationValues, TeamDefaultOverride } from "../api/client";
import { plural, rotationValueName } from "../labels";
import type { PolicyCap } from "../rotationPolicy";
import { valueText } from "../rotationValues";
import { PopoverButton } from "./AppRegistrationParts";
import { CountButton, ListDialog, type ListDialogRow } from "./ListDialog";
import { Callout, Cell, Name, cx, dataLinkStyles, moreStyles } from "./ui";

// What the Organization defaults say about the Teams and Entra tenants they
// affect, by the rule for a list in a sentence
// (direction.md, Counts that stand for a list): up to three named, more a
// count that opens the list.

/** Up to this many are named in a sentence. More are a count. */
const NAMED = 3;
/** A Callout lists up to this many, one a line, then "and 59 more". */
const LISTED = 5;
/** A list of names with nothing to compare opens in a popover, up to this many. */
const IN_A_POPOVER = 10;

/** "A", "A and B", "A, B and C", of nodes. */
function andList(items: ReactNode[]): ReactNode {
  return items.map((item, i) => (
    // They keep their order.
    <Fragment key={i}>
      {i > 0 && (i === items.length - 1 ? " and " : ", ")}
      {item}
    </Fragment>
  ));
}

/** "Locked", after a 12px lock. */
function LockedText({ className }: { className?: string }) {
  return (
    <span className={cx("inline-flex items-center gap-1 whitespace-nowrap text-fg-2", className)}>
      <Lock aria-hidden size={12} className="shrink-0" />
      Locked
    </span>
  );
}

/** A Team's name, a data link to its Defaults tab. */
function TeamDefaultsLink({
  orgSlug,
  teamId,
  children,
}: {
  orgSlug: string;
  teamId: string;
  children: ReactNode;
}) {
  return (
    <Link
      to="/o/$orgSlug/teams/$teamId"
      params={{ orgSlug, teamId }}
      search={{ tab: "defaults" }}
      className={dataLinkStyles}
    >
      {children}
    </Link>
  );
}

/**
 * Under an unlocked Organization default, the Teams that set their own
 * value of it (ui-review-at-scale.md §5.3 A). Up to three are named, as
 * links to their Defaults tabs: "2 Teams set their own: Payments Platform
 * (14 days) and Analytics (21 days, Locked)." More are a count, "64 Teams
 * set their own, 6 of them Locked.", whose "64 Teams" opens them in a
 * ListDialog, with their values beside the Organization default's. None,
 * nothing.
 */
export function TeamsSetTheirOwn({
  orgSlug,
  field,
  defaultDays,
  teams,
}: {
  orgSlug: string;
  /** The default's field, such as lifetimeDays. */
  field: keyof RotationValues;
  /** The Organization default, as saved. */
  defaultDays: number;
  /** The Teams that set their own value of it. */
  teams: Pick<TeamDefaultOverride, "teamId" | "team" | "days" | "locked">[];
}) {
  if (teams.length === 0) return null;
  if (teams.length <= NAMED) {
    return (
      <p className="text-xs text-fg-3">
        {teams.length === 1 ? "1 Team sets its own" : `${String(teams.length)} Teams set their own`}
        :{" "}
        {andList(
          teams.map((t) => (
            <>
              <TeamDefaultsLink orgSlug={orgSlug} teamId={t.teamId}>
                {t.team}
              </TeamDefaultsLink>{" "}
              ({plural(t.days, "day")}
              {t.locked && ", Locked"})
            </>
          )),
        )}
        .
      </p>
    );
  }
  const locked = teams.filter((t) => t.locked).length;
  const name = rotationValueName(field);
  return (
    <p className="text-xs text-fg-3">
      <ListDialog
        // Named for its setting too, as each setting can have its count.
        trigger={
          <CountButton aria-label={`${String(teams.length)} Teams that set their own ${name}`}>
            {teams.length} Teams
          </CountButton>
        }
        title={`Teams that set their own ${name}`}
        description={`The Organization default is ${valueText(field, defaultDays)}.`}
        searchLabel="Search Teams"
        placeholder="Team name contains…"
        noun="Team"
        qualifiers={locked > 0 ? [`${String(locked)} Locked`] : []}
        head={[
          "Team",
          { label: name, kind: "num" },
          // On a phone, the Lock goes under the Team's name.
          { label: "Lock", className: "max-sm:hidden" },
        ]}
        rows={teams.map((t): ListDialogRow => ({
          key: t.teamId,
          search: [t.team],
          cells: (
            <>
              <Cell>
                <Name anywhere className="min-w-32">
                  <TeamDefaultsLink orgSlug={orgSlug} teamId={t.teamId}>
                    {t.team}
                  </TeamDefaultsLink>
                </Name>
                {t.locked && <LockedText className="mt-0.5 flex text-xs sm:hidden" />}
              </Cell>
              <Cell num className="whitespace-nowrap">
                {valueText(field, t.days)}
              </Cell>
              <Cell className="max-sm:hidden">{t.locked && <LockedText />}</Cell>
            </>
          ),
        }))}
      />
      {` set their own${locked > 0 ? `, ${String(locked)} of them Locked` : ""}.`}
    </p>
  );
}

/** "3 Teams’", "1 Team’s". */
const teamsPossessive = (n: number) => (n === 1 ? "1 Team’s" : `${String(n)} Teams’`);

/**
 * Under the settings, while a default is Locked that wasn't (direction.md,
 * Forms and fields): the Teams' own values of it that saving clears, if there
 * are any, then what it leaves alone.
 */
export function LockCallouts({
  orgSlug,
  field,
  days,
  teams,
}: {
  orgSlug: string;
  /** The default's field, such as lifetimeDays. */
  field: keyof RotationValues;
  /** What it's Locked at. */
  days: number;
  /** The Teams that set their own value of it. */
  teams: TeamDefaultOverride[];
}) {
  const name = rotationValueName(field);
  const value = plural(days, "day");
  return (
    <>
      {teams.length > 0 && (
        <Callout
          tone="warning"
          className="mt-5"
          title={`Locking clears ${teamsPossessive(teams.length)} own ${name}:`}
        >
          <TeamValues
            orgSlug={orgSlug}
            title={`Teams whose own ${name} the Lock clears`}
            field={field}
            teams={teams}
          />
          <p className="mt-1">
            {teams.length === 1 ? "Its" : "Their"} new Rotation bindings then use {value}. The audit
            log keeps what {teams.length === 1 ? "it" : "each"} was.
          </p>
        </Callout>
      )}
      <Callout tone="info" className="mt-5">
        <strong className="font-medium">Saving changes no Rotation binding.</strong> From then on a
        new one, or one whose {name} is edited, must use {value}. One that has another {name} keeps
        it.
      </Callout>
    </>
  );
}

/**
 * Under the settings, while the longest Lifetime is lower than it was: the
 * Teams whose own Lifetime saving lowers to it, and what then doesn't fit it,
 * then what it leaves alone.
 */
export function LowerLongestCallouts({
  orgSlug,
  longest,
  teamDefaults,
}: {
  orgSlug: string;
  /** The longest Lifetime, as typed. */
  longest: number;
  /** Every value that a Team sets of its own. */
  teamDefaults: TeamDefaultOverride[];
}) {
  const teams = teamDefaults
    .filter((t) => t.field === "lifetimeDays" && t.days > longest)
    .map((t) => ({
      ...t,
      note: doesntFit(
        teamDefaults.filter((x) => x.teamId === t.teamId),
        longest,
      ),
    }));
  return (
    <>
      {teams.length > 0 && (
        <Callout
          tone="warning"
          className="mt-5"
          title={`This lowers ${teamsPossessive(teams.length)} default Lifetime to ${plural(longest, "day")}:`}
        >
          <TeamValues
            orgSlug={orgSlug}
            title={`Teams whose default Lifetime this lowers to ${plural(longest, "day")}`}
            field="lifetimeDays"
            teams={teams}
          />
          <p className="mt-1">The audit log keeps what {teams.length === 1 ? "it" : "each"} was.</p>
        </Callout>
      )}
      <Callout tone="info" className="mt-5">
        <strong className="font-medium">Saving changes no Rotation binding.</strong> One with a
        longer Lifetime keeps it, and keeps rotating.
      </Callout>
    </>
  );
}

/** What a Team sets, of own, that a Lifetime of longest has no room for, if anything. */
function doesntFit(own: TeamDefaultOverride[], longest: number): string | undefined {
  const over = (["headsUpOffsetDays", "rotationThresholdDays"] as const).flatMap((field) =>
    own
      .filter((t) => t.field === field && t.days >= longest)
      .map((t) => `${rotationValueName(field)}, ${plural(t.days, "day")},`),
  );
  if (over.length === 0) return undefined;
  const [verb, those] =
    over.length === 1 ? ["doesn’t", "that default"] : ["don’t", "those defaults"];
  return `Its ${over.join(" and ")} then ${verb} fit, so its new Rotation bindings need a number changed until a Team owner changes ${those}.`;
}

/** A Team's own value, with what else to say of it, if anything. */
type TeamValue = TeamDefaultOverride & { note?: string };

/**
 * The Teams' own values of one default, in a Callout: five, one a line, then
 * "and 59 more", which opens them all in a ListDialog (ui-review-at-scale.md
 * §5.3).
 */
function TeamValues({
  orgSlug,
  title,
  field,
  teams,
}: {
  orgSlug: string;
  title: string;
  field: keyof RotationValues;
  teams: TeamValue[];
}) {
  const locked = teams.filter((t) => t.locked).length;
  return (
    <>
      <ul aria-label={title} className="list-disc pl-4">
        {teams.slice(0, LISTED).map((t) => (
          <li key={t.teamId}>
            {t.team}: {plural(t.days, "day")}
            {t.locked && ", Locked"}
            {t.note && `. ${t.note}`}
          </li>
        ))}
      </ul>
      {teams.length > LISTED && (
        <p>
          <ListDialog
            trigger={<CountButton>and {teams.length - LISTED} more</CountButton>}
            title={title}
            searchLabel="Search Teams"
            placeholder="Team name contains…"
            noun="Team"
            qualifiers={locked > 0 ? [`${String(locked)} Locked`] : []}
            head={[
              "Team",
              { label: rotationValueName(field), kind: "num" },
              ...(locked > 0 ? [{ label: "Lock", className: "max-sm:hidden" }] : []),
            ]}
            rows={teams.map((t): ListDialogRow => ({
              key: t.teamId,
              search: [t.team],
              cells: (
                <>
                  <Cell>
                    <Name anywhere className="min-w-32">
                      <TeamDefaultsLink orgSlug={orgSlug} teamId={t.teamId}>
                        {t.team}
                      </TeamDefaultsLink>
                    </Name>
                    {t.note && <span className="block text-xs text-fg-2">{t.note}</span>}
                    {t.locked && <LockedText className="mt-0.5 flex text-xs sm:hidden" />}
                  </Cell>
                  <Cell num className="whitespace-nowrap">
                    {plural(t.days, "day")}
                  </Cell>
                  {locked > 0 && (
                    <Cell className="max-sm:hidden">{t.locked && <LockedText />}</Cell>
                  )}
                </>
              ),
            }))}
          />
        </p>
      )}
    </>
  );
}

/**
 * A passwordLifetime limit the defaults break, said once for every Entra
 * tenant whose policy sets it, then after. Up to three tenants are named in
 * the message; more are a count that opens their names: a popover up to
 * ten, a ListDialog past that.
 */
export function PolicyCapMessage({ cap, after = "" }: { cap: PolicyCap; after?: string }) {
  const text = after === "" ? cap.message : `${cap.message} ${after}`;
  const at = cap.count === undefined ? -1 : text.indexOf(cap.count);
  if (cap.count === undefined || at < 0) return text;
  const names = cap.entraTenants;
  const what = `Entra tenants whose policies limit client secrets to ${String(cap.limit)} days`;
  return (
    <>
      {text.slice(0, at)}
      {names.length <= IN_A_POPOVER ? (
        <PopoverButton
          label={`${cap.count}: ${names.join(", ")}`}
          popoverLabel={`The ${what}`}
          className={moreStyles}
          content={names.map((n, i) => (
            // Two tenants can have one name.
            <span key={i}>{n}</span>
          ))}
        >
          {cap.count}
        </PopoverButton>
      ) : (
        <ListDialog
          // Named for its limit too, as each limit can have its count.
          trigger={
            <CountButton
              aria-label={`${cap.count} whose policies limit client secrets to ${String(cap.limit)} days`}
            >
              {cap.count}
            </CountButton>
          }
          title={what.charAt(0).toUpperCase() + what.slice(1)}
          searchLabel="Search Entra tenants"
          placeholder="Entra tenant name contains…"
          noun="Entra tenant"
          head={["Entra tenant"]}
          rows={names.map((n, i) => ({
            key: String(i),
            search: [n],
            cells: (
              <Cell>
                <Name>{n}</Name>
              </Cell>
            ),
          }))}
        />
      )}
      {text.slice(at + cap.count.length)}
    </>
  );
}
