import { useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { CircleCheck, Lock, SearchX } from "lucide-react";
import { useRef, useState } from "react";

import type { BindingDiffers, DifferingBinding } from "../../api/client";
import { differingBindingTotalQuery, differingBindingsQuery, teamQuery } from "../../api/queries";
import {
  bindingsMatchWhat,
  differsOptions,
  differsSaid,
  filteredValue,
  startingValues,
  updateToDefaults,
} from "../../bulkBindings";
import { bindingLabel, bindingLinkLabel, bindingVaultName } from "../../bindingNames";
import { BindingName } from "../../components/BindingName";
import { BulkLines } from "../../components/BulkActions";
import { useBulkSelection } from "../../components/BulkSelection";
import { CloseMatchesNote, SearchedListStatus } from "../../components/SearchedList";
import { TeamSearch, type TeamRef } from "../../components/TeamSearch";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  Field,
  Highlight,
  ListBody,
  ListFoot,
  Name,
  PageHeader,
  SearchBox,
  Select,
  SelectCell,
  SelectionBar,
  Table,
  cx,
  dataLinkStyles,
  pageWidth,
  type Column,
} from "../../components/ui";
import { describeExpiry, expiresWithin, plural, rotationValueName } from "../../labels";
import { lockedByText } from "../../rotationValues";
import { cutToMaxLength } from "../../search";
import { differingValues, type ValueField } from "../../updateToDefaults";
import { usePagedList } from "../../usePagedList";
import { useSearchBox } from "../../useSearchBox";
import { useSearchedList } from "../../useSearchedList";
import { useOrg } from "../../useOrg";
import { type Selection } from "../../useSelection";
import { useReplaceSearch } from "../../useUrlSearch";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useWidth } from "../../useWidth";
import {
  validateDifferingBindingsSearch,
  type DifferingBindingsSearch,
} from "./differingBindingsSearch";
import { useOrgSlug } from "./useOrgSlug";

/** Under 640px of the table's own width, the Team and what differs go under the name (direction.md §3, Tables). */
const compactBelow = 640;

const title = "Rotation bindings that differ from the current defaults";

/**
 * The Rotation bindings that differ from the current defaults, a page at a
 * time (defaults-grandfathering.md §2, "The list"), for the people who may
 * edit them: an Organization admin sees every one, a Team owner their own
 * Teams'. Its search, its Team and which value differs are in the URL. The
 * rows selected can be updated to the current defaults together.
 */
export function DifferingBindingsPage() {
  const orgSlug = useOrgSlug();
  const org = useOrg();
  const search = validateDifferingBindingsSearch(useSearch({ strict: false }));
  const replaceSearch = useReplaceSearch();
  const setSearch = (next: DifferingBindingsSearch) => {
    void replaceSearch(validateDifferingBindingsSearch({ ...next }));
  };
  const { q, teamId, differs = "any" } = search;
  const filters = {
    ...(teamId === undefined ? {} : { teamId }),
    ...(differs === "any" ? {} : { differs }),
  };
  const searched = { ...(q === undefined ? {} : { q }), ...filters };

  const box = useSearchBox({
    search: q,
    onSearch: (next) => {
      setSearch({ ...search, q: next });
    },
  });
  const typed = trimmedSearch(cutToMaxLength(box.text));
  const paged = usePagedList(
    "differing-bindings",
    (rows) => differingBindingsQuery(orgSlug, searched, rows),
    {
      items: (p) => p.bindings,
      total: (p) => p.total,
      noun: { one: "Rotation binding", many: "Rotation bindings" },
      id: (b) => b.id,
    },
  );
  const list = paged.query;
  const total = paged.foot.total;
  // How many there are without the search, which it's of.
  const whole = useQuery({
    ...differingBindingTotalQuery(orgSlug, filters),
    enabled: q !== undefined || typed !== undefined,
  });
  const shown = useSearchedList(paged, {
    q,
    typed,
    fields: (b) => [b.keyVaultSecretName, bindingVaultName(b), b.appRegistrationName],
    scope: JSON.stringify(filters),
  });

  const root = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const differsSelect = useRef<HTMLSelectElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const columns: Column[] = compact
    ? ["Rotation binding"]
    : ["Rotation binding", "Team", { label: "Differs", className: "w-1/2" }];

  // Any change to the search, a filter or the page size starts the selection afresh.
  const bulk = useBulkSelection<DifferingBinding>({
    orgSlug,
    queryKey: differingBindingsQuery(orgSlug, searched, paged.foot.rows).queryKey,
    rows: paged.items,
    id: (b) => b.id,
    total,
    what: bindingsMatchWhat(searched),
    plural: "Rotation bindings",
    actions: [updateToDefaults],
    query: (except) => ({ bindingQuery: searched, except }),
    startingValues: startingValues(differs),
    afterStart: () => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]"),
  });
  const selection = bulk.selection;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={title}
        description="Each keeps its values until someone edits it or updates it."
      />
      <div className="flex flex-wrap items-end gap-x-3 gap-y-2.5">
        <SearchBox
          box={box}
          label="Search Rotation bindings"
          placeholder="Search Rotation bindings"
          searching={shown.searching}
          inputRef={searchInput}
        />
        <TeamFilter
          orgSlug={orgSlug}
          teamId={teamId}
          onChange={(id) => {
            setSearch({ ...search, teamId: id });
          }}
        />
        <Field label="Differs in" className="w-full sm:w-auto">
          <Select
            ref={differsSelect}
            value={differs}
            onChange={(e) => {
              setSearch({
                ...search,
                differs: differsOptions.find(([d]) => d === e.target.value)?.[0],
              });
            }}
          >
            {differsOptions.map(([d, label]) => (
              <option key={d} value={d}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <div ref={root} className="mt-4">
        <BulkLines orgSlug={orgSlug} of="rotation_bindings" />
        <ErrorAlert error={list.error} />
        <SelectionBar
          status={(covered) => (
            <SearchedListStatus
              list={shown}
              paged={paged}
              noun="Rotation binding"
              whole={q === undefined ? total : whole.data}
              qualifiers={[differsSaid(differs)]}
              covered={covered}
            />
          )}
          words={bulk.words}
          label="Actions for the selected Rotation bindings"
          actions={bulk.barActions}
          onSelectAll={selection.selectAllMatching}
          onClear={selection.clear}
        />
        {bulk.dialog}
        <ListBody
          rows={shown.items}
          failed={list.isError}
          head={[{ label: "Select", hidden: true, className: "w-10" }, ...columns]}
          label={title}
          loading="Loading Rotation bindings…"
          empty={
            !shown.narrowed && (
              <NoneDiffer
                search={search}
                whose={
                  teamId !== undefined
                    ? "this Team"
                    : org.role === "admin"
                      ? undefined
                      : "your Teams"
                }
                onClearSearch={() => {
                  // Its button goes with the message: focus goes back to the box, as from the ✕.
                  box.clear();
                  searchInput.current?.focus();
                }}
                onAnyValue={() => {
                  setSearch({ ...search, differs: undefined });
                  differsSelect.current?.focus();
                }}
              />
            )
          }
        >
          {(bindings) => (
            <>
              <CloseMatchesNote list={shown} />
              <Table
                head={columns}
                label={title}
                selection={{
                  head: selection.head,
                  label: `Select all ${bindings.length.toLocaleString()} shown`,
                  onToggle: selection.toggleShown,
                }}
              >
                {bindings.map((b) => (
                  <Row
                    key={b.id}
                    orgSlug={orgSlug}
                    binding={b}
                    differs={differs}
                    compact={compact}
                    mark={shown.mark}
                    selection={selection}
                  />
                ))}
              </Table>
            </>
          )}
        </ListBody>
        {!shown.narrowed && <ListFoot foot={paged.foot} />}
      </div>
    </main>
  );
}

/** Finds one of the Teams whose bindings the person may edit, by name; empty, it's all of them. */
function TeamFilter({
  orgSlug,
  teamId,
  onChange,
}: {
  orgSlug: string;
  teamId: string | undefined;
  onChange: (teamId: string | undefined) => void;
}) {
  // The Team chosen here, whose name is known before it's read again.
  const [picked, setPicked] = useState<TeamRef>();
  const known = picked !== undefined && picked.id === teamId;
  const team = useQuery({
    ...teamQuery(orgSlug, teamId ?? ""),
    enabled: teamId !== undefined && !known,
    retry: false,
  });
  return (
    <TeamSearch
      orgSlug={orgSlug}
      label="Team"
      placeholder="All Teams"
      manageable
      className="w-full sm:w-56"
      value={
        teamId === undefined
          ? undefined
          : known
            ? picked
            : { id: teamId, name: team.data?.name ?? "A Team" }
      }
      onChange={(t) => {
        setPicked(t);
        onChange(t?.id);
      }}
    />
  );
}

/** The list with nothing in it: nothing matches the search, or no value differs. */
function NoneDiffer({
  search: { q, differs = "any" },
  whose,
  onClearSearch,
  onAnyValue,
}: {
  search: DifferingBindingsSearch;
  /** Whose the list is of, or undefined for the whole Organization's. */
  whose: "this Team" | "your Teams" | undefined;
  onClearSearch: () => void;
  onAnyValue: () => void;
}) {
  if (q !== undefined) {
    return (
      <EmptyState
        icon={SearchX}
        title={`No Rotation binding matches “${q}”`}
        action={
          <Button variant="primary" size="sm" onClick={onClearSearch}>
            Clear search
          </Button>
        }
      >
        The search looks at Key Vault secrets’ names, vaults and app registrations, of the Rotation
        bindings that differ.
      </EmptyState>
    );
  }
  const binding = whose === undefined ? "Rotation binding" : `Rotation binding of ${whose}`;
  const bindings =
    whose && `${whose === "this Team" ? "this Team’s" : "your Teams’"} Rotation bindings`;
  const only = filteredValue(differs);
  if (only === undefined) {
    return (
      <EmptyState icon={CircleCheck} title={`No ${binding} differs from the current defaults`}>
        Every {binding} has the values a new one would get.
      </EmptyState>
    );
  }
  const name = rotationValueName(only);
  const anyValue = (
    <Button size="sm" onClick={onAnyValue}>
      Show any value
    </Button>
  );
  if (differs === "lifetimeOverLongest") {
    return (
      <EmptyState
        icon={CircleCheck}
        title={
          bindings === undefined
            ? "No Rotation binding’s Lifetime is over the longest allowed"
            : `No Lifetime of ${bindings} is over the longest allowed`
        }
        action={anyValue}
      >
        Every {binding} has a Lifetime a new one could have.
      </EmptyState>
    );
  }
  return (
    <EmptyState
      icon={CircleCheck}
      title={
        bindings === undefined
          ? `No Rotation binding’s ${name} differs from the current defaults`
          : `No ${name} of ${bindings} differs from the current defaults`
      }
      action={anyValue}
    >
      Every {binding} has the {name} a new one would get.
    </EmptyState>
  );
}

/** One Rotation binding: its box, its name over its app registration's, its Team, and what differs. */
function Row({
  orgSlug,
  binding: b,
  differs,
  compact,
  mark,
  selection,
}: {
  orgSlug: string;
  binding: DifferingBinding;
  /** What the list is filtered to. */
  differs: BindingDiffers;
  compact: boolean;
  mark: string | undefined;
  selection: Selection;
}) {
  const team = (
    <Link
      to="/o/$orgSlug/teams/$teamId"
      params={{ orgSlug, teamId: b.teamId }}
      className={dataLinkStyles}
    >
      {b.teamName}
    </Link>
  );
  return (
    <tr data-selected={selection.isSelected(b.id) || undefined}>
      <SelectCell
        checked={selection.isSelected(b.id)}
        label={`Select ${bindingLabel(b)}`}
        onChange={(on, shift) => {
          selection.toggle(b.id, on, shift);
        }}
        top
      />
      <Cell className={cx("align-top", compact && "w-full")}>
        <BindingName binding={b} form="stacked">
          <Name className="min-w-44" anywhere>
            <Link
              to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
              params={{ orgSlug, appRegistrationId: b.appRegistrationId, bindingId: b.id }}
              aria-label={bindingLinkLabel(b)}
              className={cx("font-mono", dataLinkStyles)}
            >
              <Highlight text={b.keyVaultSecretName} query={mark ?? ""} />
            </Link>
          </Name>
        </BindingName>
        <Name className="text-xs text-fg-3" anywhere>
          <Highlight text={b.appRegistrationName} query={mark ?? ""} />
          {compact && <> · {team}</>}
        </Name>
        {compact && <Differs binding={b} differs={differs} className="mt-1.5" />}
      </Cell>
      {!compact && (
        <>
          <Cell className="align-top">
            <Name>{team}</Name>
          </Cell>
          <Cell className="align-top">
            <Differs binding={b} differs={differs} />
          </Cell>
        </>
      )}
    </tr>
  );
}

/**
 * Each value that differs, beside what a new binding would use, "**Rotation**
 * 30 days · new bindings use 45", with why it matters under it: a Lock, a
 * Lifetime over the longest allowed, or that updating it rotates straight
 * away. Filtered to one value, that one alone.
 */
function Differs({
  binding: b,
  differs,
  className,
}: {
  binding: DifferingBinding;
  /** What the list is filtered to: a value's name is all its rows then show. */
  differs: BindingDiffers;
  className?: string;
}) {
  const only = filteredValue(differs);
  const fields = differingValues(b).filter((f) => only === undefined || f === only);
  // Under the Rotation, which nearly always makes it due; else under the
  // first, as updating a Lifetime that had stopped it does too.
  const rotates = !b.rotatesStraightAway
    ? undefined
    : fields.includes("rotationThresholdDays")
      ? "rotationThresholdDays"
      : fields[0];
  // Its expiry is why, unless it's that someone asked for a rotation, which
  // its saved values had stopped.
  const inside = expiresWithin(
    b.currentEndsAt,
    fields.includes("rotationThresholdDays")
      ? b.defaults.rotationThresholdDays.days
      : b.schedule.rotationThresholdDays,
  );
  // A Locked Lifetime has the one it must be, so the longest is beside the
  // point, unless it's what the list is of.
  const overLongest = (field: ValueField) =>
    field === "lifetimeDays" &&
    b.schedule.lifetimeDays > b.defaults.maxLifetimeDays &&
    (b.defaults.lifetimeDays.lockedBy === null || differs === "lifetimeOverLongest");
  return (
    <ul className={cx("flex flex-col gap-1 text-[13px] tabular-nums", className)}>
      {fields.map((field) => {
        const now = b.defaults[field];
        const days = b.schedule[field];
        return (
          <li key={field}>
            <b className="font-semibold">{rotationValueName(field)}</b> {plural(days, "day")}{" "}
            <span className="text-fg-3">· new bindings use {now.days}</span>
            {now.lockedBy !== null && (
              <span className="flex items-center gap-1 text-xs text-fg-2">
                <Lock aria-hidden size={12} className="shrink-0" />
                {lockedByText(now, b.teamName)}
              </span>
            )}
            {overLongest(field) && (
              <span className="block text-xs text-fg-2">
                Over the longest allowed, {plural(b.defaults.maxLifetimeDays, "day")}
              </span>
            )}
            {field === rotates && (
              <span className="block text-xs text-warning-soft-fg">
                Would rotate straight away
                {b.currentEndsAt !== null &&
                  inside &&
                  `: it ${lower(describeExpiry(b.currentEndsAt))}`}
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function lower(s: string): string {
  return s.charAt(0).toLowerCase() + s.slice(1);
}
