import { Link } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { Fragment, type ReactNode } from "react";

import type { RotationOverride, RotationValues, TeamDefaultOverride } from "../api/client";
import { describeOverride, describeTeamDefault, overrideFieldName, plural } from "../labels";
import type { PolicyCap } from "../rotationPolicy";
import { rotationValueName, valueText } from "../rotationValues";
import { bindingLinkLabel, bindingVaultName } from "../bindingNames";
import { PopoverButton } from "./AppRegistrationParts";
import { BindingName } from "./BindingName";
import { CountButton, ListDialog, type ListDialogRow } from "./ListDialog";
import { Callout, Cell, Name, cx, dataLinkStyles, moreStyles, type Column } from "./ui";

// What the Organization defaults say about the Teams, Rotation bindings and
// Entra tenants they affect, by the rule for a list in a sentence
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

/** A setting's name to start a heading with: "Rotation threshold". */
function headingOf(field: string): string {
  const name = overrideFieldName(field);
  return `${name.charAt(0).toUpperCase()}${name.slice(1)}`;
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
  const heading = rotationValueName(field);
  const name = field === "rotationThresholdDays" ? "rotation" : heading;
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
          { label: heading, kind: "num" },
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

/**
 * The warning `Callout` under the settings while a Lock is ticked that
 * clears the values Teams and Rotation bindings set of it (direction.md,
 * Forms and fields). It lists five, one a line, then "and 59 more", which
 * opens them all in a ListDialog (§5.3).
 */
export function LockClears({
  orgSlug,
  teamDefaults,
  overrides,
}: {
  orgSlug: string;
  teamDefaults: TeamDefaultOverride[];
  overrides: RotationOverride[];
}) {
  const total = teamDefaults.length + overrides.length;
  if (total === 0) return null;
  const both = teamDefaults.length > 0 && overrides.length > 0;
  const name =
    teamDefaults.length > 0
      ? "Team defaults and overrides the Lock clears"
      : "Overrides the Lock clears";
  const lines = [
    ...teamDefaults.map((t) => ({
      key: `team ${t.teamId} ${t.field}`,
      text: describeTeamDefault(t),
    })),
    ...overrides.map((o) => ({
      key: `${o.kind} ${o.id} ${o.field}`,
      text: describeOverride(o, o.days),
    })),
  ];
  return (
    <Callout
      tone="warning"
      className="mt-5"
      title={`Locking clears ${[
        teamDefaults.length > 0 ? plural(teamDefaults.length, "Team default") : "",
        overrides.length > 0 ? plural(overrides.length, "override") : "",
      ]
        .filter(Boolean)
        .join(" and ")}:`}
    >
      <ul aria-label={name} className="list-disc pl-4">
        {(total > LISTED ? lines.slice(0, LISTED) : lines).map((l) => (
          <li key={l.key}>{l.text}</li>
        ))}
      </ul>
      {total > LISTED && (
        <p>
          <LockClearsDialog
            orgSlug={orgSlug}
            title={name}
            more={total - LISTED}
            teamDefaults={teamDefaults}
            overrides={overrides}
            noun={
              both
                ? "Team default or override"
                : teamDefaults.length > 0
                  ? "Team default"
                  : "override"
            }
            plural={both ? "Team defaults and overrides" : undefined}
          />
        </p>
      )}
      <p className="mt-1">
        {teamDefaults.length > 0
          ? "Every Team and every Rotation binding then uses the Locked value. The audit log records each value, so it can be set again after unlocking."
          : "Every Rotation binding then uses the Locked value. The audit log records each override and its value, so it can be set again after unlocking."}
      </p>
    </Callout>
  );
}

/** Everything a Lock clears, from the Callout's "and 59 more". */
function LockClearsDialog({
  orgSlug,
  title,
  more,
  teamDefaults,
  overrides,
  noun,
  plural: nouns,
}: {
  orgSlug: string;
  title: string;
  more: number;
  teamDefaults: TeamDefaultOverride[];
  overrides: RotationOverride[];
  noun: string;
  plural: string | undefined;
}) {
  const fields = new Set([...teamDefaults, ...overrides].map((x) => x.field));
  const [onlyField] = fields;
  // One setting: its name heads the values. Several: a column says which.
  const severalFields = fields.size > 1 || onlyField === undefined;
  const locked = teamDefaults.filter((t) => t.locked).length;
  const head: Column[] = [
    teamDefaults.length === 0
      ? "Rotation binding"
      : overrides.length === 0
        ? "Team"
        : "Team or Rotation binding",
    ...(severalFields ? ["Setting"] : []),
    { label: severalFields ? "Value" : headingOf(onlyField), kind: "num" as const },
    ...(locked > 0 ? [{ label: "Lock", className: "max-sm:hidden" }] : []),
  ];
  const setting = (field: string) =>
    severalFields && <Cell className="whitespace-nowrap">{headingOf(field)}</Cell>;
  const rows: ListDialogRow[] = [
    ...teamDefaults.map((t): ListDialogRow => ({
      key: `team ${t.teamId} ${t.field}`,
      search: [t.team],
      cells: (
        <>
          <Cell>
            <Name anywhere className="min-w-32">
              <TeamDefaultsLink orgSlug={orgSlug} teamId={t.teamId}>
                {t.team}
              </TeamDefaultsLink>
            </Name>
            {overrides.length > 0 && <span className="block text-xs text-fg-2">Team default</span>}
            {t.locked && <LockedText className="mt-0.5 flex text-xs sm:hidden" />}
          </Cell>
          {setting(t.field)}
          <Cell num className="whitespace-nowrap">
            {plural(t.days, "day")}
          </Cell>
          {locked > 0 && <Cell className="max-sm:hidden">{t.locked && <LockedText />}</Cell>}
        </>
      ),
    })),
    ...overrides.map((o): ListDialogRow => ({
      key: `${o.kind} ${o.id} ${o.field}`,
      // The vault too, as the cell shows it above the name.
      search: [bindingVaultName(o), o.keyVaultSecretName, o.appRegistration],
      cells: (
        <>
          <Cell>
            {/* Its vault above its name, as two can share the name. */}
            <BindingName
              binding={{ ...o, keyVaultSecretName: o.keyVaultSecretName ?? "" }}
              form="stacked"
            >
              <Name anywhere className="min-w-32">
                <Link
                  to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
                  params={{ orgSlug, appRegistrationId: o.appRegistrationId, bindingId: o.id }}
                  // What's seen, then the vault above it, as two can share a name.
                  aria-label={bindingLinkLabel(
                    { ...o, keyVaultSecretName: o.keyVaultSecretName ?? "" },
                    o.keyVaultSecretName ?? `Rotation binding of ${o.appRegistration}`,
                  )}
                  className={dataLinkStyles}
                >
                  {o.keyVaultSecretName ?? `Rotation binding of ${o.appRegistration}`}
                </Link>
              </Name>
            </BindingName>
            {/* Without a Key Vault secret's name, the link says it all. */}
            {o.keyVaultSecretName && (
              <Name className="text-xs text-fg-2">Rotation binding of {o.appRegistration}</Name>
            )}
          </Cell>
          {setting(o.field)}
          <Cell num className="whitespace-nowrap">
            {plural(o.days, "day")}
          </Cell>
          {locked > 0 && <Cell className="max-sm:hidden" />}
        </>
      ),
    })),
  ];
  return (
    <ListDialog
      trigger={<CountButton>and {more} more</CountButton>}
      title={title}
      // What its search looks in.
      searchLabel={
        overrides.length === 0
          ? "Search Teams"
          : teamDefaults.length === 0
            ? "Search Key Vault secrets and app registrations"
            : "Search Teams, Key Vault secrets and app registrations"
      }
      placeholder="Name contains…"
      noun={noun}
      plural={nouns}
      qualifiers={locked > 0 ? [`${String(locked)} Locked`] : []}
      head={head}
      rows={rows}
    />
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
