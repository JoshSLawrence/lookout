import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ChevronDown, Search, SlidersHorizontal, X } from "lucide-react";
import { useEffect, useId, useState, type KeyboardEvent, type ReactNode } from "react";

import { ApiError, type AccountSummary, type AuditActionGroup } from "../api/client";
import {
  appRegistrationQuery,
  appRegistrationSearchQuery,
  memberQuery,
  teamQuery,
} from "../api/queries";
import { auditRangeError, earliestToDay, type AuditFilters } from "../auditFilters";
import { isComposing } from "../composing";
import { auditActionLabel, auditGroupLabel } from "../labels";
import { matches } from "../search";
import { MemberSearch } from "./MemberSearch";
import { TeamSearch } from "./TeamSearch";
import { Button, Field, Highlight, Input, cx, linkStyles } from "./ui";
import { controlFocus, controlMotion } from "./ui/styles";

/** A choice in one of the filter's lists: an ID and its name. */
export interface FilterOption {
  value: string;
  label: string;
}

/** How long the app registration search waits for typing to pause. */
const SEARCH_DEBOUNCE_MS = 300;

/** Lookout itself, which acts on schedules: the Actor filter's "system". */
const LOOKOUT_ACTOR: AccountSummary = {
  id: "system",
  displayName: "Lookout (system)",
  email: null,
  username: null,
};

/**
 * The audit log's filter bar: action and Entra tenant in a row; the date
 * range, actor, Team and app registration under More filters; and the
 * filters that are set as chips, each removable. It shows only the filters
 * it's given options for, so a Team's Activity can leave out the Team. The
 * actor, Team and app registration are searches, which load nobody and
 * nothing up front, so an Organization of any size opens it at once. The
 * page keeps the filters in the URL. actions, such as the audit log's
 * Export button, go at the row's end.
 */
export function AuditFilterBar({
  label = "Filter the audit log",
  orgSlug,
  filters,
  onChange,
  actionGroups,
  actors,
  teams,
  entraTenants,
  appRegistrations = false,
  appRegistrationTeamId,
  appRegistrationEntraTenantId,
  actions,
}: {
  label?: string;
  orgSlug: string;
  filters: AuditFilters;
  onChange: (filters: AuditFilters) => void;
  /** The action groups and actions to filter by, as the API lists them. */
  actionGroups: AuditActionGroup[];
  /**
   * Whether to offer a Member search for who acted, which finds Lookout
   * itself too. Only Organization admins may see every member's activity
   * (ADR-0012). Undefined while that isn't known yet, such as while the
   * reader's role loads.
   */
  actors?: boolean | undefined;
  /** Whether to offer a search of the Organization's Teams. */
  teams?: boolean;
  /** Without them, there's no Entra tenant filter. */
  entraTenants?: FilterOption[];
  /** Whether to offer a search of the Organization's app registrations. */
  appRegistrations?: boolean;
  /** With appRegistrations, searches only the app registrations this Team claims. */
  appRegistrationTeamId?: string;
  /** With appRegistrations, searches only the app registrations in this Entra tenant. */
  appRegistrationEntraTenantId?: string;
  /** Controls for what the filters keep, at the end of the row. */
  actions?: ReactNode;
}) {
  const moreId = useId();
  const set = (patch: Partial<AuditFilters>) => {
    onChange({ ...filters, ...patch });
  };
  // Open from the start when one of its filters is set, such as from a link.
  const [moreOpen, setMoreOpen] = useState(
    () =>
      filters.from !== undefined ||
      filters.to !== undefined ||
      filters.since !== undefined ||
      filters.until !== undefined ||
      (actors && filters.actor !== undefined) ||
      (teams && filters.teamId !== undefined) ||
      filters.appRegistrationId !== undefined,
  );
  // Who was just picked, to name in the chip without asking for them.
  const [picked, setPicked] = useState<AccountSummary>();
  const rangeError = auditRangeError(filters);
  const action = filters.action
    ? `action:${filters.action}`
    : filters.group
      ? `group:${filters.group}`
      : "";
  const chips = useChips({ orgSlug, filters, actors, picked, entraTenants });

  return (
    <form
      role="search"
      aria-label={label}
      className="mb-3"
      onSubmit={(e) => {
        e.preventDefault();
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <ChipSelect
          label="Action"
          value={action}
          onChange={(v) => {
            const [kind, name] = v.split(":", 2) as [string, string | undefined];
            set({
              action: kind === "action" ? name : undefined,
              group: kind === "group" ? name : undefined,
            });
          }}
        >
          <option value="">Any action</option>
          {actionGroups.map((g) => (
            <optgroup key={g.group} label={auditGroupLabel(g.group)}>
              <option value={`group:${g.group}`}>Any {auditGroupLabel(g.group)} action</option>
              {g.actions.map((a) => (
                <option key={a} value={`action:${a}`}>
                  {auditActionLabel(a)}
                </option>
              ))}
            </optgroup>
          ))}
          {/* From a link, an action or group the API no longer lists. */}
          {action !== "" && !actionGroups.some((g) => isIn(g, filters)) && (
            <option value={action}>
              {filters.action
                ? auditActionLabel(filters.action)
                : auditGroupLabel(filters.group ?? "")}
            </option>
          )}
        </ChipSelect>
        {entraTenants && (
          <OptionSelect
            label="Entra tenant"
            any="Any Entra tenant"
            options={entraTenants}
            value={filters.entraTenantId}
            onChange={(entraTenantId) => {
              set({ entraTenantId });
            }}
          />
        )}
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
        {actions && <div className="ml-auto">{actions}</div>}
      </div>

      <div
        id={moreId}
        hidden={!moreOpen}
        className="mt-3 grid animate-fade-down grid-cols-[repeat(auto-fit,minmax(180px,1fr))] gap-x-3.5 gap-y-2.5 rounded-md border border-dashed border-border-strong bg-surface px-3.5 py-3"
      >
        <Field label="From">
          <Input
            type="date"
            value={filters.from ?? ""}
            max={filters.to}
            onChange={(e) => {
              // A date chosen here replaces a link's exact start.
              set({ from: e.target.value || undefined, since: undefined });
            }}
          />
        </Field>
        <Field label="To" error={rangeError}>
          <Input
            type="date"
            value={filters.to ?? ""}
            min={earliestToDay(filters)}
            onChange={(e) => {
              set({ to: e.target.value || undefined, until: undefined });
            }}
          />
        </Field>
        {actors && (
          <MemberSearch
            orgSlug={orgSlug}
            label="Actor"
            className="self-start"
            also={[LOOKOUT_ACTOR]}
            value={undefined}
            clearOnPick
            onChange={(account) => {
              setPicked(account);
              set({ actor: account.id });
            }}
          />
        )}
        {teams && (
          <TeamSearch
            orgSlug={orgSlug}
            label="Team"
            className="self-start"
            clearOnPick
            onChange={(team) => {
              set({ teamId: team.id });
            }}
          />
        )}
        {appRegistrations && (
          <AppRegistrationPicker
            orgSlug={orgSlug}
            teamId={appRegistrationTeamId}
            entraTenantId={appRegistrationEntraTenantId}
            onChoose={(appRegistrationId) => {
              set({ appRegistrationId });
            }}
          />
        )}
      </div>

      {chips.length > 0 && (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <ul aria-label="Filters" className="flex flex-wrap gap-1.5">
            {chips.map((chip) => (
              <li
                key={chip.key}
                className="inline-flex h-6 items-center gap-1 rounded-pill bg-accent-soft pr-1 pl-2.5 text-xs font-medium text-accent-soft-fg"
              >
                {chip.label}
                <button
                  type="button"
                  aria-label={`Remove filter: ${chip.label}`}
                  onClick={() => {
                    set(chip.clear);
                  }}
                  className={cx(
                    "grid size-[18px] cursor-pointer place-items-center rounded-full hover:bg-[color-mix(in_srgb,currentColor_15%,transparent)]",
                    controlMotion,
                    controlFocus,
                  )}
                >
                  <X aria-hidden size={12} />
                </button>
              </li>
            ))}
          </ul>
          <button
            type="button"
            onClick={() => {
              onChange({});
            }}
            className={cx("cursor-pointer text-xs font-medium", linkStyles)}
          >
            Clear filters
          </button>
        </div>
      )}
    </form>
  );
}

/** Whether the filter's action or group is one of g's. */
function isIn(g: AuditActionGroup, f: AuditFilters): boolean {
  return f.action ? g.actions.includes(f.action) : g.group === f.group;
}

interface Chip {
  key: string;
  label: string;
  clear: Partial<AuditFilters>;
}

const dayFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

/** A YYYY-MM-DD day, in the browser's words, such as 16 Nov 2026. */
function formatDay(day: string): string {
  const [y, m, d] = day.split("-").map(Number);
  return dayFormat.format(new Date(y ?? 0, (m ?? 1) - 1, d ?? 1));
}

const momentFormat = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "short",
});

/** An exact moment, such as since or until, in the browser's time zone. */
function formatMoment(iso: string): string {
  return momentFormat.format(new Date(iso));
}

/** The name of an option, or of what it is when it's no longer listed. */
function nameOf(options: FilterOption[] | undefined, value: string, otherwise: string): string {
  return options?.find((o) => o.value === value)?.label ?? otherwise;
}

/** Each filter that's set, as a chip that says what it is. */
function useChips({
  orgSlug,
  filters: f,
  actors,
  picked,
  entraTenants,
}: {
  orgSlug: string;
  filters: AuditFilters;
  actors?: boolean | undefined;
  /** Who was just picked as the actor, who's named without asking. */
  picked?: AccountSummary | undefined;
  entraTenants?: FilterOption[];
}): Chip[] {
  const pickedName = picked !== undefined && picked.id === f.actor ? picked.displayName : undefined;
  // Whoever acted, by name, however far down the Organization's members
  // they are: they may have left since, so they may not load. Only
  // Organization admins may read who a member is (ADR-0012).
  const actor = useQuery({
    ...memberQuery(orgSlug, f.actor ?? ""),
    enabled:
      actors === true &&
      f.actor !== undefined &&
      f.actor !== LOOKOUT_ACTOR.id &&
      pickedName === undefined,
    retry: false,
  });
  // The Team may have been deleted since, so it may not load.
  const team = useQuery({
    ...teamQuery(orgSlug, f.teamId ?? ""),
    enabled: f.teamId !== undefined,
    retry: false,
  });
  // Nor may the app registration, if it's been dropped.
  const app = useQuery({
    ...appRegistrationQuery(orgSlug, f.appRegistrationId ?? ""),
    enabled: f.appRegistrationId !== undefined,
    retry: false,
  });
  const chips: Chip[] = [];
  if (f.action) {
    chips.push({ key: "action", label: auditActionLabel(f.action), clear: { action: undefined } });
  } else if (f.group) {
    chips.push({
      key: "group",
      label: `Any ${auditGroupLabel(f.group)} action`,
      clear: { group: undefined },
    });
  }
  if (f.actor) {
    let name = pickedName ?? actor.data?.member.account.displayName;
    if (f.actor === LOOKOUT_ACTOR.id) {
      name = LOOKOUT_ACTOR.displayName;
    } else if (name === undefined) {
      // Only a 404 says they've gone. Someone who may not read members,
      // or whose request failed otherwise, can't tell.
      if (actor.error instanceof ApiError && actor.error.status === 404) {
        name = "an Account no longer here";
      } else if (actors === false || actor.isError) {
        name = "a member";
      } else {
        name = "…";
      }
    }
    chips.push({ key: "actor", label: `By ${name}`, clear: { actor: undefined } });
  }
  if (f.teamId) {
    chips.push({
      key: "team",
      label: `Team: ${team.data?.name ?? (team.isError ? "a deleted Team" : "…")}`,
      clear: { teamId: undefined },
    });
  }
  if (f.entraTenantId) {
    chips.push({
      key: "tenant",
      label: `Entra tenant: ${nameOf(entraTenants, f.entraTenantId, "a removed Entra tenant")}`,
      clear: { entraTenantId: undefined },
    });
  }
  if (f.appRegistrationId) {
    const name = app.data?.appRegistration.displayName;
    chips.push({
      key: "app",
      label: `App registration: ${name ?? (app.isError ? "a dropped app registration" : "…")}`,
      clear: { appRegistrationId: undefined },
    });
  }
  if (f.from)
    chips.push({ key: "from", label: `From ${formatDay(f.from)}`, clear: { from: undefined } });
  if (f.to) chips.push({ key: "to", label: `To ${formatDay(f.to)}`, clear: { to: undefined } });
  if (f.since)
    chips.push({
      key: "since",
      label: `Since ${formatMoment(f.since)}`,
      clear: { since: undefined },
    });
  if (f.until)
    chips.push({
      key: "until",
      label: `Until ${formatMoment(f.until)}`,
      clear: { until: undefined },
    });
  return chips;
}

/**
 * A select shaped as a chip, as wide as its choice, filled with the accent
 * once it filters something.
 */
function ChipSelect({
  label,
  value,
  onChange,
  children,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <span className="relative inline-flex min-w-0">
      <select
        aria-label={label}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        className={cx(
          // Only as wide as the chosen option, where the browser can.
          "h-[30px] max-w-56 min-w-0 cursor-pointer appearance-none truncate rounded-pill border pr-7 pl-3 text-[13px] [field-sizing:content]",
          controlMotion,
          controlFocus,
          value !== ""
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
          value !== "" ? "text-accent-soft-fg" : "text-fg-3",
        )}
      />
    </span>
  );
}

/** A ChipSelect of options, with "any" first. */
function OptionSelect({
  label,
  any,
  options,
  value,
  onChange,
}: {
  label: string;
  any: string;
  options: FilterOption[];
  value: string | undefined;
  onChange: (value: string | undefined) => void;
}) {
  return (
    <ChipSelect
      label={label}
      value={value ?? ""}
      onChange={(v) => {
        onChange(v || undefined);
      }}
    >
      <option value="">{any}</option>
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
      {/* From a link, one that's no longer listed, such as a deleted Team. */}
      {value !== undefined && !options.some((o) => o.value === value) && (
        <option value={value}>{label}: not listed</option>
      )}
    </ChipSelect>
  );
}

/** Waits for value to stop changing for ms before returning it. */
function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettled(value);
    }, ms);
    return () => {
      clearTimeout(timer);
    };
  }, [value, ms]);
  return settled;
}

/**
 * A search box for an app registration: a combobox whose listbox offers
 * the first ten that match, of the Organization's or of one Team's, by the
 * one search's rules (lists-at-scale.md §5): every word typed, in any
 * order, in the name or the application (client) ID, ignoring case and
 * accents, best match first, each word marked where it's in the name. When
 * nothing matches 4 characters or more, the closest are offered instead,
 * unmarked, and it says so. While the server answers newer text, those
 * listed narrow to it by the same rules. Choosing one filters by it.
 */
function AppRegistrationPicker({
  orgSlug,
  teamId,
  entraTenantId,
  onChoose,
}: {
  orgSlug: string;
  /** Searches only the app registrations this Team claims. */
  teamId?: string;
  /** Searches only the app registrations in this Entra tenant. */
  entraTenantId?: string;
  onChoose: (appRegistrationId: string) => void;
}) {
  const listId = useId();
  const [text, setText] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const typed = text.trim();
  const name = useDebounced(typed, SEARCH_DEBOUNCE_MS);
  const found = useQuery({
    ...appRegistrationSearchQuery(orgSlug, name, teamId, entraTenantId),
    placeholderData: keepPreviousData,
  });
  // The results are for other text than what's typed now: those that
  // match it stay, and close matches, which don't, go.
  const stale = found.isPlaceholderData || name !== typed;
  const answer = typed === "" ? undefined : found.data;
  const close = !stale && answer?.closeMatches === true;
  const options = !answer
    ? []
    : !stale
      ? answer.appRegistrations
      : answer.closeMatches
        ? []
        : answer.appRegistrations.filter((a) => matches([a.displayName, a.appId], typed));
  const showList = open && typed !== "";
  const choose = (id: string) => {
    onChoose(id);
    setText("");
    setOpen(false);
  };
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // Keys that compose text, such as the Enter that confirms Japanese,
    // neither choose nor move the highlight.
    if (isComposing(e)) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setOpen(true);
      if (options.length > 0) {
        const step = e.key === "ArrowDown" ? 1 : -1;
        setActive((i) => (i + step + options.length) % options.length);
      }
    } else if (e.key === "Enter") {
      e.preventDefault();
      const option = options[active];
      if (showList && option) choose(option.id);
    } else if (e.key === "Escape" && showList) {
      e.preventDefault();
      setOpen(false);
    }
  };

  return (
    <Field label="App registration" className="relative">
      <span className="relative block">
        <Search
          aria-hidden
          size={15}
          className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
        />
        <Input
          type="text"
          role="combobox"
          autoComplete="off"
          placeholder="Name or application ID"
          aria-autocomplete="list"
          aria-expanded={showList}
          aria-controls={listId}
          aria-activedescendant={
            showList && options[active] ? `${listId}-${String(active)}` : undefined
          }
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setActive(0);
            setOpen(true);
          }}
          onKeyDown={onKeyDown}
          onBlur={() => {
            setOpen(false);
          }}
          className="pl-8"
        />
      </span>
      <div
        hidden={!showList}
        className="absolute inset-x-0 top-full z-30 mt-1 max-h-64 overflow-y-auto rounded-md border border-border bg-surface py-1 shadow-md"
      >
        <ul id={listId} role="listbox" aria-label="App registrations">
          {options.map((a, i) => (
            <li
              key={a.id}
              id={`${listId}-${String(i)}`}
              role="option"
              aria-selected={i === active}
              // Keeps focus in the box, so blur doesn't close the list first.
              onMouseDown={(e) => {
                e.preventDefault();
              }}
              onClick={() => {
                choose(a.id);
              }}
              className="cursor-pointer px-2.5 py-1.5 text-[13.5px] text-fg aria-selected:bg-surface-2"
            >
              <Highlight text={a.displayName} query={typed} closeMatch={close} />
            </li>
          ))}
        </ul>
        {options.length === 0 && (
          <p className="px-2.5 py-1.5 text-[13px] text-fg-3">
            {found.isFetching || stale ? "Searching…" : "No app registration matches."}
          </p>
        )}
        {close && options.length > 0 && (
          <p className="border-t border-border px-2.5 pt-1.5 pb-1 text-xs text-fg-3">
            Nothing matches “{name}” exactly. These are close.
          </p>
        )}
      </div>
    </Field>
  );
}
