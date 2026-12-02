import { Link } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { useEffect, useId, useRef, type ReactNode } from "react";

import type { RegisteredVault, TeamKeyVault, VaultConnectionRef } from "../api/client";
import {
  connectionKey,
  connectionKindLabel,
  vaultHost,
  withKept,
  type ConnectionOption,
  type SharingDraft,
  type VaultChoice,
  type VaultTeam,
} from "../keyVaults";
import { plural } from "../labels";
import { PopoverButton } from "./AppRegistrationParts";
import { TeamSearch } from "./TeamSearch";
import {
  Callout,
  Chip,
  EmptyState,
  Field,
  Input,
  Name,
  Pill,
  Radio,
  Select,
  cx,
  dataLinkStyles,
  linkStyles,
  moreStyles,
} from "./ui";

/**
 * A connection's name, a link to its page: an Entra connection's Entra
 * tenant's page, which is its, or the Key Vault connection's page.
 */
export function ConnectionLink({
  orgSlug,
  connection: c,
  className = dataLinkStyles,
}: {
  orgSlug: string;
  connection: ConnectionOption;
  className?: string;
}) {
  return c.kind === "entra" ? (
    <Link
      to="/o/$orgSlug/entra-tenants/$tenantId"
      params={{ orgSlug, tenantId: c.id }}
      className={className}
    >
      {c.name}
    </Link>
  ) : (
    <Link
      to="/o/$orgSlug/key-vaults/connections/$connectionId"
      params={{ orgSlug, connectionId: c.id }}
      className={className}
    >
      {c.name}
    </Link>
  );
}

/** A Select's options for some connections, grouped by kind, each by its connectionKey. */
export function ConnectionOptions({ options }: { options: ConnectionOption[] }) {
  return (["key_vault", "entra"] as const).map((kind) => {
    const list = options.filter((c) => c.kind === kind);
    return (
      list.length > 0 && (
        <optgroup key={kind} label={`${connectionKindLabel[kind]}s`}>
          {list.map((c) => (
            <option key={c.id} value={connectionKey(c)}>
              {c.name}
            </option>
          ))}
        </optgroup>
      )
    );
  });
}

/** A dialog's choice of the connection Lookout reaches a vault with. */
export function ConnectionField({
  orgSlug,
  options,
  kept = null,
  value,
  onChange,
}: {
  orgSlug: string;
  /** Undefined while they load. */
  options: ConnectionOption[] | undefined;
  /** The one it has, listed even if it isn't among them. */
  kept?: ConnectionOption | null;
  value: VaultConnectionRef | null;
  onChange: (connection: ConnectionOption) => void;
}) {
  const list = withKept(options, kept);
  if (options !== undefined && list.length === 0) {
    return (
      <Callout tone="warning" title="There’s no connection to choose">
        <p>
          A vault is reached with a Key Vault connection or an Entra tenant’s Entra connection. Add
          one under{" "}
          <Link to="/o/$orgSlug/key-vaults/connections" params={{ orgSlug }} className={linkStyles}>
            Connections
          </Link>
          , or register an Entra tenant under{" "}
          <Link to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} className={linkStyles}>
            Entra tenants
          </Link>
          , first.
        </p>
      </Callout>
    );
  }
  return (
    <Field
      label="Connection"
      help="It needs Key Vault Secrets Officer on this vault only. Every Rotation binding on the vault uses it, whichever Entra tenant its app registration is in."
    >
      <Select
        required
        value={value ? connectionKey(value) : ""}
        onChange={(e) => {
          const chosen = list.find((c) => connectionKey(c) === e.target.value);
          if (chosen) onChange(chosen);
        }}
      >
        <option value="" disabled>
          {options === undefined ? "Loading…" : "Choose a connection"}
        </option>
        <ConnectionOptions options={list} />
      </Select>
    </Field>
  );
}

/** A dialog's choice of who a Registered vault is shared with. */
export function SharingFields({
  orgSlug,
  value,
  onChange,
}: {
  orgSlug: string;
  value: SharingDraft;
  onChange: (value: SharingDraft) => void;
}) {
  const group = useId();
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-2 text-xs font-medium text-fg-2">Shared with</legend>
      <Radio
        name={group}
        label="All Teams"
        help="Every Team, and Teams created later."
        checked={value.allTeams}
        onChange={() => {
          onChange({ ...value, allTeams: true });
        }}
      />
      <Radio
        name={group}
        label="Selected Teams"
        help="Only their app registrations may be bound to this vault."
        checked={!value.allTeams}
        onChange={() => {
          onChange({ ...value, allTeams: false });
        }}
      />
      {!value.allTeams && (
        <div className="flex flex-col gap-2 pl-6">
          <TeamSearch
            orgSlug={orgSlug}
            label="Add a Team"
            exclude={new Set(value.teams.map((t) => t.id))}
            clearOnPick
            onChange={(t) => {
              onChange({ ...value, teams: [...value.teams, t] });
            }}
          />
          {value.teams.length > 0 ? (
            <ul aria-label="Teams this vault is shared with" className="flex flex-wrap gap-1.5">
              {value.teams.map((t) => (
                <li key={t.id} className="max-w-full">
                  <Chip
                    removeLabel={`Remove ${t.name}`}
                    onRemove={() => {
                      onChange({ ...value, teams: value.teams.filter((o) => o.id !== t.id) });
                    }}
                  >
                    {t.name}
                  </Chip>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-xs text-fg-3">No Teams yet. You can add them later.</p>
          )}
        </div>
      )}
    </fieldset>
  );
}

/** How many Teams, or other objects, a row names before "+N". */
const SHOWN = 2;

/**
 * The names of some objects, each a link, as a row has room for them: two,
 * and "+N" for the rest.
 */
export function LinkedNames<T extends { id: string; name: string }>({
  items,
  moreLabel,
  all = false,
  link,
}: {
  items: T[];
  /** The accessible name of what "+N" shows. */
  moreLabel: string;
  /** Name every one. */
  all?: boolean;
  link: (item: T) => ReactNode;
}) {
  const shown = all ? items : items.slice(0, SHOWN);
  const rest = items.slice(shown.length);
  return (
    <>
      {shown.map((t, i) => (
        <span key={t.id}>
          {i > 0 && ", "}
          {link(t)}
        </span>
      ))}
      {rest.length > 0 && (
        <>
          {" "}
          <PopoverButton
            label={`+${String(rest.length)} more: ${rest.map((t) => t.name).join(", ")}`}
            popoverLabel={moreLabel}
            className={cx("text-fg-2 hover:text-fg", moreStyles)}
            content={rest.map((t) => (
              <span key={t.id}>{link(t)}</span>
            ))}
          >
            +{rest.length}
          </PopoverButton>
        </>
      )}
    </>
  );
}

/** A Team's name, a link to its page. */
export function TeamLink({ orgSlug, team }: { orgSlug: string; team: VaultTeam }) {
  return (
    <Link
      to="/o/$orgSlug/teams/$teamId"
      params={{ orgSlug, teamId: team.id }}
      className={dataLinkStyles}
    >
      {team.name}
    </Link>
  );
}

/**
 * The Teams a Registered vault is shared with, each a link to its page. In a
 * table cell, one Team on one line, cut if it's long, then "and 10 more
 * Teams", which shows the rest in a popover (direction.md §3, Counts that
 * stand for a list). That cell needs a min-w-* of its own: the Team's name
 * has no width of its own in the table (contain-inline-size), so without one
 * the column squeezes it to "…". all names every Team, as the vault's own
 * page does, and needs no min-w-*. compact is for a 12px line of a row
 * that's a block, on a phone: "All Teams" or "No Team" in words, or "1 Team"
 * or "11 Teams", which shows them, so the line never wraps for a long name.
 */
export function SharedWith({
  orgSlug,
  vault,
  all = false,
  compact = false,
}: {
  orgSlug: string;
  vault: Pick<RegisteredVault, "name" | "sharing">;
  /** Name every Team, rather than one and "and 10 more Teams". */
  all?: boolean;
  compact?: boolean;
}) {
  const { allTeams, teams } = vault.sharing;
  if (allTeams) return compact ? "All Teams" : <Pill tone="info">All Teams</Pill>;
  if (teams.length === 0) return <span className={cx(!compact && "text-fg-3")}>No Team</span>;
  const link = (t: VaultTeam) => <TeamLink orgSlug={orgSlug} team={t} />;
  if (all) {
    return (
      <LinkedNames
        items={teams}
        all
        moreLabel={`More Teams ${vault.name} is shared with`}
        link={link}
      />
    );
  }
  const [first, ...rest] = teams;
  if (compact) {
    return (
      <PopoverButton
        label={`${plural(teams.length, "Team")}: ${teams.map((t) => t.name).join(", ")}`}
        popoverLabel={`Teams ${vault.name} is shared with`}
        className={cx("text-fg-2 hover:text-fg", moreStyles)}
        content={teams.map((t) => (
          <span key={t.id}>{link(t)}</span>
        ))}
      >
        {plural(teams.length, "Team")}
      </PopoverButton>
    );
  }
  if (!first) return null;
  return (
    <>
      {/* Its column is as wide as its own min-w-*, not the Team's name,
          which is cut to fit it: the vault's name has the room. */}
      <Name lines={1} className="contain-inline-size">
        {link(first)}
      </Name>
      {rest.length > 0 && (
        <PopoverButton
          label={`and ${plural(rest.length, "more Team")}: ${rest.map((t) => t.name).join(", ")}`}
          popoverLabel={`More Teams ${vault.name} is shared with`}
          className={cx("block text-left text-fg-2 hover:text-fg", moreStyles)}
          content={rest.map((t) => (
            <span key={t.id}>{link(t)}</span>
          ))}
        >
          and {plural(rest.length, "more Team")}
        </PopoverButton>
      )}
    </>
  );
}

const vaultUriHelp =
  "The Key Vault, such as https://contoso-prod.vault.azure.net/. Lookout checks it can reach the vault and read it before saving: only a rotation proves it may write.";

/**
 * What a new Rotation binding's dialog shows in place of a choice of vault,
 * when its Team has none: none shared with it, where the Organization allows
 * only Registered vaults. It names none the Team can't see.
 */
export function NoVaultShared({
  orgSlug,
  orgName,
  teamName,
  isAdmin,
}: {
  orgSlug: string;
  orgName: string;
  teamName: string;
  isAdmin: boolean;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-xs font-medium text-fg-2">Key Vault</span>
      <EmptyState icon={KeyRound} title={`No Key Vault is shared with ${teamName}`}>
        {orgName} only allows new Rotation bindings to Registered vaults.{" "}
        {isAdmin ? (
          <>
            Register a vault, or share one with {teamName}, under{" "}
            <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
              Key Vaults
            </Link>
            .
          </>
        ) : (
          `Ask an Organization admin to register your vault, or to share one with ${teamName}.`
        )}
      </EmptyState>
    </div>
  );
}

/**
 * A Rotation binding's choice of vault: the Registered vaults shared with
 * its Team, or another vault by its URI, where those are allowed. The Team
 * never chooses a connection. With no Registered vault to choose, it's only
 * the URI.
 *
 * Where only Registered vaults are allowed, there's no URI to enter, and a
 * binding on an unregistered vault may keep it.
 *
 * Choosing "Another vault…" with a pointer moves focus to its URI. Choosing
 * it with the keyboard doesn't, as the arrow keys choose while they move
 * through the radios: the URI is the next Tab stop.
 */
export function VaultPicker({
  teamName,
  vaults,
  kept,
  anotherAllowed = true,
  keptUri,
  choice,
  onChoose,
  uri,
  onUriChange,
  error,
  uriError,
  help,
  none,
  badges = {},
  anotherBadge,
  labelledBy,
  describedBy,
  id: groupId,
}: {
  teamName: string;
  /** The Registered vaults shared with the Team. */
  vaults: TeamKeyVault[];
  /** The one the binding is on, if it's no longer shared with the Team. */
  kept: TeamKeyVault | undefined;
  /** Whether another vault, by its URI, may be chosen. */
  anotherAllowed?: boolean;
  /** The URI of the unregistered vault the binding is on, if it may only be kept. */
  keptUri?: string;
  choice: VaultChoice;
  onChoose: (choice: VaultChoice) => void;
  uri: string;
  onUriChange: (uri: string) => void;
  /** What's wrong with the chosen Registered vault, or with choosing none. */
  error?: ReactNode;
  uriError?: ReactNode;
  help: string;
  /** A first row that chooses no vault, the choice null, such as a Team's "No default". */
  none?: { label: string; help: string };
  /** A neutral Pill for a Registered vault's row, by its ID, such as "Team default". */
  badges?: Record<string, string>;
  /** A neutral Pill for "Another vault…", such as "Team default" for the URI typed. */
  anotherBadge?: string;
  /**
   * Inside a Setting, which labels and describes it and shows its errors:
   * the IDs of its label and description, and no label, help or error of
   * its own.
   */
  labelledBy?: string;
  describedBy?: string;
  /**
   * The ID of the list of vaults, inside a Setting, so a settings form's
   * save bar can link to it and give it focus when it can't be saved.
   */
  id?: string;
}) {
  const id = useId();
  const uriInput = useRef<HTMLInputElement>(null);
  const byPointer = useRef(false);
  const another = choice?.kind === "uri";
  useEffect(() => {
    if (another && byPointer.current) uriInput.current?.focus();
    byPointer.current = false;
  }, [another]);

  // A long list scrolls, and starts with what's chosen in view. Only the list
  // scrolls: scrollIntoView would scroll the page, or the dialog, too. It goes
  // by layout, not by what's drawn, which the dialog's opening animation scales.
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const view = list.current;
    const row = view?.querySelector("input:checked")?.parentElement;
    if (!view || !row) return;
    const bottom = row.offsetTop + row.offsetHeight;
    if (bottom > view.scrollTop + view.clientHeight) view.scrollTop = bottom - view.clientHeight;
  }, []);

  const uriField = (
    <Field label="Vault URI" error={uriError} help={vaultUriHelp}>
      <Input
        ref={uriInput}
        value={uri}
        onChange={(ev) => {
          onUriChange(ev.target.value);
        }}
      />
    </Field>
  );
  if (vaults.length === 0 && !kept && anotherAllowed && !none) return uriField;
  const atKeptUri = vaults.find((v) => v.vaultUri === keptUri);

  // --fg-3 has too little contrast on the chosen row's --accent-soft.
  const option =
    "px-2.5 py-2 not-first:border-t not-first:border-border has-checked:bg-accent-soft has-checked:[&_p]:text-fg-2";
  const registered = (v: TeamKeyVault, notShared: boolean) => (
    <Radio
      key={v.id}
      className={option}
      name={id}
      label={
        <span className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium [overflow-wrap:anywhere]">{v.name}</span>{" "}
          {badges[v.id] && (
            <>
              <Pill tone="neutral">{badges[v.id]}</Pill>{" "}
            </>
          )}
          {v.allTeams && <Pill tone="info">All Teams</Pill>}
          {notShared && <span className="text-fg-2">no longer shared with {teamName}</span>}
        </span>
      }
      help={
        <>
          <span className="font-mono [overflow-wrap:anywhere]">{vaultHost(v.vaultUri)}</span>
          {notShared && (
            <span className="block">
              This Rotation binding can stay here. Giving it another Key Vault secret name moves it,
              which needs a vault shared with {teamName}.
            </span>
          )}
        </>
      }
      checked={choice?.kind === "registered" && choice.id === v.id}
      onChange={() => {
        onChoose({ kind: "registered", id: v.id });
      }}
    />
  );
  return (
    <>
      <div className="flex min-w-0 flex-col gap-1">
        {!labelledBy && (
          <span id={`${id}-label`} className="text-xs font-medium text-fg-2">
            Key Vault
          </span>
        )}
        <div
          ref={list}
          id={groupId}
          tabIndex={groupId === undefined ? undefined : -1}
          role="radiogroup"
          aria-labelledby={labelledBy ?? `${id}-label`}
          aria-describedby={describedBy ?? cx(`${id}-help`, error !== undefined && `${id}-error`)}
          aria-invalid={error !== undefined ? true : undefined}
          className={cx(
            // Its rows' offsetTop is from here.
            "relative max-h-72 overflow-y-auto rounded-sm border bg-surface",
            error === undefined ? "border-border-strong" : "border-danger",
          )}
          onPointerDown={() => {
            byPointer.current = true;
          }}
          onKeyDown={(ev) => {
            byPointer.current = false;
            // Enter would save the binding with what's chosen so far.
            if (ev.key === "Enter") ev.preventDefault();
          }}
        >
          {none && (
            <Radio
              className={option}
              name={id}
              label={<span className="font-medium">{none.label}</span>}
              help={none.help}
              checked={choice === null}
              onChange={() => {
                onChoose(null);
              }}
            />
          )}
          {kept && registered(kept, true)}
          {keptUri !== undefined && (
            <Radio
              className={option}
              name={id}
              label={
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono [overflow-wrap:anywhere]">{vaultHost(keptUri)}</span>{" "}
                  <Pill tone="outline">Unregistered vault</Pill>
                </span>
              }
              help={
                atKeptUri
                  ? `This Rotation binding can stay here as it is. Giving it another Key Vault secret name moves it to the Registered vault ${atKeptUri.name}.`
                  : `This Rotation binding can stay here. Giving it another Key Vault secret name moves it, which needs a vault shared with ${teamName}.`
              }
              checked={another}
              onChange={() => {
                onChoose({ kind: "uri" });
              }}
            />
          )}
          {vaults.map((v) => registered(v, false))}
          {anotherAllowed && (
            <Radio
              className={option}
              name={id}
              label={
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className="font-medium">Another vault…</span>{" "}
                  {anotherBadge && <Pill tone="neutral">{anotherBadge}</Pill>}
                </span>
              }
              help="Enter the URI of a vault that isn’t registered."
              checked={another}
              onChange={() => {
                onChoose({ kind: "uri" });
              }}
            />
          )}
        </div>
        {!labelledBy && (
          <p id={`${id}-help`} className="text-xs text-fg-3">
            {help}
          </p>
        )}
        {!labelledBy && error !== undefined && (
          <p id={`${id}-error`} className="text-xs text-danger">
            {error}
          </p>
        )}
      </div>
      {another && anotherAllowed && uriField}
    </>
  );
}
