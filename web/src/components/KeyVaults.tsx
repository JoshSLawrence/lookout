import { Link } from "@tanstack/react-router";
import { useId } from "react";

import type { EntraTenant, RegisteredVault } from "../api/client";
import type { SharingDraft, VaultTeam } from "../keyVaults";
import { PopoverButton } from "./AppRegistrationParts";
import { TeamSearch } from "./TeamSearch";
import {
  Callout,
  Chip,
  Field,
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
