import { Link } from "@tanstack/react-router";
import { useEffect, useId, useRef, type ReactNode } from "react";

import type { EntraTenant, RegisteredVault, TeamKeyVault } from "../api/client";
import { vaultHost, type SharingDraft, type VaultChoice, type VaultTeam } from "../keyVaults";
import { PopoverButton } from "./AppRegistrationParts";
import { TeamSearch } from "./TeamSearch";
import {
  Callout,
  Chip,
  Field,
  Input,
  Pill,
  Radio,
  Select,
  cx,
  dataLinkStyles,
  linkStyles,
  moreStyles,
} from "./ui";

/** A dialog's choice of the connection Lookout reaches a vault with. */
export function ConnectionField({
  orgSlug,
  tenants,
  value,
  onChange,
}: {
  orgSlug: string;
  /** Undefined while they load. */
  tenants: EntraTenant[] | undefined;
  value: string;
  onChange: (entraTenantId: string) => void;
}) {
  if (tenants?.length === 0) {
    return (
      <Callout tone="warning" title="There’s no connection to choose">
        <p>
          A vault is reached with an Entra tenant’s Entra connection. Register one under{" "}
          <Link to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} className={linkStyles}>
            Entra tenants
          </Link>{" "}
          first.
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
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      >
        <option value="" disabled>
          {tenants === undefined ? "Loading…" : "Choose a connection"}
        </option>
        {tenants && (
          <optgroup label="Entra connections">
            {tenants.map((t) => (
              <option key={t.tenantId} value={t.tenantId}>
                {t.displayName}
              </option>
            ))}
          </optgroup>
        )}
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

/** How many Teams a row names before "+N". */
const SHOWN_TEAMS = 2;

/** The Teams a Registered vault is shared with, each a link to its page. */
export function SharedWith({
  orgSlug,
  vault,
  all = false,
}: {
  orgSlug: string;
  vault: Pick<RegisteredVault, "name" | "sharing">;
  /** Name every Team, rather than two and "+N" for the rest. */
  all?: boolean;
}) {
  const { allTeams, teams } = vault.sharing;
  if (allTeams) return <Pill tone="info">All Teams</Pill>;
  if (teams.length === 0) return <span className="text-fg-3">No Team</span>;
  const shown = all ? teams : teams.slice(0, SHOWN_TEAMS);
  const rest = teams.slice(shown.length);
  const link = (t: VaultTeam) => (
    <Link
      to="/o/$orgSlug/teams/$teamId"
      params={{ orgSlug, teamId: t.id }}
      className={dataLinkStyles}
    >
      {t.name}
    </Link>
  );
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
            popoverLabel={`More Teams ${vault.name} is shared with`}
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

const vaultUriHelp =
  "The Key Vault, such as https://contoso-prod.vault.azure.net/. Lookout checks it can reach the vault and read it before saving: only a rotation proves it may write.";

/**
 * A Rotation binding's choice of vault: the Registered vaults shared with
 * its Team, or another vault by its URI. The Team never chooses a
 * connection. With no Registered vault to choose, it's only the URI.
 *
 * Choosing "Another vault…" with a pointer moves focus to its URI. Choosing
 * it with the keyboard doesn't, as the arrow keys choose while they move
 * through the radios: the URI is the next Tab stop.
 */
export function VaultPicker({
  teamName,
  vaults,
  kept,
  choice,
  onChoose,
  uri,
  onUriChange,
  error,
  uriError,
  help,
}: {
  teamName: string;
  /** The Registered vaults shared with the Team. */
  vaults: TeamKeyVault[];
  /** The one the binding is on, if it's no longer shared with the Team. */
  kept: TeamKeyVault | undefined;
  choice: VaultChoice;
  onChoose: (choice: VaultChoice) => void;
  uri: string;
  onUriChange: (uri: string) => void;
  /** What's wrong with the chosen Registered vault, or with choosing none. */
  error?: ReactNode;
  uriError?: ReactNode;
  help: string;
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
  if (vaults.length === 0 && !kept) return uriField;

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
        <span id={`${id}-label`} className="text-xs font-medium text-fg-2">
          Key Vault
        </span>
        <div
          ref={list}
          role="radiogroup"
          aria-labelledby={`${id}-label`}
          aria-describedby={cx(`${id}-help`, error !== undefined && `${id}-error`)}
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
          {kept && registered(kept, true)}
          {vaults.map((v) => registered(v, false))}
          <Radio
            className={option}
            name={id}
            label={<span className="font-medium">Another vault…</span>}
            help="Enter the URI of a vault that isn’t registered."
            checked={another}
            onChange={() => {
              onChoose({ kind: "uri" });
            }}
          />
        </div>
        <p id={`${id}-help`} className="text-xs text-fg-3">
          {help}
        </p>
        {error !== undefined && (
          <p id={`${id}-error`} className="text-xs text-danger">
            {error}
          </p>
        )}
      </div>
      {another && uriField}
    </>
  );
}
