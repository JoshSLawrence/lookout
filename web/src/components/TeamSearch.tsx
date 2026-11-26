import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useEffect, useId, useState, type KeyboardEvent } from "react";

import type { Team } from "../api/client";
import { TEAM_SEARCH_LIMIT, myOrgTeamsQuery, orgQuery, teamSearchQuery } from "../api/queries";
import { isComposing } from "../composing";
import { useDebounced } from "../useDebounced";
import { ErrorAlert, Field, Input, cx } from "./ui";

/** How long Team search waits for typing to stop before searching. */
export const TEAM_SEARCH_DEBOUNCE_MS = 250;

/** A Team, as a picker needs it: its ID and name. */
export type TeamRef = Pick<Team, "id" | "name">;

/**
 * Finds a Team by name, and picks one of the results: a combobox, with the
 * results in a listbox under it. The arrow keys move through the results
 * and Enter picks one, never submitting the form around it. An
 * Organization can have more Teams than the API lists at once, so every
 * Team picker searches, a page of Teams at a time, rather than listing them
 * all.
 */
export function TeamSearch({
  orgSlug,
  label,
  manageable = false,
  browse = false,
  exclude,
  value,
  onChange,
  clearOnPick = false,
  className,
}: {
  orgSlug: string;
  /** The search box's label, which names what the Team is for. */
  label: string;
  /**
   * Offer only the Teams the signed-in Account can manage: every Team for
   * an Organization admin, and otherwise the Teams it owns.
   */
  manageable?: boolean;
  /** List the first Teams before anything is typed, so there's one click to pick. */
  browse?: boolean;
  /** Teams not to offer, such as those already chosen. */
  exclude?: ReadonlySet<string>;
  /** The Team picked, which stays listed while the search changes. */
  value?: TeamRef;
  onChange: (team: TeamRef) => void;
  /** Empty the search box on picking, to pick another or to show the pick elsewhere. */
  clearOnPick?: boolean;
  className?: string;
}) {
  const listId = useId();
  const [query, setQuery] = useState("");
  const [activeId, setActiveId] = useState<string>();
  const [collapsed, setCollapsed] = useState(false);
  const settled = useDebounced(query.trim(), TEAM_SEARCH_DEBOUNCE_MS);

  // An Organization admin can manage every Team, so the API searches them.
  // Anyone else can manage only the Teams they own, which are among their
  // own Teams: those are searched here, so none is cut off by a page of
  // Teams they're on but don't own.
  const org = useQuery({ ...orgQuery(orgSlug), enabled: manageable });
  const owned = manageable && org.data !== undefined && org.data.role !== "admin";
  // Without browse, an emptied box, as after a pick, lists nothing at once.
  const ready =
    (browse || (settled !== "" && query.trim() !== "")) && (!manageable || org.data !== undefined);
  const search = useQuery({
    ...teamSearchQuery(orgSlug, settled),
    enabled: ready && !owned,
    placeholderData: keepPreviousData,
  });
  const mine = useQuery({ ...myOrgTeamsQuery(orgSlug), enabled: ready && owned });
  const source = owned ? mine : search;

  // The Teams to offer, at most TEAM_SEARCH_LIMIT, and how many match.
  let found: TeamRef[] = [];
  let total = 0;
  if (ready && owned) {
    const q = settled.toLowerCase();
    const matches = (mine.data?.teams ?? []).filter(
      (t) => t.canManage && !exclude?.has(t.id) && t.name.toLowerCase().includes(q),
    );
    found = matches.slice(0, TEAM_SEARCH_LIMIT);
    total = matches.length;
  } else if (ready && search.data) {
    const page = search.data;
    found = page.teams.filter((t) => !exclude?.has(t.id));
    // Those left out don't count, as far as this page shows them.
    total = page.total - (page.teams.length - found.length);
  }
  // The Team already picked stays listed while the search changes.
  const options: TeamRef[] =
    value && !found.some((t) => t.id === value.id) ? [value, ...found] : found;
  // Whether the list shows: there's something in it, and Escape hasn't
  // closed it since the last typing or arrow key.
  const expanded = options.length > 0 && !collapsed;
  const active = expanded ? options.findIndex((t) => t.id === activeId) : -1;
  const activeOption = options[active];
  const optionId = (t: TeamRef) => `${listId}-${t.id}`;

  // The highlighted result stays in view as the arrow keys move.
  useEffect(() => {
    if (activeId === undefined) return;
    document
      .getElementById(`${listId}-${activeId}`)
      ?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [activeId, listId]);

  const pick = (t: TeamRef) => {
    onChange({ id: t.id, name: t.name });
    if (clearOnPick) {
      setQuery("");
      setActiveId(undefined);
    } else {
      setActiveId(t.id);
    }
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // Keys that compose text, such as the Enter that confirms Japanese,
    // neither pick nor move the highlight.
    if (isComposing(e)) return;
    if (e.key === "Escape") {
      // Escape closes the list, then clears the text; focus stays here.
      if (expanded) {
        e.preventDefault();
        setCollapsed(true);
        setActiveId(undefined);
      } else if (query !== "") {
        e.preventDefault();
        setQuery("");
      }
      return;
    }
    // Enter only ever picks: submitting the form around it, with a name half
    // typed, would act on the Team picked before, or drop what's typed here.
    if (e.key === "Enter") e.preventDefault();
    if (options.length === 0) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setCollapsed(false);
      const step = e.key === "ArrowDown" ? 1 : -1;
      const from = active === -1 ? (step === 1 ? -1 : options.length) : active;
      const next = options[Math.min(Math.max(from + step, 0), options.length - 1)];
      setActiveId(next?.id);
    } else if (e.key === "Enter" && expanded && activeOption) {
      pick(activeOption);
    }
  };

  const status =
    !ready || source.isError
      ? ""
      : source.isPending || source.isPlaceholderData || settled !== query.trim()
        ? "Searching…"
        : total === 0
          ? settled === ""
            ? "No Teams to choose from."
            : `No Teams match “${settled}”.`
          : found.length < total
            ? `Showing ${String(found.length)} of ${String(total)} Teams. Type more of a name to find the others.`
            : `${String(total)} ${total === 1 ? "Team matches" : "Teams match"}.`;

  return (
    <div className={cx("flex min-w-0 flex-col gap-2", className)}>
      <Field label={label}>
        <Input
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={expanded}
          aria-controls={listId}
          aria-activedescendant={activeOption ? optionId(activeOption) : undefined}
          value={query}
          // The API takes at most 100 characters.
          maxLength={100}
          autoComplete="off"
          spellCheck={false}
          placeholder="Search Teams"
          onChange={(e) => {
            setQuery(e.target.value);
            setActiveId(undefined);
            setCollapsed(false);
          }}
          onKeyDown={onKeyDown}
        />
      </Field>
      <ul
        id={listId}
        role="listbox"
        aria-label={label}
        hidden={!expanded}
        className="max-h-56 overflow-y-auto rounded-md border border-border bg-surface p-1"
      >
        {options.map((t) => {
          const selected = t.id === value?.id;
          return (
            <li
              key={t.id}
              id={optionId(t)}
              role="option"
              aria-selected={selected}
              data-active={t.id === activeId ? true : undefined}
              // Focus stays in the search box.
              onMouseDown={(e) => {
                e.preventDefault();
              }}
              onClick={() => {
                pick(t);
              }}
              className={cx(
                "flex cursor-pointer items-center gap-2.5 rounded-sm px-2 py-1.5 text-[13.5px] text-fg",
                "hover:bg-surface-2 data-active:bg-surface-2 data-active:shadow-[inset_0_0_0_2px_var(--ring)]",
                "aria-selected:bg-accent-soft aria-selected:text-accent-soft-fg",
              )}
            >
              <span className="min-w-0 flex-1 truncate font-medium">{t.name}</span>
              {selected && <Check aria-hidden size={15} className="shrink-0" />}
            </li>
          );
        })}
      </ul>
      {/* Not role=status: a page may have one of its own, and this one is
          only for screen readers to hear the results change. */}
      <p aria-live="polite" className="text-xs text-fg-3 empty:hidden">
        {status}
      </p>
      <ErrorAlert error={source.error} />
    </div>
  );
}
