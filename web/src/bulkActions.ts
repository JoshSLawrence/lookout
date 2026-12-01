import type {
  AppRegistration,
  AppRegistrationFilters,
  BulkAction,
  BulkActionName,
} from "./api/client";
import { cleanableExpired } from "./expiredCleanup";
import { counted, isConnection } from "./labels";

// The words and the arithmetic of bulk actions (bulk-actions.md §4, §7, §9),
// apart from the components that show them, so each is tested on its own.

/**
 * Whether what the person typed is the phrase: capitals, spaces and the
 * comma in a number don't matter, but the words and the number do (§7.3).
 * The server checks it the same way.
 */
export function samePhrase(typed: string, phrase: string): boolean {
  const norm = (s: string) => s.toLowerCase().replace(/,/g, "").replace(/\s+/g, " ").trim();
  return norm(typed) !== "" && norm(typed) === norm(phrase);
}

/**
 * About how long, as a person would say it, or "" for under a minute,
 * which isn't said (§7.4): "About a minute", "About 2 minutes", "About 40
 * minutes", "About 3 hours".
 */
export function aboutHowLong(seconds: number): string {
  const min = seconds / 60;
  if (min < 1) return "";
  if (min < 1.5) return "About a minute";
  if (min < 10) return `About ${String(Math.round(min))} minutes`;
  if (min < 90) return `About ${String(Math.round(min / 5) * 5)} minutes`;
  const hours = Math.round(min / 30) / 2;
  return `About ${String(hours).replace(".5", "½")} hours`;
}

/**
 * What "all that match" names, as ListStatus does (§4.1): the search, in
 * quotes, when it's the only filter; "these filters" when there are others;
 * nothing when the list has none but its own scope, such as a Team's.
 */
export function matchesWhat(
  filters: AppRegistrationFilters,
  scope: AppRegistrationFilters,
): string {
  const own = (Object.keys(filters) as (keyof AppRegistrationFilters)[]).filter(
    (k) => filters[k] !== undefined && k !== "sort" && k !== "order" && !(k in scope),
  );
  if (own.length === 0) return "";
  if (own.length === 1 && own[0] === "name") return `that match “${String(filters.name)}”`;
  return "that match these filters";
}

/** What's selected: some rows by ID, or every row that matches, less some. */
export type SelectionState =
  { kind: "ids"; ids: ReadonlySet<string> } | { kind: "all"; except: ReadonlySet<string> };

/**
 * What the selection bar says, and the link it offers, if any (§4.1):
 * "3 selected"; "All 25 shown are selected." with "Select all 886 that
 * match these filters"; "All 886 that match are selected."; "884 of 886
 * that match are selected.".
 */
export function selectionWords({
  selection,
  selected,
  total,
  shown,
  allShownTicked,
  what,
  plural,
}: {
  selection: SelectionState;
  /** How many are selected. */
  selected: number;
  /** How many the list has, by the server. */
  total: number | undefined;
  /** How many rows are shown. */
  shown: number;
  /** Whether every row shown is ticked. */
  allShownTicked: boolean;
  /** What they match, from matchesWhat. */
  what: string;
  /** What several rows are, such as "app registrations". */
  plural: string;
}): { count: number; before: string; after: string; link?: string } {
  const all = (n: number) =>
    what ? `${n.toLocaleString()} ${what}` : `${n.toLocaleString()} ${plural}`;
  if (selection.kind === "all" && total !== undefined) {
    if (selection.except.size === 0) {
      return { count: total, before: "All ", after: ` ${what || plural} are selected.` };
    }
    return {
      count: selected,
      before: "",
      after: ` of ${all(total)} are selected.`,
    };
  }
  if (allShownTicked && total !== undefined && total > shown) {
    return {
      count: shown,
      before: "All ",
      after: " shown are selected.",
      link: `Select all ${all(total)}`,
    };
  }
  return { count: selected, before: "", after: " selected" };
}

/**
 * What the hidden status line says of the selection, as it changes
 * (§11.1): "3 selected", "All 25 shown are selected", "All 886 that match
 * are selected", "Selection cleared".
 */
export function selectionAnnouncement(words: ReturnType<typeof selectionWords>): string {
  return `${words.before}${words.count.toLocaleString()}${words.after}`.replace(/\.$/, "");
}

/** The bulk actions of the app registration lists, in the bar's order (§2). Slice 3 has one. */
export interface AppRegistrationBulkAction {
  action: BulkActionName;
  /** The bar's button, before its "…". */
  label: string;
  /** The button when it applies to only some of those selected: "Clean up expired on 19 of 25". */
  some: (applies: number, selected: number) => string;
  /** Whether it removes something, when it's a red ghost, last. */
  danger: boolean;
  /**
   * Whether it applies to the row, by the row's data, as the person: the
   * browser's guess, for the count on the button. The server decides.
   */
  applies: (app: AppRegistration, canManage: (teamId: string) => boolean) => boolean;
}

export const cleanUpExpired: AppRegistrationBulkAction = {
  action: "app_registrations.clean_up_expired",
  label: "Clean up expired",
  some: (applies, selected) =>
    `Clean up expired on ${applies.toLocaleString()} of ${selected.toLocaleString()}`,
  danger: true,
  applies: (app, canManage) =>
    !isConnection(app) &&
    !app.deletedInEntraAt &&
    app.teamId !== null &&
    canManage(app.teamId) &&
    app.writeAccess &&
    cleanableExpired(app, []).length > 0,
};

/** What a bulk action does, as the title of its dialog, its result page and its line. */
export const bulkActionTitles: Record<BulkActionName, string> = {
  "app_registrations.clean_up_expired": "Clean up expired client secrets",
};

/** The reasons a row is skipped as it runs, rather than as it's prepared (BulkActionSkip). */
const skippedAsItRan = new Set(["nothing_to_clean_up", "asked_again"]);

/** How many rows were skipped as it ran: each had nothing left to clean up, or was asked for again. */
function skippedAsItRanOf(b: BulkAction): number {
  return b.skipped.filter((s) => skippedAsItRan.has(s.reason)).reduce((n, s) => n + s.count, 0);
}

/**
 * How far a bulk action has got: of the rows it set out to do, how many
 * have an outcome. Rows skipped as it was prepared aren't counted; those
 * skipped as it ran are, as done.
 */
export function progressOf(b: BulkAction): { done: number; of: number } {
  const ranSkipped = skippedAsItRanOf(b);
  const of = b.counts.total - (b.counts.skipped - ranSkipped);
  return { done: b.counts.done + b.counts.failed + ranSkipped, of };
}

/**
 * About how long is left of a running bulk action, from the pace it's
 * keeping (§9.1), or "" when that isn't known yet or is under a minute.
 */
export function timeLeft(b: BulkAction, now: number): string {
  if (b.startedAt === undefined) return "";
  const { done, of } = progressOf(b);
  const elapsed = (now - new Date(b.startedAt).getTime()) / 1000;
  if (done === 0 || elapsed < 10) return "";
  const left = ((of - done) * elapsed) / done;
  const words = aboutHowLong(left);
  return words && `${words} left.`;
}

/** The tone of a bulk action's line: info while it runs or once stopped, then by how it ended. */
export type LineTone = "info" | "success" | "warning" | "danger";

/** What a bulk action's line says, and offers (§9.1, §9.2). */
export interface BulkLine {
  tone: LineTone;
  running: boolean;
  /** The bold part, a sentence. */
  lead: string;
  /** The rest, if any. */
  rest: string;
  /** The link to its result page: "See each result", or "See the 3 that failed". */
  see: string;
  /** Whether it says something failed, when it's an alert. */
  failed: boolean;
}

/** What a cleanup's line says: running, or how it ended (§9.1, §9.2). */
export function bulkLine(b: BulkAction, now = Date.now()): BulkLine {
  const { done, of } = progressOf(b);
  const apps = (n: number) => counted(n, "app registration");
  if (b.status === "running" || b.status === "prepared") {
    const left = timeLeft(b, now);
    return {
      tone: "info",
      running: true,
      lead: `${ing[b.action]}.`,
      rest: `${done.toLocaleString()} of ${apps(of)} done.${left ? ` ${left}` : ""}`,
      see: "See each result",
      failed: false,
    };
  }
  const failed = b.counts.failed;
  const nothingLeft = skippedAsItRanOf(b);
  const seeFailed = `See the ${failed.toLocaleString()} that failed`;
  if (b.status === "stopped") {
    // Only rows done are said to be done: a failure is named as one, and a
    // row still running as Stop came is still finishing.
    const n = (k: number) => k.toLocaleString();
    const { done: doneCount, running, notStarted } = b.counts;
    const parts = [
      `${n(doneCount)} of ${n(of)} ${doneCount === 1 ? "was" : "were"} done, and stay${doneCount === 1 ? "s" : ""} done.`,
      failed > 0 && `${n(failed)} failed.`,
      nothingLeft > 0 && `${n(nothingLeft)} had nothing left to clean up.`,
      running > 0 && `${n(running)} ${running === 1 ? "is" : "are"} still finishing.`,
      `${n(notStarted)} ${notStarted === 1 ? "wasn’t" : "weren’t"} started.`,
    ];
    return {
      tone: failed > 0 ? "warning" : "info",
      running: false,
      lead: "Stopped.",
      rest: parts.filter(Boolean).join(" "),
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
    };
  }
  const secrets = counted(b.clientSecretsDeleted, "expired client secret");
  if (b.counts.done === 0 && failed > 0) {
    // Every row failed, or the rest had nothing left to clean up: it says which.
    const rest =
      nothingLeft === 0
        ? failed === 1
          ? "It failed."
          : `All ${failed.toLocaleString()} failed.`
        : `${failed.toLocaleString()} failed, and ${nothingLeft.toLocaleString()} had nothing left to clean up.`;
    return {
      tone: "danger",
      running: false,
      lead: "Nothing was cleaned up.",
      rest,
      see: seeFailed,
      failed: true,
    };
  }
  if (b.counts.done === 0) {
    return {
      tone: "info",
      running: false,
      lead: "Nothing was cleaned up.",
      rest: "Each one had nothing left to clean up by the time Lookout came to it.",
      see: "See each result",
      failed: false,
    };
  }
  const lead = `Cleaned up ${secrets} on ${apps(b.counts.done)}.`;
  if (failed > 0) {
    return {
      tone: "warning",
      running: false,
      lead,
      rest: `${failed.toLocaleString()} failed.`,
      see: seeFailed,
      failed: true,
    };
  }
  return { tone: "success", running: false, lead, rest: "", see: "See each result", failed: false };
}

/** What a running bulk action is doing, as its line's bold part says it. */
const ing: Record<BulkActionName, string> = {
  "app_registrations.clean_up_expired": "Cleaning up expired client secrets",
};

/** What a bulk action's line says to a screen reader: its words, with the true count. */
export function progressAnnouncement(b: BulkAction, now = Date.now()): string {
  const line = bulkLine(b, now);
  return `${line.lead} ${line.rest}`.trim();
}

/**
 * When the line is said again (§11.1): as its status changes, and as its
 * count passes each tenth, not every 2 seconds. Two bulk actions at the
 * same tenth of the same status are said alike.
 */
export function announcementMoment(b: BulkAction): string {
  const { done, of } = progressOf(b);
  return `${b.status} ${String(of === 0 ? 0 : Math.floor((done / of) * 10))}`;
}

/**
 * How often a bulk action is read: every 2 seconds for its first minute,
 * then every 10 (§9.1), while it runs, and once stopped, while rows it had
 * started still finish. Not at all once nothing more can change.
 */
export function pollEvery(b: BulkAction | undefined, now = Date.now()): number | false {
  if (b === undefined) return false;
  const moving = b.status === "running" || (b.status === "stopped" && b.counts.running > 0);
  if (!moving) return false;
  const since = b.startedAt ? now - new Date(b.startedAt).getTime() : 0;
  return since < 60_000 ? 2_000 : 10_000;
}
