import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState } from "react";

import type { Team } from "../api/client";
import {
  MAX_TEAMS,
  TEAM_SEARCH_LIMIT,
  myTeamSearchQuery,
  orgQuery,
  teamSearchQuery,
} from "../api/queries";
import { MAX_SEARCH_LENGTH } from "../search";
import { useDebounced } from "../useDebounced";
import { Combobox, ErrorAlert, Highlight } from "./ui";

/** How long Team search waits for typing to stop before searching. */
export const TEAM_SEARCH_DEBOUNCE_MS = 250;

/** A Team, as a picker needs it: its ID and name. */
export type TeamRef = Pick<Team, "id" | "name">;

/**
 * What choosing a Team does: choose one, whose name then shows in the
 * input, until its text changes, which clears the choice; or, with
 * clearOnPick, add one to a list shown elsewhere, emptying the input.
 */
type TeamSearchMode =
  | {
      clearOnPick?: false;
      /** The Team chosen. */
      value: TeamRef | undefined;
      /** A Team, once chosen; undefined once the text changes from its name. */
      onChange: (team: TeamRef | undefined) => void;
    }
  | {
      /** Empty the input on choosing, to choose another, shown elsewhere. */
      clearOnPick: true;
      value?: undefined;
      onChange: (team: TeamRef) => void;
    };

/**
 * Finds a Team by name and chooses it: a Combobox whose suggestions, at
 * most TEAM_SEARCH_LIMIT, best match first, open in a popover once
 * something is typed, or on ↓ or the chevron. An Organization can have more
 * Teams than the API lists at once, so every Team picker searches, a few
 * Teams at a time, rather than listing them all.
 *
 * It matches by the one search's rules (lists-at-scale.md §5): every word
 * typed, in any order, ignoring case and accents, each marked where it
 * matched. When nothing matches 4 characters or more, the closest Teams are
 * listed instead, unmarked, and it says so.
 */
export function TeamSearch({
  orgSlug,
  label,
  manageable = false,
  exclude,
  placeholder = "Search Teams",
  className,
  ...mode
}: {
  orgSlug: string;
  /** The search box's label, which names what the Team is for. */
  label: string;
  /**
   * Offer only the Teams the signed-in Account can manage: every Team for
   * an Organization admin, and otherwise the Teams it owns.
   */
  manageable?: boolean;
  /** Teams not to offer, such as those already chosen. */
  exclude?: ReadonlySet<string>;
  /** What the empty box says, such as "All Teams" for a filter that keeps them all. */
  placeholder?: string;
  className?: string;
} & TeamSearchMode) {
  const value = mode.clearOnPick ? undefined : mode.value;
  const [draft, setDraft] = useState("");
  const [open, setOpen] = useState(false);
  // The text is the chosen Team's name, until it's changed.
  const picked = value !== undefined;
  const text = value ? value.name : draft;
  // With the chosen Team's name untouched, the list is the first Teams.
  const searchFor = picked ? "" : text.trim();
  const settled = useDebounced(searchFor, TEAM_SEARCH_DEBOUNCE_MS);

  // An Organization admin can manage every Team, so the API searches them.
  // Anyone else can manage only the Teams they own, which are among their
  // own Teams: those are searched, all at once, so none is cut off by a page
  // of Teams they're on but don't own.
  const org = useQuery({ ...orgQuery(orgSlug), enabled: manageable });
  const owned = manageable && org.data !== undefined && org.data.role !== "admin";
  // While the list is open, and while there's text that isn't a Team
  // chosen, for which focus leaving waits; but not the first Teams while
  // the first letters are typed, only to replace them.
  const ready =
    (open || searchFor !== "") &&
    (!manageable || org.data !== undefined) &&
    !(settled === "" && searchFor !== "");
  // Enough that the Teams left out don't shorten the list: read in pages
  // of 100, the API's most, up to 500.
  const limit = Math.min(TEAM_SEARCH_LIMIT + (exclude?.size ?? 0), MAX_TEAMS);
  const search = useQuery({
    ...teamSearchQuery(orgSlug, settled, limit),
    enabled: ready && !owned,
    placeholderData: keepPreviousData,
  });
  const mine = useQuery({
    ...myTeamSearchQuery(orgSlug, settled),
    enabled: ready && owned,
    placeholderData: keepPreviousData,
  });
  const source = owned ? mine : search;

  // The Teams to offer, at most TEAM_SEARCH_LIMIT, how many match, and
  // whether they're only close to what was typed, as none matches.
  let found: TeamRef[] = [];
  let total = 0;
  let close = false;
  if (ready && source.data) {
    const page = source.data;
    const kept = page.teams.filter((t) => (!owned || t.canManage) && !exclude?.has(t.id));
    found = kept.slice(0, TEAM_SEARCH_LIMIT);
    close = page.closeMatches && found.length > 0;
    // Those left out don't count, as far as this page shows them. Close
    // matches aren't counted.
    total = close ? 0 : owned ? kept.length : page.total - (page.teams.length - kept.length);
  }
  // The chosen Team is listed first.
  const teams: TeamRef[] = value
    ? [value, ...found.filter((t) => t.id !== value.id)].slice(0, TEAM_SEARCH_LIMIT)
    : found;

  const loading =
    !ready || source.data === undefined || source.isPlaceholderData || settled !== searchFor;
  const error = ready ? source.error : null;
  // What's listed may be for earlier text. Nothing's to come once it fails.
  const pending = loading && error === null && !org.isError;
  const more = teams.length < total;
  const showing = `Showing ${String(teams.length)} of ${String(total)} Teams. Type more of a name to find the others.`;
  const closeLine = `Nothing matches “${settled}” exactly. These are close.`;
  const none = searchFor === "" ? "No Teams to choose from." : `No Teams match “${settled}”.`;
  let message: string | undefined;
  if (teams.length === 0) message = loading ? "Searching…" : total === 0 ? none : undefined;
  const announcement =
    !open || loading || error
      ? ""
      : close
        ? closeLine
        : total === 0
          ? none
          : more
            ? showing
            : `${String(total)} ${total === 1 ? "Team matches" : "Teams match"}.`;

  return (
    <Combobox
      label={label}
      className={className}
      value={text}
      onValueChange={(t) => {
        setDraft(t);
        // Changing the chosen Team's name clears the choice.
        if (!mode.clearOnPick && mode.value) mode.onChange(undefined);
      }}
      options={teams.map((t) => ({
        id: t.id,
        label: t.name,
        // The chosen Team, listed first, is marked only if it matches.
        content: (
          <Highlight text={t.name} query={settled} closeMatch={close && t.id !== value?.id} />
        ),
      }))}
      chosenId={value?.id}
      picked={picked}
      onPick={(o) => {
        setDraft("");
        mode.onChange({ id: o.id, name: o.label });
      }}
      clearOnPick={mode.clearOnPick}
      open={open && !error}
      onOpenChange={setOpen}
      busy={teams.length > 0 && loading}
      pending={pending}
      message={message}
      footer={close ? closeLine : more ? showing : undefined}
      announcement={announcement}
      placeholder={placeholder}
      // The one search's most.
      maxLength={MAX_SEARCH_LENGTH}
      showLabel="Show Teams"
    >
      <ErrorAlert error={error} />
    </Combobox>
  );
}
