import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Fragment, useEffect, useState, type ReactNode } from "react";

import type { AppRegistration, AppRegistrationFilters, EntraTenant } from "../../api/client";
import { appRegistrationsQuery, entraTenantsQuery, teamsQuery } from "../../api/queries";
import { AppRegistrationBadges, Credentials } from "../../components/AppRegistrationParts";
import { SelfRotationSummary } from "../../components/SelfRotation";
import { ClaimActions } from "../../components/Claims";
import {
  Button,
  Cell,
  ErrorAlert,
  Loading,
  Table,
  inputStyles,
  pageWidth,
} from "../../components/ui";
import { connectionKind, describeExpiry, expiresWithin, writeAccessLabel } from "../../labels";
import { draftFromMasterList } from "../../subscriptions";
import { isFiltered, validateMasterListSearch, type MasterListSearch } from "./masterListSearch";
import { useOrgSlug } from "./useOrgSlug";

/** How long the name filter waits for typing to pause. */
const NAME_DEBOUNCE_MS = 300;

/**
 * The master list: every app registration in the Organization's Entra
 * tenants. Its filters and sort live in the URL, so a filtered list can be
 * shared; the API filters, sorts and pages it.
 */
export function AppRegistrationsPage() {
  const orgSlug = useOrgSlug();
  const search = validateMasterListSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const setSearch = (next: MasterListSearch) => {
    void navigate({
      to: "/o/$orgSlug/app-registrations",
      params: { orgSlug },
      search: validateMasterListSearch(next as Record<string, unknown>),
      replace: true,
    });
  };

  const tenants = useQuery(entraTenantsQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <h2 className="text-lg font-semibold text-stone-900">App registrations</h2>
      <p className="mt-1 text-sm text-stone-600">
        Every app registration in this Organization’s Entra tenants, as Lookout last synced them.
        Expand one to see its client secrets and certificates, or open it for its Entra owners and
        Notes.
      </p>

      <Filters
        orgSlug={orgSlug}
        search={search}
        tenants={tenants.data ?? []}
        onChange={setSearch}
      />

      <AppRegistrationList orgSlug={orgSlug} filters={search} filtered={isFiltered(search)} />
    </main>
  );
}

/**
 * A page at a time of the master list, filtered: the master list itself,
 * and a Team's view of the app registrations it claims.
 */
export function AppRegistrationList({
  orgSlug,
  filters,
  filtered,
}: {
  orgSlug: string;
  filters: AppRegistrationFilters;
  /** Whether to say the count is of those matching filters. */
  filtered: boolean;
}) {
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const list = useInfiniteQuery(appRegistrationsQuery(orgSlug, filters));
  const tenantsById = new Map((tenants.data ?? []).map((t) => [t.tenantId, t]));
  const apps = list.data?.pages.flatMap((p) => p.appRegistrations) ?? [];
  const total = list.data?.pages[0]?.total;
  return (
    <>
      <ErrorAlert error={list.error} />
      {list.isPending && <Loading />}
      {total !== undefined && (
        <p role="status" className="mt-4 text-sm text-stone-600">
          {total === 1 ? "1 app registration" : `${String(total)} app registrations`}
          {filtered ? (total === 1 ? " matches" : " match") + " these filters." : "."}
        </p>
      )}
      {list.data && apps.length > 0 && (
        <div className="mt-2">
          <Table
            head={[
              "",
              "Name",
              "Entra tenant",
              "Team",
              "Client secrets",
              "Next expiry",
              "Write access",
              "",
            ]}
          >
            {apps.map((a) => (
              <Row key={a.id} orgSlug={orgSlug} app={a} tenant={tenantsById.get(a.entraTenantId)} />
            ))}
          </Table>
        </div>
      )}
      {list.hasNextPage && (
        <Button
          className="mt-4"
          disabled={list.isFetchingNextPage}
          onClick={() => {
            void list.fetchNextPage();
          }}
        >
          {list.isFetchingNextPage ? "Loading…" : "Show more"}
        </Button>
      )}
    </>
  );
}

type YesNo = "any" | "yes" | "no";

function toYesNo(v: boolean | undefined): YesNo {
  return v === undefined ? "any" : v ? "yes" : "no";
}

function fromYesNo(v: string): boolean | undefined {
  return v === "yes" ? true : v === "no" ? false : undefined;
}

function Filter({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
      {label}
      {children}
    </label>
  );
}

function YesNoFilter({
  label,
  value,
  yes,
  no,
  onChange,
}: {
  label: string;
  value: boolean | undefined;
  yes: string;
  no: string;
  onChange: (v: boolean | undefined) => void;
}) {
  return (
    <Filter label={label}>
      <select
        value={toYesNo(value)}
        onChange={(e) => {
          onChange(fromYesNo(e.target.value));
        }}
        className={inputStyles}
      >
        <option value="any">Any</option>
        <option value="yes">{yes}</option>
        <option value="no">{no}</option>
      </select>
    </Filter>
  );
}

/** A number filter that applies once it's a valid whole number, or cleared. */
function NumberFilter({
  label,
  value,
  min,
  max,
  placeholder,
  onChange,
}: {
  label: string;
  value: number | undefined;
  min: number;
  max: number;
  placeholder?: string;
  onChange: (v: number | undefined) => void;
}) {
  return (
    <Filter label={label}>
      <input
        type="number"
        inputMode="numeric"
        min={min}
        max={max}
        value={value ?? ""}
        placeholder={placeholder}
        onChange={(e) => {
          const raw = e.target.value;
          const n = Number(raw);
          if (raw === "") onChange(undefined);
          else if (Number.isInteger(n) && n >= min && n <= max) onChange(n);
        }}
        className={`${inputStyles} w-28`}
      />
    </Filter>
  );
}

function Filters({
  orgSlug,
  search,
  tenants,
  onChange,
}: {
  orgSlug: string;
  search: MasterListSearch;
  tenants: EntraTenant[];
  onChange: (s: MasterListSearch) => void;
}) {
  const teams = useQuery(teamsQuery(orgSlug));
  const set = (patch: Partial<MasterListSearch>) => {
    onChange({ ...search, ...patch });
  };

  // The name filter waits for typing to pause before it changes the URL.
  const [name, setName] = useState(search.name ?? "");
  const [lastName, setLastName] = useState(search.name);
  if (search.name !== lastName) {
    // The URL changed under the box, such as on Back: follow it.
    setLastName(search.name);
    setName(search.name ?? "");
  }
  useEffect(() => {
    if (name.trim() === (search.name ?? "")) return;
    const timer = setTimeout(() => {
      onChange({ ...search, name: name.trim() || undefined });
    }, NAME_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [name, search, onChange]);

  const team =
    search.teamId ??
    (search.claimed === false ? "unclaimed" : search.claimed === true ? "claimed" : "any");

  return (
    <form
      aria-label="Filter app registrations"
      className="mt-6 flex flex-wrap items-end gap-3 rounded-md border border-stone-200 p-4"
      onSubmit={(e) => {
        e.preventDefault();
      }}
    >
      <Filter label="Name contains">
        <input
          type="search"
          value={name}
          maxLength={200}
          onChange={(e) => {
            setName(e.target.value);
          }}
          className={`${inputStyles} w-48`}
        />
      </Filter>
      <Filter label="Entra tenant">
        <select
          value={search.entraTenantId ?? ""}
          onChange={(e) => {
            set({ entraTenantId: e.target.value || undefined });
          }}
          className={inputStyles}
        >
          <option value="">Any</option>
          {tenants.map((t) => (
            <option key={t.tenantId} value={t.tenantId}>
              {t.displayName}
            </option>
          ))}
        </select>
      </Filter>
      <Filter label="Team">
        <select
          value={team}
          onChange={(e) => {
            const v = e.target.value;
            set({
              teamId: v !== "any" && v !== "unclaimed" && v !== "claimed" ? v : undefined,
              claimed: v === "unclaimed" ? false : v === "claimed" ? true : undefined,
            });
          }}
          className={inputStyles}
        >
          <option value="any">Any</option>
          <option value="unclaimed">Unclaimed</option>
          <option value="claimed">Claimed by any Team</option>
          {teams.data?.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
      </Filter>
      <YesNoFilter
        label="App registration"
        value={search.managed}
        yes="Managed"
        no="Unmanaged"
        onChange={(managed) => {
          set({ managed });
        }}
      />
      <YesNoFilter
        label="Unmanaged client secrets"
        value={search.hasUnmanagedClientSecrets}
        yes="Has some"
        no="Has none"
        onChange={(hasUnmanagedClientSecrets) => {
          set({ hasUnmanagedClientSecrets });
        }}
      />
      <NumberFilter
        label="Client secrets, at least"
        value={search.minClientSecrets}
        min={0}
        max={10000}
        onChange={(minClientSecrets) => {
          set({ minClientSecrets });
        }}
      />
      <NumberFilter
        label="Client secrets, at most"
        value={search.maxClientSecrets}
        min={0}
        max={10000}
        onChange={(maxClientSecrets) => {
          set({ maxClientSecrets });
        }}
      />
      <NumberFilter
        label="Expiring within (days)"
        value={search.expiringWithinDays}
        min={1}
        max={3650}
        placeholder="Any"
        onChange={(expiringWithinDays) => {
          set({ expiringWithinDays });
        }}
      />
      <YesNoFilter
        label="Expired client secrets"
        value={search.hasExpiredClientSecrets}
        yes="Has some"
        no="Has none"
        onChange={(hasExpiredClientSecrets) => {
          set({ hasExpiredClientSecrets });
        }}
      />
      <YesNoFilter
        label="Write access"
        value={search.writeAccess}
        yes="Lookout can rotate"
        no="Lookout can’t rotate"
        onChange={(writeAccess) => {
          set({ writeAccess });
        }}
      />
      <Filter label="Sort by">
        <select
          value={`${search.sort ?? "name"}:${search.order ?? "asc"}`}
          onChange={(e) => {
            const [sort, order] = e.target.value.split(":");
            set({
              sort: sort as MasterListSearch["sort"],
              order: order as MasterListSearch["order"],
            });
          }}
          className={inputStyles}
        >
          <option value="name:asc">Name, A to Z</option>
          <option value="name:desc">Name, Z to A</option>
          <option value="nextExpiry:asc">Next expiry, soonest first</option>
          <option value="nextExpiry:desc">Next expiry, latest first</option>
          <option value="clientSecretCount:desc">Most client secrets first</option>
          <option value="clientSecretCount:asc">Fewest client secrets first</option>
        </select>
      </Filter>
      {isFiltered(search) && (
        <Button
          onClick={() => {
            setName("");
            onChange({ sort: search.sort, order: search.order });
          }}
        >
          Clear filters
        </Button>
      )}
      <Link
        to="/o/$orgSlug/subscriptions"
        params={{ orgSlug }}
        search={draftFromMasterList(search)}
        className="rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-700 hover:bg-stone-100"
      >
        Subscribe to this filter
      </Link>
    </form>
  );
}

function Row({
  orgSlug,
  app,
  tenant,
}: {
  orgSlug: string;
  app: AppRegistration;
  tenant: EntraTenant | undefined;
}) {
  const [open, setOpen] = useState(false);
  const soon = expiresWithin(app.nextExpiryAt, 30);
  return (
    <Fragment>
      <tr>
        <Cell>
          <button
            type="button"
            aria-expanded={open}
            aria-label={`${open ? "Hide" : "Show"} the client secrets of ${app.displayName}`}
            onClick={() => {
              setOpen(!open);
            }}
            className="rounded px-1 text-stone-500 hover:bg-stone-100"
          >
            {open ? "▾" : "▸"}
          </button>
        </Cell>
        <Cell>
          <div className="flex flex-wrap items-center gap-2">
            <Link
              to="/o/$orgSlug/app-registrations/$appRegistrationId"
              params={{ orgSlug, appRegistrationId: app.id }}
              className="font-medium text-orange-700 hover:underline"
            >
              {app.displayName}
            </Link>
            <AppRegistrationBadges app={app} />
          </div>
          {app.selfRotation && (
            <SelfRotationSummary selfRotation={app.selfRotation} connection={connectionKind(app)} />
          )}
        </Cell>
        <Cell>{tenant?.displayName ?? "—"}</Cell>
        <Cell>
          {app.teamId ? (
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId: app.teamId }}
              className="text-orange-700 hover:underline"
            >
              {app.teamName ?? "A Team"}
            </Link>
          ) : (
            "Unclaimed"
          )}
        </Cell>
        <Cell>{String(app.clientSecretCount)}</Cell>
        <Cell className={`whitespace-nowrap ${soon ? "text-red-700" : ""}`}>
          {describeExpiry(app.nextExpiryAt)}
        </Cell>
        <Cell>{writeAccessLabel(app, tenant)}</Cell>
        <Cell>
          <ClaimActions orgSlug={orgSlug} app={app} />
        </Cell>
      </tr>
      {open && (
        <tr>
          <td colSpan={8} className="bg-stone-50 px-4 py-3">
            <Credentials app={app} />
          </td>
        </tr>
      )}
    </Fragment>
  );
}
