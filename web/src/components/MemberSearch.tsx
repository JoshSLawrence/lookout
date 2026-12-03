import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useEffect, useId, useState, type KeyboardEvent } from "react";

import { ApiError, type AccountSummary } from "../api/client";
import { memberSearchMinLength, memberSearchQuery } from "../api/queries";
import { isComposing } from "../composing";
import { MAX_SEARCH_LENGTH, matches } from "../search";
import { useDebounced } from "../useDebounced";
import { Avatar, Callout, ErrorAlert, Field, Highlight, Input, cx } from "./ui";

/**
 * How long member search waits for typing to stop before searching. Each
 * Account that isn't an Organization admin may search only about 30 times
 * a minute (ADR-0012).
 */
export const MEMBER_SEARCH_DEBOUNCE_MS = 300;

/** A result: someone to pick, and whether they're only close to what's typed. */
interface Found {
  account: AccountSummary;
  close: boolean;
}

/**
 * Finds an Organization member by name, email or username, and picks one of
 * the results: a combobox, with the results in a listbox under it. The
 * arrow keys move through the results and Enter picks one. Only
 * Organization admins can list every member (ADR-0012), so everyone picks
 * a member this way, from at most 20 results at a time.
 *
 * It matches by the one search's rules (lists-at-scale.md §5): the server
 * finds and ranks the members with every word typed in their name, email or
 * username, ignoring case and accents, and fills what's left of the 20 with
 * those close to it. Each word is marked where it matched; close matches
 * aren't. While the server answers newer text, the results already listed
 * narrow to it by the same rules, so none that no longer matches stays.
 */
export function MemberSearch({
  orgSlug,
  label,
  exclude,
  also,
  value,
  onChange,
  clearOnPick = false,
  readOnly = false,
  describedBy,
  className,
}: {
  orgSlug: string;
  /** The search box's label, which names who is being picked, such as New Team owner. */
  label: string;
  /** Members not to offer, such as those already on the Team. */
  exclude?: ReadonlySet<string>;
  /**
   * Who else may be picked besides members, such as Lookout itself in the
   * audit log's Actor filter: listed first while every word typed is in
   * their name.
   */
  also?: readonly AccountSummary[];
  value: AccountSummary | undefined;
  onChange: (account: AccountSummary) => void;
  /**
   * Empties the box on picking, for a filter whose choice is shown
   * elsewhere, such as the audit log's Actor filter, whose chip names who.
   */
  clearOnPick?: boolean;
  /**
   * Shows who's picked and the results as they are, but takes no typing and
   * picks nobody, such as while what was picked is being sent.
   */
  readOnly?: boolean;
  /** The ids of more that describes the search, such as an alert about who to pick. */
  describedBy?: string;
  className?: string;
}) {
  const listId = useId();
  const [query, setQuery] = useState("");
  const [activeId, setActiveId] = useState<string>();
  const [collapsed, setCollapsed] = useState(false);
  // One search once typing stops, not one per keystroke. memberSearchQuery
  // sends nothing until there are enough characters.
  const typed = query.trim();
  const settled = useDebounced(typed, MEMBER_SEARCH_DEBOUNCE_MS);
  const ready = settled.length >= memberSearchMinLength && typed.length >= memberSearchMinLength;
  const search = useQuery({
    ...memberSearchQuery(orgSlug, settled),
    placeholderData: keepPreviousData,
  });
  const limited =
    search.error instanceof ApiError && search.error.status === 429 ? search.error : undefined;
  // The results are for other text than what's typed now.
  const stale = search.isPlaceholderData || settled !== typed;
  const answer: Found[] =
    ready && search.data
      ? [
          ...search.data.accounts.map((account) => ({ account, close: false })),
          ...search.data.closeMatches.map((account) => ({ account, close: true })),
        ]
      : [];
  const others: Found[] = (
    typed.length >= memberSearchMinLength
      ? (also ?? []).filter((a) => matches([a.displayName], typed))
      : []
  ).map((account) => ({ account, close: false }));
  const kept = ({ account: a }: Found) => !exclude?.has(a.id);
  // The members found, apart from who else is listed, such as Lookout.
  const members = (
    stale
      ? answer.filter(({ account: a }) => matches([a.displayName, a.email, a.username], typed))
      : answer
  ).filter(kept);
  const listedOthers = others.some(kept);
  const found = [...others.filter(kept), ...members];
  // The member already picked stays listed while the search changes.
  const options: Found[] =
    value && !found.some(({ account: a }) => a.id === value.id)
      ? [{ account: value, close: false }, ...found]
      : found;
  // Whether the list shows: there's something in it, and Escape hasn't
  // closed it since the last typing or arrow key.
  const expanded = options.length > 0 && !collapsed;
  const active = expanded ? options.findIndex(({ account: a }) => a.id === activeId) : -1;
  const activeOption = options[active]?.account;
  const optionId = (a: AccountSummary) => `${listId}-${a.id}`;

  // The highlighted result stays in view as the arrow keys move.
  useEffect(() => {
    if (activeId === undefined) return;
    document
      .getElementById(`${listId}-${activeId}`)
      ?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [activeId, listId]);

  const pick = (a: AccountSummary) => {
    if (readOnly) return;
    onChange(a);
    if (clearOnPick) {
      setQuery("");
      setActiveId(undefined);
    } else {
      setActiveId(a.id);
    }
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // Keys that compose text, such as the Enter that confirms Japanese,
    // neither pick nor move the highlight.
    if (isComposing(e)) return;
    // Nothing moves or opens; Escape is left to what's around it.
    if (readOnly) {
      if (e.key === "Enter") e.preventDefault();
      return;
    }
    if (e.key === "Escape") {
      // Escape closes the list, then clears the text; focus stays here. The
      // Dialog around it leaves Escape to it until both are done.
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
    // typed, would act on whoever was picked before.
    if (e.key === "Enter") e.preventDefault();
    if (options.length === 0) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setCollapsed(false);
      const step = e.key === "ArrowDown" ? 1 : -1;
      const from = active === -1 ? (step === 1 ? -1 : options.length) : active;
      const next = options[Math.min(Math.max(from + step, 0), options.length - 1)];
      setActiveId(next?.account.id);
    } else if (e.key === "Enter" && expanded && activeOption) {
      pick(activeOption);
    }
  };

  // Members only: who else is listed, such as Lookout, isn't counted.
  const closeCount = members.filter((f) => f.close).length;
  const matchCount = members.length - closeCount;
  const status =
    !ready || search.isError
      ? ""
      : search.isPending || stale
        ? "Searching…"
        : members.length === 0
          ? `No members match “${settled}”.`
          : matchCount === 0
            ? // Who else is listed, such as Lookout, may match exactly.
              `${listedOthers ? "No members match" : "Nothing matches"} “${settled}” exactly. These are close.`
            : `${String(matchCount)} ${matchCount === 1 ? "member matches" : "members match"}${
                closeCount === 0
                  ? "."
                  : `, and ${String(closeCount)} more ${closeCount === 1 ? "is" : "are"} close.`
              }`;

  return (
    <div className={cx("flex min-w-0 flex-col gap-2", className)}>
      <Field
        label={label}
        help={`Type at least ${String(memberSearchMinLength)} characters of a name, email or username.`}
        describedBy={describedBy}
      >
        <Input
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={expanded}
          aria-controls={listId}
          aria-activedescendant={activeOption ? optionId(activeOption) : undefined}
          value={query}
          maxLength={MAX_SEARCH_LENGTH}
          autoComplete="off"
          spellCheck={false}
          placeholder="Search members"
          readOnly={readOnly}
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
        {options.map(({ account: a, close }) => {
          const selected = a.id === value?.id;
          const detail = a.email ?? a.username;
          return (
            <li
              key={a.id}
              id={optionId(a)}
              role="option"
              aria-selected={selected}
              // Read-only, it picks nobody, and says so.
              aria-disabled={readOnly || undefined}
              data-active={a.id === activeId ? true : undefined}
              // Focus stays in the search box.
              onMouseDown={(e) => {
                e.preventDefault();
              }}
              onClick={() => {
                pick(a);
              }}
              className={cx(
                "group flex items-center gap-2.5 rounded-sm px-2 py-1.5 text-[13.5px] text-fg",
                !readOnly && "cursor-pointer hover:bg-surface-2",
                "data-active:bg-surface-2 data-active:shadow-[inset_0_0_0_2px_var(--ring)]",
                "aria-selected:bg-accent-soft aria-selected:text-accent-soft-fg",
              )}
            >
              <Avatar name={a.displayName} size="sm" />
              <span className="min-w-0 flex-1">
                {/* A mark's text is a colour that reads on --surface-3:
                    --fg on the name, as a picked row's --accent-soft-fg
                    isn't checked there, and --fg-2 on the line under it,
                    as --fg-3 is too faint there. */}
                <span className="block truncate font-medium [&_mark]:text-fg">
                  <Highlight text={a.displayName} query={typed} closeMatch={close} />
                </span>
                {/* Two words to a screen reader, though the spans are blocks. */}
                {detail && " "}
                {detail && (
                  <span className="block truncate text-xs text-fg-3 group-aria-selected:text-accent-soft-fg [&_mark]:text-fg-2">
                    <Highlight text={detail} query={typed} closeMatch={close} />
                  </span>
                )}
              </span>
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
      {limited ? (
        // An alert, so a screen reader says why the results stopped.
        <Callout tone="warning" role="alert">
          <p>{rateLimitedMessage(limited.retryAfter)}</p>
        </Callout>
      ) : (
        <ErrorAlert error={search.error} />
      )}
    </div>
  );
}

/** What member search says once it's searched too often, given Retry-After. */
function rateLimitedMessage(retryAfter: number | undefined): string {
  const wait =
    retryAfter === undefined
      ? "Wait a moment"
      : `Wait ${String(retryAfter)} ${retryAfter === 1 ? "second" : "seconds"}`;
  return `You’ve searched a lot in a short time. ${wait}, then change the search to try again. Typing more of a name finds people in fewer searches.`;
}
