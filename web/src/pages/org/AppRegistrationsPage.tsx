import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Bell, ChevronDown, Inbox, Search, SearchX, SlidersHorizontal, X } from "lucide-react";
import { Fragment, useEffect, useId, useState, type ReactNode } from "react";

import type { AppRegistration, AppRegistrationFilters, EntraTenant, Team } from "../../api/client";
import { appRegistrationsQuery, entraTenantsQuery, orgQuery, teamsQuery } from "../../api/queries";
import {
  AppRegistrationBadges,
  Credentials,
  ExpiryPill,
} from "../../components/AppRegistrationParts";
import { ClaimActions } from "../../components/Claims";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  Expander,
  Field,
  Input,
  PageHeader,
  Pill,
  Select,
  SkeletonRows,
  Table,
  buttonStyles,
  cx,
  linkStyles,
  pageWidth,
  type Column,
} from "../../components/ui";
import { controlFocus, controlMotion } from "../../components/ui/styles";
import { writeAccessLabel } from "../../labels";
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
  const clearFilters = () => {
    setSearch({ sort: search.sort, order: search.order });
  };

  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const teams = useQuery(teamsQuery(orgSlug));
  const active = activeFilters(search, tenants.data ?? [], teams.data ?? []);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="App registrations"
        description="Every app registration in this Organization’s Entra tenants, as Lookout last synced them. Expand one to see its client secrets and certificates, or open it for its Entra owners and Notes."
        actions={
          <Link
            to="/o/$orgSlug/subscriptions"
            params={{ orgSlug }}
            search={draftFromMasterList(search)}
            className={buttonStyles("secondary", "md")}
          >
            <Bell aria-hidden size={15} className="shrink-0" />
            Subscribe to this filter
          </Link>
        }
      />

      <Filters
        search={search}
        tenants={tenants.data ?? []}
        teams={teams.data ?? []}
        onChange={setSearch}
      />

      <AppRegistrationList
        orgSlug={orgSlug}
        filters={search}
        filtered={isFiltered(search)}
        onClearFilters={clearFilters}
        filterChips={
          active.length > 0 && (
            <>
              <ul aria-label="Active filters" className="flex flex-wrap gap-1.5">
                {active.map((f) => (
                  <li
                    key={f.key}
                    className="inline-flex h-6 items-center gap-1 rounded-pill bg-accent-soft pr-1 pl-2.5 text-xs font-medium text-accent-soft-fg"
                  >
                    {f.label}
                    <button
                      type="button"
                      aria-label={`Remove filter: ${f.label}`}
                      onClick={() => {
                        setSearch({ ...search, ...f.clear });
                      }}
                      className={cx(
                        "grid size-[18px] cursor-pointer place-items-center rounded-full hover:bg-current/15",
                        controlMotion,
                      )}
                    >
                      <X aria-hidden size={12} />
                    </button>
                  </li>
                ))}
              </ul>
              <button
                type="button"
                onClick={clearFilters}
                className={cx("cursor-pointer text-[13px]", linkStyles)}
              >
                Clear filters
              </button>
            </>
          )
        }
      />
    </main>
  );
}

const columns: Column[] = [
  { label: "Expand", hidden: true, className: "w-9" },
  { label: "Name", className: "w-full" },
  "Entra tenant",
  "Team",
  // Two-word headings may wrap, to spare the width a one-line row needs.
  { label: "Client secrets", kind: "num", className: "whitespace-normal!" },
  "Next expiry",
  { label: "Write access", className: "whitespace-normal!" },
  { label: "Actions", hidden: true, kind: "actions", className: "right-0 z-[2]" },
];

/**
 * The actions cell stays in view at the right when a wide table scrolls
 * sideways. It's opaque, so the cells scrolling under it don't show
 * through, and on hover takes the colour the row's other cells do.
 */
const stickyActions =
  "sticky right-0 bg-surface [tr:hover>&]:bg-[color-mix(in_srgb,var(--surface-2)_60%,var(--surface))]!";

/**
 * A page at a time of the master list, filtered: the master list itself,
 * and a Team's view of the app registrations it claims.
 */
export function AppRegistrationList({
  orgSlug,
  filters,
  filtered,
  onClearFilters,
  filterChips,
  empty,
}: {
  orgSlug: string;
  filters: AppRegistrationFilters;
  /** Whether to say the count is of those matching filters. */
  filtered: boolean;
  /** Offered when nothing matches the filters. */
  onClearFilters?: () => void;
  /** The active filters, beside the count. */
  filterChips?: ReactNode;
  /** What to show when there are none at all, rather than "No app registrations yet". */
  empty?: ReactNode;
}) {
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const list = useInfiniteQuery(appRegistrationsQuery(orgSlug, filters));
  const tenantsById = new Map((tenants.data ?? []).map((t) => [t.tenantId, t]));
  const apps = list.data?.pages.flatMap((p) => p.appRegistrations) ?? [];
  const total = list.data?.pages[0]?.total;
  return (
    <>
      <ErrorAlert error={list.error} />
      <div className="mt-4 mb-2.5 flex min-h-6 flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-fg-2">
        {total !== undefined && (
          <p role="status">
            <b className="font-semibold text-fg">{total}</b>
            {total === 1 ? " app registration" : " app registrations"}
            {filtered ? (total === 1 ? " matches" : " match") + " these filters." : "."}
          </p>
        )}
        {filterChips}
      </div>
      {list.isPending && (
        <>
          <p className="sr-only">Loading app registrations…</p>
          <Table head={columns}>
            <SkeletonRows columns={columns.length} />
          </Table>
        </>
      )}
      {list.data &&
        apps.length === 0 &&
        (filtered ? (
          <EmptyState
            icon={SearchX}
            title="Nothing matches these filters"
            action={
              onClearFilters && (
                <Button variant="primary" size="sm" onClick={onClearFilters}>
                  Clear filters
                </Button>
              )
            }
          >
            No app registration in this Organization’s Entra tenants matches them all.
          </EmptyState>
        ) : (
          (empty ?? <NoAppRegistrationsYet orgSlug={orgSlug} />)
        ))}
      {apps.length > 0 && (
        <Table head={columns}>
          {apps.map((a) => (
            <Row key={a.id} orgSlug={orgSlug} app={a} tenant={tenantsById.get(a.entraTenantId)} />
          ))}
        </Table>
      )}
      {list.hasNextPage && (
        <div className="mt-3.5 flex justify-center">
          <Button
            variant="ghost"
            size="sm"
            loading={list.isFetchingNextPage}
            loadingLabel="Loading…"
            onClick={() => {
              void list.fetchNextPage();
            }}
          >
            Show more
          </Button>
        </div>
      )}
    </>
  );
}

/** The master list before any Entra tenant has synced. */
function NoAppRegistrationsYet({ orgSlug }: { orgSlug: string }) {
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  return (
    <EmptyState
      icon={Inbox}
      title="No app registrations yet"
      action={
        isAdmin && (
          <Link
            to="/o/$orgSlug/entra-tenants"
            params={{ orgSlug }}
            className={buttonStyles("primary", "sm")}
          >
            Go to Entra tenants
          </Link>
        )
      }
    >
      {isAdmin
        ? "Register an Entra tenant, and Lookout lists its app registrations here once it syncs them."
        : "Lookout lists app registrations here once an Organization admin registers an Entra tenant and it syncs."}
    </EmptyState>
  );
}

/** A filter that's set, as a chip: what it says, and what removing it sets. */
interface ActiveFilter {
  key: string;
  label: string;
  clear: Partial<MasterListSearch>;
}

/** The filters set in search, in the toolbar's order. */
function activeFilters(search: MasterListSearch, tenants: EntraTenant[], teams: Team[]) {
  const out: ActiveFilter[] = [];
  const add = (key: string, label: string, clear: Partial<MasterListSearch>) => {
    out.push({ key, label, clear });
  };
  const yesNo = (v: boolean | undefined, yes: string, no: string) => (v ? yes : no);
  if (search.name !== undefined) {
    add("name", `Name contains “${search.name}”`, { name: undefined });
  }
  if (search.entraTenantId !== undefined) {
    const tenant = tenants.find((t) => t.tenantId === search.entraTenantId);
    add("entraTenantId", tenant?.displayName ?? "An Entra tenant", { entraTenantId: undefined });
  }
  if (search.teamId !== undefined) {
    const team = teams.find((t) => t.id === search.teamId);
    add("teamId", team?.name ?? "A Team", { teamId: undefined });
  } else if (search.claimed !== undefined) {
    add("claimed", yesNo(search.claimed, "Claimed by any Team", "Unclaimed"), {
      claimed: undefined,
    });
  }
  if (search.managed !== undefined) {
    add("managed", yesNo(search.managed, "Managed", "Unmanaged"), { managed: undefined });
  }
  if (search.expiringWithinDays !== undefined) {
    add("expiringWithinDays", `Expiring within ${plural(search.expiringWithinDays, "day")}`, {
      expiringWithinDays: undefined,
    });
  }
  if (search.hasUnmanagedClientSecrets !== undefined) {
    add(
      "hasUnmanagedClientSecrets",
      yesNo(
        search.hasUnmanagedClientSecrets,
        "Has unmanaged client secrets",
        "No unmanaged client secrets",
      ),
      { hasUnmanagedClientSecrets: undefined },
    );
  }
  if (search.minClientSecrets !== undefined) {
    add("minClientSecrets", `At least ${plural(search.minClientSecrets, "client secret")}`, {
      minClientSecrets: undefined,
    });
  }
  if (search.maxClientSecrets !== undefined) {
    add("maxClientSecrets", `At most ${plural(search.maxClientSecrets, "client secret")}`, {
      maxClientSecrets: undefined,
    });
  }
  if (search.hasExpiredClientSecrets !== undefined) {
    add(
      "hasExpiredClientSecrets",
      yesNo(
        search.hasExpiredClientSecrets,
        "Has expired client secrets",
        "No expired client secrets",
      ),
      { hasExpiredClientSecrets: undefined },
    );
  }
  if (search.writeAccess !== undefined) {
    add("writeAccess", yesNo(search.writeAccess, "Lookout can rotate", "Lookout can’t rotate"), {
      writeAccess: undefined,
    });
  }
  return out;
}

function plural(n: number, unit: string): string {
  return `${String(n)} ${unit}${n === 1 ? "" : "s"}`;
}

type YesNo = "any" | "yes" | "no";

function toYesNo(v: boolean | undefined): YesNo {
  return v === undefined ? "any" : v ? "yes" : "no";
}

function fromYesNo(v: string): boolean | undefined {
  return v === "yes" ? true : v === "no" ? false : undefined;
}

/**
 * A compact select in the toolbar, pill-shaped. It's accent-filled while
 * it filters, so the set ones stand out.
 */
function ChipSelect({
  label,
  value,
  active,
  onChange,
  children,
}: {
  label: string;
  value: string;
  active: boolean;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <span className="relative inline-flex">
      <select
        aria-label={label}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        className={cx(
          // Only as wide as the chosen option, where the browser can.
          "h-[30px] max-w-56 cursor-pointer appearance-none truncate rounded-pill border pr-7 pl-3 text-[13px] [field-sizing:content]",
          controlMotion,
          controlFocus,
          active
            ? "border-transparent bg-accent-soft font-medium text-accent-soft-fg"
            : "border-border-strong bg-surface text-fg hover:bg-surface-2",
        )}
      >
        {children}
      </select>
      <ChevronDown
        aria-hidden
        size={14}
        className={cx(
          "pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2",
          active ? "text-accent-soft-fg" : "text-fg-3",
        )}
      />
    </span>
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
    <Field label={label}>
      <Select
        value={toYesNo(value)}
        onChange={(e) => {
          onChange(fromYesNo(e.target.value));
        }}
      >
        <option value="any">Any</option>
        <option value="yes">{yes}</option>
        <option value="no">{no}</option>
      </Select>
    </Field>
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
    <Field label={label}>
      <Input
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
      />
    </Field>
  );
}

/** The filters behind More filters. */
const moreFilterKeys = [
  "hasUnmanagedClientSecrets",
  "minClientSecrets",
  "maxClientSecrets",
  "hasExpiredClientSecrets",
  "writeAccess",
] as const;

/** The Expiring within choices; one from a link that isn't among them is added. */
const expiryChoices = [7, 30, 90];

/**
 * The toolbar: the name search, the four filters people use most, More
 * filters for the rest, and the sort on the right.
 */
function Filters({
  search,
  tenants,
  teams,
  onChange,
}: {
  search: MasterListSearch;
  tenants: EntraTenant[];
  teams: Team[];
  onChange: (s: MasterListSearch) => void;
}) {
  const moreId = useId();
  const set = (patch: Partial<MasterListSearch>) => {
    onChange({ ...search, ...patch });
  };
  // Open from the start when one of its filters is set, such as from a link.
  const [moreOpen, setMoreOpen] = useState(() =>
    moreFilterKeys.some((k) => search[k] !== undefined),
  );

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
  const expiring = search.expiringWithinDays;

  return (
    <form
      role="search"
      aria-label="Filter app registrations"
      onSubmit={(e) => {
        e.preventDefault();
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-0 flex-[1_1_200px] sm:max-w-[280px]">
          <Search
            aria-hidden
            size={15}
            className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
          />
          <Input
            type="search"
            aria-label="Name contains"
            placeholder="Name contains…"
            value={name}
            maxLength={200}
            onChange={(e) => {
              setName(e.target.value);
            }}
            className="pl-8"
          />
        </div>
        <ChipSelect
          label="Entra tenant"
          value={search.entraTenantId ?? ""}
          active={search.entraTenantId !== undefined}
          onChange={(v) => {
            set({ entraTenantId: v || undefined });
          }}
        >
          <option value="">Any Entra tenant</option>
          {tenants.map((t) => (
            <option key={t.tenantId} value={t.tenantId}>
              {t.displayName}
            </option>
          ))}
        </ChipSelect>
        <ChipSelect
          label="Team"
          value={team}
          active={team !== "any"}
          onChange={(v) => {
            set({
              teamId: v !== "any" && v !== "unclaimed" && v !== "claimed" ? v : undefined,
              claimed: v === "unclaimed" ? false : v === "claimed" ? true : undefined,
            });
          }}
        >
          <option value="any">Any Team</option>
          <option value="unclaimed">Unclaimed</option>
          <option value="claimed">Claimed by any Team</option>
          {teams.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </ChipSelect>
        <ChipSelect
          label="App registration"
          value={toYesNo(search.managed)}
          active={search.managed !== undefined}
          onChange={(v) => {
            set({ managed: fromYesNo(v) });
          }}
        >
          <option value="any">Managed or not</option>
          <option value="yes">Managed</option>
          <option value="no">Unmanaged</option>
        </ChipSelect>
        <ChipSelect
          label="Expiring within"
          value={expiring === undefined ? "" : String(expiring)}
          active={expiring !== undefined}
          onChange={(v) => {
            set({ expiringWithinDays: v ? Number(v) : undefined });
          }}
        >
          <option value="">Any expiry</option>
          {(expiring === undefined || expiryChoices.includes(expiring)
            ? expiryChoices
            : [...expiryChoices, expiring].sort((a, b) => a - b)
          ).map((days) => (
            <option key={days} value={days}>
              Expiring within {plural(days, "day")}
            </option>
          ))}
        </ChipSelect>
        <Button
          variant="ghost"
          size="sm"
          icon={SlidersHorizontal}
          aria-expanded={moreOpen}
          aria-controls={moreId}
          onClick={() => {
            setMoreOpen(!moreOpen);
          }}
        >
          More filters
        </Button>
        <label className="ml-auto flex items-center gap-1.5 text-xs font-medium text-fg-3">
          Sort
          <Select
            className="w-auto"
            selectClassName="h-[30px] max-w-60 text-[13px] [field-sizing:content]"
            value={`${search.sort ?? "name"}:${search.order ?? "asc"}`}
            onChange={(e) => {
              const [sort, order] = e.target.value.split(":");
              set({
                sort: sort as MasterListSearch["sort"],
                order: order as MasterListSearch["order"],
              });
            }}
          >
            <option value="name:asc">Name, A to Z</option>
            <option value="name:desc">Name, Z to A</option>
            <option value="nextExpiry:asc">Next expiry, soonest first</option>
            <option value="nextExpiry:desc">Next expiry, latest first</option>
            <option value="clientSecretCount:desc">Most client secrets first</option>
            <option value="clientSecretCount:asc">Fewest client secrets first</option>
          </Select>
        </label>
      </div>
      <div
        id={moreId}
        hidden={!moreOpen}
        className="mt-3 grid animate-fade-down grid-cols-[repeat(auto-fit,minmax(180px,1fr))] gap-x-3.5 gap-y-2.5 rounded-md border border-dashed border-border-strong bg-surface px-3.5 py-3"
      >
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
          placeholder="0"
          onChange={(minClientSecrets) => {
            set({ minClientSecrets });
          }}
        />
        <NumberFilter
          label="Client secrets, at most"
          value={search.maxClientSecrets}
          min={0}
          max={10000}
          placeholder="Any"
          onChange={(maxClientSecrets) => {
            set({ maxClientSecrets });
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
      </div>
    </form>
  );
}

/**
 * Whether Lookout can rotate its client secrets: plain when it can, and a
 * warning pill saying why when it can't.
 */
function WriteAccess({ app, tenant }: { app: AppRegistration; tenant: EntraTenant | undefined }) {
  const label = writeAccessLabel(app, tenant);
  return app.writeAccess ? (
    <span title={label} className="block max-w-28 truncate text-fg-2">
      {label}
    </span>
  ) : (
    <Pill tone="warning" className="max-w-28">
      <span title={label} className="truncate">
        {label}
      </span>
    </Pill>
  );
}

/** One app registration, on one line, and its credentials when expanded. */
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
  const detailId = useId();
  return (
    <Fragment>
      <tr className="whitespace-nowrap">
        <Cell className="w-9 pr-0">
          <Expander
            expanded={open}
            onToggle={() => {
              setOpen(!open);
            }}
            label={`the client secrets of ${app.displayName}`}
            controls={open ? detailId : undefined}
          />
        </Cell>
        {/* The name column takes the room the others leave. The name comes
            first, whole unless it's wider than the column. The pills after it
            wrap onto a second line, which is clipped, so each shows whole or
            not at all; the empty first item makes even the first pill wrap
            rather than show cut. The detail page has them all. */}
        <Cell className="max-w-0 min-w-52">
          {/* 2px here and the pills' 6px gap after the empty item: 8px. */}
          <div className="flex items-center gap-0.5">
            <Link
              to="/o/$orgSlug/app-registrations/$appRegistrationId"
              params={{ orgSlug, appRegistrationId: app.id }}
              title={app.displayName}
              className="max-w-full shrink-0 truncate font-medium text-fg hover:text-link hover:underline"
            >
              {app.displayName}
            </Link>
            <span className="flex h-[22px] min-w-0 flex-1 flex-wrap gap-x-1.5 overflow-hidden">
              <span aria-hidden className="h-[22px] w-0" />
              <AppRegistrationBadges app={app} />
            </span>
          </div>
        </Cell>
        <Cell>
          <span title={tenant?.displayName} className="block max-w-24 truncate">
            {tenant?.displayName ?? "—"}
          </span>
        </Cell>
        <Cell>
          {app.teamId ? (
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId: app.teamId }}
              title={app.teamName ?? undefined}
              className={cx("block max-w-24 truncate", linkStyles)}
            >
              {app.teamName ?? "A Team"}
            </Link>
          ) : (
            <span className="text-fg-3">Unclaimed</span>
          )}
        </Cell>
        <Cell num>{app.clientSecretCount}</Cell>
        <Cell>
          <ExpiryPill endAt={app.nextExpiryAt} />
        </Cell>
        <Cell>
          <WriteAccess app={app} tenant={tenant} />
        </Cell>
        <Cell actions className={cx("pl-0.5", stickyActions)}>
          <ClaimActions orgSlug={orgSlug} app={app} size="sm" />
        </Cell>
      </tr>
      {open && (
        <tr id={detailId}>
          <td colSpan={columns.length} className="bg-surface-2 py-3 pr-4 pl-12">
            <Credentials app={app} />
          </td>
        </tr>
      )}
    </Fragment>
  );
}
