import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import {
  createContext,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { flushSync } from "react-dom";

/**
 * A settings form's values, one a setting, by the setting's key. A value
 * that hasn't loaded yet is undefined.
 */
export type SettingValues = Record<string, unknown>;

/**
 * One resource a settings form writes, such as the Organization's time
 * zone, and the settings that are part of it. A save sends a part only
 * when one of its settings changed.
 */
export interface SettingsPart<V extends SettingValues> {
  /** What it is in a sentence, after "The", such as "time zone". */
  name: string;
  /**
   * What it is at the start of a sentence, where "The" and its name don't
   * read well, such as "Your email from the Payments Team" (" didn’t save:
   * …"). Otherwise "The" and its name.
   */
  subject?: string;
  keys: readonly (keyof V & string)[];
  /**
   * Sends it, built from values: what's saved now with every change laid
   * over it, so it never sends back an old value of a setting nobody
   * touched. It resolves with what the API answers, which the form writes
   * to queryKey.
   */
  save: (values: V) => Promise<unknown>;
  /**
   * The query that holds what's saved of it. A save cancels its fetches
   * as it starts, and again before it writes the API's answer there, so a
   * reload that answers after the save, such as one on the window
   * regaining focus, can't put back what was saved before (#385). After
   * someone else changed it first, the form reloads it, to show theirs.
   */
  queryKey?: QueryKey;
  /**
   * Whether an error means someone else changed it first, and if so what
   * to say: the form offers to discard the changes and show theirs, and
   * doesn't merge.
   */
  conflict?: (error: Error) => ReactNode;
  /**
   * Asked once the settings are valid, before anything of the save is
   * sent, when this part is to be: such as a dry run that finds the change
   * would block something, then a question. The save shows as under way
   * meanwhile, so the settings can't change under it. False sends nothing
   * of the save, and leaves every change unsaved, and the bar as it was.
   * If it throws, this part fails with that error and isn't sent; the
   * others still are.
   */
  confirm?: (values: V) => Promise<boolean>;
  /**
   * What the bar adds to "Saved 3 changes." once this part has saved, such
   * as how many extra addresses the save blocked, read as it has.
   */
  savedNote?: () => string | null | undefined;
}

/** A control that can't be saved as it is, for the bar's list of them. */
export interface SettingToFix {
  id: string;
  label: string;
}

/** A part that didn't save, and why. */
export interface PartFailure {
  name: string;
  /** What the bar calls it at the start of a sentence: "The time zone". */
  subject: string;
  error: Error;
  /** How many of the changes it held. */
  count: number;
  /**
   * The settings it held, by key: once no part holds any of them, as when
   * an extra address is removed, it's gone, and so is what's said of it.
   */
  keys: readonly string[];
  /** What the API said of each setting it refused, if it refused settings (refusal). */
  refused: string[] | null;
}

/** What the last press of Save or Discard did, until the next change. */
export type SaveOutcome =
  /** notes: what the parts that saved add, after "Saved 3 changes." (savedNote). */
  | { kind: "saved"; count: number; notes?: string[] }
  | { kind: "discarded"; count: number }
  /** Nothing was sent: these settings can't be saved yet. */
  | { kind: "blocked"; fix: SettingToFix[] }
  | {
      kind: "failed";
      /** How many changes saved, and how many there were. */
      saved: number;
      total: number;
      /** What the parts that saved add, after "Saved 2 of 3 changes." (savedNote). */
      notes?: string[];
      failures: PartFailure[];
      /** The settings the API refused, as the form marks them once it has shown why. */
      fix: SettingToFix[];
      /** What the API said of settings it refused, that the page shows nowhere, by part. */
      unshown: { name: string; subject: string; message: string }[];
      /** What a conflict's part says, if one was refused as someone else changed it first. */
      conflict?: { part: string; message: ReactNode };
      /**
       * The parts a saveOnly tried, when it was one: only they were sent,
       * so the bar says what they didn't save, not "Nothing was saved".
       */
      only?: string[];
      /**
       * Whether a saveOnly has saved since, so "Nothing was saved" is no
       * longer true of the page, though what this Save tried still isn't.
       */
      savedSince?: boolean;
    };

/** What a save says of a part it couldn't make sense of, after "The X didn’t save: ". */
const somethingWrong = "something went wrong. Try again.";

/** The name of a save's failure that's of no one part, as when the save itself threw. */
const wholeSave = "settings";

/**
 * What the last Save said, without what it said of a part that has gone
 * since: one whose settings no part holds any more, such as an extra
 * address removed. There's nothing left of it to save, or to say, and it
 * can't come back, even if a part with its name or its settings does. Its
 * changes leave the totals. A save that threw, which is of no one part,
 * stays. Null if that leaves nothing to say.
 */
function withoutGone(outcome: SaveOutcome | null, held: ReadonlySet<string>): SaveOutcome | null {
  if (outcome?.kind !== "failed") return outcome;
  const here = (f: PartFailure) => f.name === wholeSave || f.keys.some((k) => held.has(k));
  const failures = outcome.failures.filter(here);
  if (failures.length === outcome.failures.length) return outcome;
  const names = new Set(failures.map((f) => f.name));
  const unshown = outcome.unshown.filter((u) => names.has(u.name));
  const conflict =
    outcome.conflict && names.has(outcome.conflict.part) ? outcome.conflict : undefined;
  if (failures.length === 0 && unshown.length === 0 && outcome.fix.length === 0 && !conflict) {
    return null;
  }
  const gone = outcome.failures.filter((f) => !here(f)).reduce((n, f) => n + f.count, 0);
  // A saveOnly whose own parts have all gone: what's left is what it kept
  // of an earlier Save, of which "Nothing was saved" may not be true, so
  // the bar says it as it does once a saveOnly has saved since.
  const only = outcome.only?.filter((n) => names.has(n));
  const onlyGone = outcome.only !== undefined && only?.length === 0;
  return {
    ...outcome,
    total: outcome.total - gone,
    failures,
    unshown,
    conflict,
    only: onlyGone ? undefined : only,
    ...(onlyGone ? { savedSince: true } : {}),
  };
}

/** How long "Saved 3 changes." stays in the bar. */
export const SAVED_MS = 4000;

/** How many requests one Save sends at once. */
const AT_ONCE = 4;

/** What the bar calls a part at the start of a sentence. */
function subjectOf(part: { name: string; subject?: string }): string {
  return part.subject ?? `The ${part.name}`;
}

/** edits without keys. */
function without<T extends object>(edits: T, keys: Iterable<string>): T {
  const gone = new Set(keys);
  return Object.fromEntries(Object.entries(edits).filter(([k]) => !gone.has(k))) as T;
}

function same(a: unknown, b: unknown): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b);
}

/** "3 unsaved changes", "1 change". */
export function changes(count: number, adjective = ""): string {
  return `${String(count)} ${adjective}${adjective ? " " : ""}change${count === 1 ? "" : "s"}`;
}

/** The name of a control, as its label says it, for the bar's list of what to fix. */
function nameOf(el: HTMLElement): string {
  const labelled = el.getAttribute("aria-labelledby");
  const text = labelled
    ? labelled
        .split(/\s+/)
        .map((id) => document.getElementById(id)?.textContent ?? "")
        .join(" ")
    : el instanceof HTMLInputElement ||
        el instanceof HTMLSelectElement ||
        el instanceof HTMLTextAreaElement
      ? (el.labels?.[0]?.textContent ?? el.getAttribute("aria-label") ?? "")
      : (el.getAttribute("aria-label") ?? "");
  return text.replace(/ ?not saved$/, "").trim();
}

/**
 * Marks what in a settings form isn't a setting, such as a field that adds a
 * domain to a list: what it says is wrong is no setting to fix, and Save
 * neither names it nor moves focus to it.
 */
export const notASetting = { "data-not-a-setting": "" } as const;

/**
 * The form's settings that are marked invalid, in the order they're on the
 * page: not a control inside what isn't a setting (notASetting).
 */
function invalidSettings(form: HTMLFormElement | null): HTMLElement[] {
  if (!form) return [];
  return [...form.querySelectorAll<HTMLElement>('[aria-invalid="true"]')].filter(
    (el) => !el.closest("[data-not-a-setting]"),
  );
}

/** The form's settings that are marked invalid, for the bar's list of them. */
function invalidControls(form: HTMLFormElement | null): SettingToFix[] {
  const seen = new Set<string>();
  return invalidSettings(form).flatMap((el) => {
    if (!el.id || seen.has(el.id)) return [];
    seen.add(el.id);
    return [{ id: el.id, label: nameOf(el) }];
  });
}

/** Runs each task, at most n at a time, and settles them all. */
async function settleAtMost<T>(
  tasks: (() => Promise<T>)[],
  n: number,
): Promise<PromiseSettledResult<T>[]> {
  const results: PromiseSettledResult<T>[] = new Array<PromiseSettledResult<T>>(tasks.length);
  let next = 0;
  async function worker() {
    while (next < tasks.length) {
      const i = next++;
      const task = tasks[i];
      if (!task) continue;
      try {
        results[i] = { status: "fulfilled", value: await task() };
      } catch (reason) {
        results[i] = { status: "rejected", reason };
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(n, tasks.length) }, worker));
  return results;
}

export interface SettingsFormOptions<V extends SettingValues> {
  /** What's saved now, as the queries have it. The form lays the changes over it. */
  saved: V;
  parts: SettingsPart<V>[];
  /**
   * Whether the values, with the changes laid over, can't be saved as they
   * are. Each control that can't is marked aria-invalid, with why under it,
   * so the bar can name it.
   */
  invalid?: (values: V) => boolean;
  /**
   * Whether an error is the API refusing settings, such as a 422's
   * violations, which the page says under each: if so, what it says of
   * each, else null. The bar names each setting marked invalid, and says
   * any of these the page shows nowhere, such as one about a setting it
   * has no control for.
   */
  refusal?: (error: Error) => string[] | null;
  /**
   * Once a save's last request has ended, whatever each did: the one
   * reload of what the saved parts change elsewhere.
   */
  onSettled?: () => Promise<unknown>;
  /**
   * For a setting that can be written more than one way, such as a number
   * typed as text ("030" and "30"): whether two of its values are the same,
   * so one isn't a change from the other. Otherwise they're compared as
   * they are.
   */
  sameValue?: { [K in keyof V]?: (a: V[K], b: V[K]) => boolean };
}

/**
 * A settings form's state (direction.md §3, Saving settings): what's saved,
 * with the person's changes laid over it, how many differ, and one Save
 * that sends each part that changed. Give it to a SettingsForm.
 *
 * The changes are kept, not a copy of the form, so a reload of what's saved
 * moves every setting nobody touched, and a setting put back, or reloaded
 * to the value chosen, is no longer a change.
 */
export function useSettingsForm<V extends SettingValues>({
  saved,
  parts,
  invalid = () => false,
  refusal = () => null,
  onSettled,
  sameValue,
}: SettingsFormOptions<V>) {
  const queryClient = useQueryClient();
  const [edits, setEdits] = useState<Partial<V>>({});
  const [saving, setSaving] = useState(false);
  // Whether the save under way is still asking its parts' confirm, before
  // anything is sent: the bar says "Checking 3 changes…".
  const [checking, setChecking] = useState(false);
  // How many changes the save under way sends, which may be fewer than
  // are unsaved, as for saveOnly.
  const [savingCount, setSavingCount] = useState(0);
  const [outcome, setOutcomeState] = useState<SaveOutcome | null>(null);
  // What the last Save said, as soon as it's said, before it renders: a
  // saveOnly chained onto a save reads it the moment that save ends.
  const outcomeNow = useRef<SaveOutcome | null>(null);
  const setOutcome = useCallback(
    (next: SaveOutcome | null | ((o: SaveOutcome | null) => SaveOutcome | null)) => {
      const value = typeof next === "function" ? next(outcomeNow.current) : next;
      outcomeNow.current = value;
      setOutcomeState(value);
    },
    [],
  );
  const formRef = useRef<HTMLFormElement>(null);
  // The setting that last had focus, to give it back after a save or a
  // discard takes away the button that had it.
  const lastFocused = useRef<HTMLElement | null>(null);
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const savingNow = useRef(false);
  // The save under way, which resolves true when nothing is left unsaved.
  const inFlight = useRef<Promise<boolean> | null>(null);

  useEffect(
    () => () => {
      clearTimeout(savedTimer.current);
    },
    [],
  );

  /** Whether two values of a setting are the same, as sameValue says for it. */
  const alike = <K extends keyof V & string>(key: K, a: V[K] | undefined, b: V[K]): boolean =>
    same(a, b) || (a !== undefined && (sameValue?.[key]?.(a, b) ?? false));
  const isChanged = (key: keyof V & string): boolean =>
    Object.hasOwn(edits, key) && !alike(key, edits[key], saved[key]);
  const editedKeys = Object.keys(edits) as (keyof V & string)[];
  const count = editedKeys.filter(isChanged).length;
  // Every edit is laid over, so "030" stays as typed, though it's no change.
  const values = { ...saved };
  for (const key of editedKeys) values[key] = edits[key] as V[typeof key];

  // A reload of what's saved drops each edit it has made the same, so
  // nobody's old edit comes back as a change when it moves again.
  const savedNow = JSON.stringify(saved);
  const [savedSeen, setSavedSeen] = useState(savedNow);
  if (savedSeen !== savedNow) {
    setSavedSeen(savedNow);
    const stale = editedKeys.filter((key) => !isChanged(key));
    if (stale.length > 0) setEdits((e) => without(e, stale));
  }
  // A page whose parts come and go with what it loads, such as a Team for
  // each of the Account's, can lose one with a change on it. That change
  // can't be saved, so it isn't one: it's dropped before this renders, and
  // can't come back if a part holds it again.
  const partKeys = new Set<string>(parts.flatMap((p) => p.keys));
  const orphaned = editedKeys.filter((key) => !partKeys.has(key));
  if (orphaned.length > 0) setEdits((e) => without(e, orphaned));
  // And what the last Save said of such a part goes with it, for good, as
  // soon as it has rendered, before it's painted: a part holding its
  // settings again, or with its name, is another.
  const heldNow = [...partKeys].join("\n");
  useLayoutEffect(() => {
    const held = new Set(heldNow.split("\n"));
    setOutcome((o) => withoutGone(o, held));
  }, [heldNow, outcome, setOutcome]);

  // Kept for the save, which reads them after awaiting.
  const latest = useRef({ saved, edits, parts, invalid, refusal, onSettled, count });
  // In layout, so it's current as soon as a flushSync has rendered, such
  // as at the end of a save (unsaved below).
  useLayoutEffect(() => {
    latest.current = { saved, edits, parts, invalid, refusal, onSettled, count };
  });

  const set = useCallback(
    <K extends keyof V & string>(key: K, value: V[K]) => {
      if (savingNow.current) return;
      clearTimeout(savedTimer.current);
      setOutcome(null);
      // A setting put back is no longer a change.
      setEdits((e) =>
        same(value, latest.current.saved[key]) ? without(e, [key]) : { ...e, [key]: value },
      );
    },
    [setOutcome],
  );

  /**
   * Gives focus back to the setting that last had it, or to the page's
   * heading, only if focus has been lost: it's on the page, on something
   * that has gone, or on a control of the form's that's disabled.
   */
  const restoreFocus = () => {
    const form = formRef.current;
    const active = document.activeElement;
    if (active instanceof HTMLElement && active !== document.body && active.isConnected) {
      // Anything live outside the form keeps it, such as "Leave without
      // saving?" over a stop link's Turn off, or a sidebar link someone
      // moved to while a save ran (#434).
      if (!form?.contains(active)) return;
      // Still on something of the form's, such as Save after a part failed.
      if (!active.matches(":disabled")) return;
    }
    focusLastSetting();
  };

  /** Focuses the setting that last had focus, or the page's heading. */
  const focusLastSetting = () => {
    const form = formRef.current;
    const last = lastFocused.current;
    // Not one disabled, by itself or by the form's fieldset while it saves.
    if (last?.isConnected && !last.matches(":disabled")) {
      last.focus({ preventScroll: true });
      return;
    }
    const heading = form?.closest("main")?.querySelector<HTMLElement>("h1");
    if (heading) {
      if (!heading.hasAttribute("tabindex")) heading.tabIndex = -1;
      heading.focus({ preventScroll: true });
    }
  };

  const focusFirst = (fix: SettingToFix[]) => {
    const [first] = fix;
    if (first) document.getElementById(first.id)?.focus();
  };

  const discard = () => {
    if (savingNow.current) return;
    clearTimeout(savedTimer.current);
    const n = latest.current.count;
    // At once, so the bar, and the Discard that had focus, have gone.
    flushSync(() => {
      setEdits({});
      setOutcome(n > 0 ? { kind: "discarded", count: n } : null);
    });
    restoreFocus();
  };

  /** Puts back one part's settings, to show what someone else saved. */
  const discardPart = async (name: string) => {
    const part = latest.current.parts.find((p) => p.name === name);
    if (!part) return;
    flushSync(() => {
      setEdits((e) => without(e, part.keys));
      setOutcome(null);
    });
    restoreFocus();
    // Theirs, which the cache may not have yet.
    await Promise.allSettled([
      part.queryKey && queryClient.invalidateQueries({ queryKey: part.queryKey, exact: true }),
      Promise.resolve().then(() => latest.current.onSettled?.()),
    ]);
  };

  /**
   * Sends each part that changed, at most four at once, then reloads once:
   * of only's settings, if only is given, and the rest stay unsaved.
   * clean: whether nothing is left unsaved; done: whether every change it
   * set out to send saved.
   */
  const send = async (
    only?: readonly string[],
    before: SaveOutcome | null = null,
  ): Promise<{ clean: boolean; done: boolean }> => {
    if (savingNow.current) return { clean: false, done: false };
    const now = latest.current;
    // What the bar said before, which a save its part's confirm calls off
    // puts back.
    const prior = outcomeNow.current;
    const changed = (Object.keys(now.edits) as (keyof V & string)[]).filter(
      (k) => !alike(k, now.edits[k], now.saved[k]),
    );
    const keys = only ? changed.filter((k) => only.includes(k)) : changed;
    // What stays unsaved, whatever this save does.
    const others = changed.length - keys.length;
    if (keys.length === 0) return { clean: others === 0, done: true };
    clearTimeout(savedTimer.current);
    const toSend = { ...now.saved };
    for (const key of keys) toSend[key] = now.edits[key] as V[typeof key];
    if (now.invalid(toSend)) {
      const fix = invalidControls(formRef.current);
      setOutcome({ kind: "blocked", fix });
      focusFirst(fix);
      return { clean: false, done: false };
    }
    const todo = now.parts
      .map((part) => ({ part, held: keys.filter((k) => part.keys.includes(k)) }))
      .filter(({ held }) => held.length > 0);
    savingNow.current = true;
    setSaving(true);
    setSavingCount(keys.length);
    const tried = todo.map(({ part }) => part.name);
    // The settings it sends parts of, which a failure is of if it held any:
    // by key, not name, as a part may have been renamed since, such as a
    // Team on Notifications.
    const sentKeys = new Set<string>(todo.flatMap(({ part }) => part.keys));
    // What the last Save said of parts a saveOnly doesn't touch stays said.
    const kept =
      only && before?.kind === "failed"
        ? before.failures.filter(
            (f) => !tried.includes(f.name) && !f.keys.some((k) => sentKeys.has(k)),
          )
        : [];
    // And its refusals of them: what it said the page shows nowhere, and
    // the settings it marked.
    const keptUnshown =
      only && before?.kind === "failed"
        ? before.unshown.filter((u) => kept.some((f) => f.name === u.name))
        : [];
    // A Save that sent nothing, as settings it doesn't send can't be saved:
    // what it said of them stays said, as a failed Save's does.
    const keptBlocked = only && before?.kind === "blocked" ? before : null;
    const keptFix: SettingToFix[] = keptBlocked
      ? keptBlocked.fix
      : only && before?.kind === "failed" && kept.length > 0
        ? before.fix
        : [];
    const keptFixIds = new Set(keptFix.map((c) => c.id));
    // While it saves, what the last Save said of the parts it doesn't touch,
    // and nothing of those it does.
    const during: SaveOutcome | null =
      before?.kind === "failed" && kept.length > 0
        ? { ...before, failures: kept, unshown: keptUnshown, only: undefined }
        : keptBlocked;
    let markedBefore = new Set<string>();
    if (only) {
      // Rendered first, so the marks the last Save left on what this one
      // sends have gone: what's marked then, such as a setting a saveOnly
      // doesn't send, isn't its to list, or to move focus to.
      flushSync(() => {
        setOutcome(during);
      });
      markedBefore = new Set(invalidControls(formRef.current).map((c) => c.id));
    } else {
      setOutcome(null);
    }
    const total = keys.length;
    // The settings that saved, kept here so that even a save that throws
    // says how many.
    const savedKeys = new Set<string>();
    // Whatever goes wrong, the save ends: a throw, such as from a part's
    // conflict callback, is a failed save, and the settings come back.
    try {
      const done = await sendParts();
      return { clean: done && others === 0, done };
    } catch (thrown) {
      // A last resort: each part's own callbacks fail only that part.
      console.error("A settings form's save threw:", thrown);
      flushSync(() => {
        setEdits((e) => without(e, savedKeys));
        setSaving(false);
        setOutcome({
          kind: "failed",
          saved: savedKeys.size,
          total,
          failures: [
            {
              name: wholeSave,
              subject: "The settings",
              error: new Error(somethingWrong),
              count: total - savedKeys.size,
              // Of no one part: it stays until the next change or save.
              keys: [],
              refused: null,
            },
          ],
          fix: [],
          unshown: [],
        });
      });
      restoreFocus();
      return { clean: false, done: false };
    } finally {
      savingNow.current = false;
      setChecking(false);
      setSaving(false);
      setSavingCount(0);
    }

    async function sendParts(): Promise<boolean> {
      // Each part's confirm first, one at a time, before anything is sent:
      // one called off sends nothing, and the bar goes back to what it said.
      const refusedFirst = new Map<string, Error>();
      if (todo.some(({ part }) => part.confirm)) setChecking(true);
      for (const { part } of todo) {
        if (!part.confirm) continue;
        let go: boolean;
        try {
          go = await part.confirm(toSend);
        } catch (reason) {
          refusedFirst.set(part.name, reason instanceof Error ? reason : new Error(String(reason)));
          continue;
        }
        if (!go) {
          savingNow.current = false;
          flushSync(() => {
            setChecking(false);
            setSaving(false);
            setOutcome(prior);
          });
          restoreFocus();
          return false;
        }
      }
      setChecking(false);
      // No reload that started before the save may answer after it.
      const cancel = (queryKey: QueryKey | undefined) =>
        queryKey ? queryClient.cancelQueries({ queryKey, exact: true }) : Promise.resolve();
      await Promise.all(todo.map(({ part }) => cancel(part.queryKey)));
      const results = await settleAtMost(
        todo.map(({ part }) => async () => {
          const refused = refusedFirst.get(part.name);
          if (refused) throw refused;
          const answer = await part.save(toSend);
          // Cancel, then write: a reload that started during the save may
          // have read what was saved before.
          if (part.queryKey && answer !== undefined) {
            await cancel(part.queryKey);
            queryClient.setQueryData(part.queryKey, answer);
          }
        }),
        AT_ONCE,
      );
      const failures: PartFailure[] = [];
      // What the parts that saved add to the bar's line.
      const notes: string[] = [];
      let conflict: { part: string; message: ReactNode } | undefined;
      todo.forEach(({ part, held }, i) => {
        const result = results[i];
        if (result?.status === "fulfilled") {
          for (const key of held) savedKeys.add(key);
          try {
            const note = part.savedNote?.();
            if (note) notes.push(note);
          } catch (thrown) {
            // A note that can't be read is left out: the part saved.
            console.error(`The ${part.name} part's saved note threw:`, thrown);
          }
          return;
        }
        const error =
          result?.reason instanceof Error ? result.reason : new Error(String(result?.reason));
        // A part's own callback that throws fails that part, plainly, and
        // the others keep what they did.
        try {
          const said = part.conflict?.(error);
          if (said !== undefined && said !== null && said !== false && !conflict) {
            conflict = { part: part.name, message: said };
          }
          failures.push({
            name: part.name,
            subject: subjectOf(part),
            error,
            count: held.length,
            keys: held,
            refused: now.refusal(error),
          });
        } catch (thrown) {
          console.error(`The ${part.name} part's callback threw:`, thrown);
          failures.push({
            name: part.name,
            subject: subjectOf(part),
            error: new Error(somethingWrong),
            count: held.length,
            keys: held,
            refused: null,
          });
        }
      });
      // One reload: of what the parts change elsewhere, and of a part
      // someone else changed first, to have theirs to show.
      const theirs = now.parts.find((p) => p.name === conflict?.part)?.queryKey;
      // Both, whatever either does: a reload of theirs may still be coming
      // when onSettled fails, and the decision after the save needs it in.
      // onSettled runs inside a then, so even a throw from it is one of the
      // results, not the save's.
      await Promise.allSettled([
        Promise.resolve().then(() => now.onSettled?.()),
        theirs && queryClient.invalidateQueries({ queryKey: theirs, exact: true }),
      ]);
      savingNow.current = false;
      if (failures.length === 0) {
        // At once, so the settings are enabled again to take focus back.
        // Every edit, even one that's the same as what's saved, such as
        // "030" for 30; but only what it sent, when saveOnly leaves others,
        // and what the last Save said of them.
        flushSync(() => {
          setEdits((e) => (only ? without(e, keys) : {}));
          setSaving(false);
          setOutcome(
            keptBlocked
              ? keptBlocked
              : before?.kind === "failed" && kept.length > 0
                ? {
                    ...before,
                    failures: kept,
                    unshown: keptUnshown,
                    savedSince: true,
                    // Its parts have saved: nothing of it is the bar's to say.
                    only: undefined,
                  }
                : { kind: "saved", count: total, ...(notes.length > 0 ? { notes } : {}) },
          );
        });
        if (kept.length > 0 || keptBlocked) {
          // The settings still marked as refused, now that the parts it
          // saved no longer are: of those the last Save listed.
          const fix = invalidControls(formRef.current).filter((c) => keptFixIds.has(c.id));
          setOutcome((o) => (o?.kind === "failed" || o?.kind === "blocked" ? { ...o, fix } : o));
        } else {
          savedTimer.current = setTimeout(() => {
            setOutcome((o) => (o?.kind === "saved" ? null : o));
          }, SAVED_MS);
        }
        restoreFocus();
        return true;
      }
      // Shown at once, so the settings the API refused are marked, and the
      // bar can name them.
      flushSync(() => {
        setEdits((e) => without(e, savedKeys));
        setSaving(false);
        setOutcome({
          kind: "failed",
          saved: savedKeys.size,
          total,
          ...(notes.length > 0 ? { notes } : {}),
          failures: [...failures, ...kept],
          fix: keptFix,
          unshown: keptUnshown,
          conflict,
          ...(only ? { only: tried } : {}),
        });
      });
      const refusals = failures.filter((f) => f.refused !== null);
      // A saveOnly's kept settings to fix are those still marked: not those
      // of a part it has just saved.
      const marked = refusals.length > 0 || only ? invalidControls(formRef.current) : [];
      // A saveOnly lists what the last Save listed that's still marked, and
      // what its own refusal has just marked: not every mark on the page.
      const fix = only
        ? marked.filter(
            (c) => keptFixIds.has(c.id) || (refusals.length > 0 && !markedBefore.has(c.id)),
          )
        : marked;
      // Focus goes to one only it has marked, not to one already listed.
      const fresh = fix.filter((c) => !keptFixIds.has(c.id));
      // What the API said that the page now shows nowhere, such as of a
      // setting it has no control for, goes in the bar.
      const shown = formRef.current?.textContent ?? "";
      const unshown = refusals.flatMap(({ name, subject, refused }) =>
        (refused ?? [])
          .filter((m) => !shown.includes(m))
          .map((message) => ({ name, subject, message })),
      );
      // A refusal that names no setting and says nothing the page shows
      // says the API's own message.
      if (fix.length === 0) {
        for (const { name, subject, error } of refusals) {
          if (!unshown.some((u) => u.name === name)) {
            unshown.push({ name, subject, message: error.message });
          }
        }
      }
      setOutcome((o) =>
        o?.kind === "failed" ? { ...o, fix, unshown: [...unshown, ...keptUnshown] } : o,
      );
      if (fresh.length > 0) focusFirst(fresh);
      else restoreFocus();
      return false;
    }
  };

  /**
   * Makes run the save under way, which ways out wait for, from now until
   * it ends. One save runs at a time: start and saveOnly start one only
   * when none is under way, and saveOnlyAfterSave chains onto it.
   */
  const track = (run: () => Promise<{ clean: boolean; done: boolean }>) => {
    let mine: Promise<boolean> | null = null;
    // Cleared before whoever started it hears how it ended, unless a save
    // chained onto it has taken its place (saveOnlyAfterSave).
    const running = run().finally(() => {
      if (inFlight.current === mine) inFlight.current = null;
    });
    mine = running.then((r) => r.clean);
    inFlight.current = mine;
    return running;
  };

  const start = (only?: readonly string[], before: SaveOutcome | null = null) => {
    if (inFlight.current) return null;
    return track(() => send(only, before));
  };

  /** Sends each part that changed. True when nothing is left unsaved. */
  const save = (): Promise<boolean> => start()?.then((r) => r.clean) ?? Promise.resolve(false);

  /**
   * Makes these changes and saves only them, leaving every other change
   * unsaved, and what the last Save said of other parts, as for a dialog
   * that confirms one change at once, such as an email's stop link. True
   * when each of them saved, or none was a change; false if one didn't, or
   * another save is under way, when it changes nothing.
   */
  const saveOnly = (changes: Partial<V>): Promise<boolean> => {
    if (inFlight.current || savingNow.current) return Promise.resolve(false);
    return track(() => sendOnly(changes)).then((r) => r.done);
  };

  /**
   * saveOnly, once the save under way, if one is, has ended. It becomes the
   * save under way at once, so a way out that comes, or came, during the
   * other waits for it too, whichever was pressed first, and asks if it
   * fails. As for a stop link's Turn off pressed during a Save.
   */
  const saveOnlyAfterSave = (changes: Partial<V>): Promise<boolean> => {
    const ahead = inFlight.current;
    if (!ahead) return saveOnly(changes);
    const ended = () => undefined;
    return track(() => ahead.then(ended, ended).then(() => sendOnly(changes))).then((r) => r.done);
  };

  /** Makes these changes, and sends only them: saveOnly's work. */
  const sendOnly = (changes: Partial<V>) => {
    const before = outcomeNow.current;
    const keys = Object.keys(changes) as (keyof V & string)[];
    // send clears "Saved 3 changes." once it has something to send: with
    // nothing, the bar keeps saying it, and its timer still takes it away.
    // Rendered first, so the save has them.
    flushSync(() => {
      setEdits((e) => {
        let next = e;
        for (const key of keys) {
          const value = changes[key] as V[typeof key];
          next = same(value, latest.current.saved[key])
            ? without(next, [key])
            : { ...next, [key]: value };
        }
        return next;
      });
    });
    return send(keys, before);
  };

  /**
   * The save under way, if one is, which resolves true when nothing is
   * left unsaved; else null. A way out waits for it, rather than asking
   * about changes that may be about to save.
   */
  const afterSave = useCallback((): Promise<boolean> | null => inFlight.current, []);

  /**
   * How many settings differ from what's saved, as last rendered, for a
   * save's end: a reload of theirs after a conflict can leave none.
   */
  const unsaved = useCallback(() => latest.current.count, []);

  /**
   * Why a part didn't save in the last Save, if it didn't: by its settings,
   * so a part renamed since, such as a Team on Notifications, is still the
   * one that failed.
   */
  const errorOf = (name: string): Error | null => {
    if (outcome?.kind !== "failed") return null;
    const keys = new Set<string>(parts.find((p) => p.name === name)?.keys ?? []);
    return (
      outcome.failures.find((f) => f.name === name || f.keys.some((k) => keys.has(k)))?.error ??
      null
    );
  };

  /** The form element, for the SettingsForm's ref. */
  const attach = useCallback((el: HTMLFormElement | null) => {
    formRef.current = el;
  }, []);
  /** Notes the setting that has focus, to give it back after a save or a discard. */
  const noteFocus = useCallback((el: HTMLElement) => {
    lastFocused.current = el;
  }, []);
  /** The first of the form's settings that can't be saved as it is. */
  const firstInvalid = (): HTMLElement | null => invalidSettings(formRef.current)[0] ?? null;

  return {
    values,
    set,
    isChanged,
    count,
    saving,
    checking,
    savingCount,
    outcome,
    errorOf,
    save,
    saveOnly,
    saveOnlyAfterSave,
    discard,
    discardPart,
    attach,
    noteFocus,
    firstInvalid,
    focusLastSetting,
    afterSave,
    unsaved,
  };
}

export type SettingsFormState = ReturnType<typeof useSettingsForm>;

/**
 * Asks every settings form with unsaved changes whether to leave, for a
 * way out the router doesn't see, such as Sign out, which ends the
 * session before it navigates.
 */
export class LeaveGuards {
  private readonly asks = new Set<() => Promise<boolean>>();

  /** Adds a form's question; returns how to take it away. */
  add(ask: () => Promise<boolean>): () => void {
    this.asks.add(ask);
    return () => {
      this.asks.delete(ask);
    };
  }

  /** Whether to go: true once every form with changes has been answered so. */
  async confirm(): Promise<boolean> {
    for (const ask of this.asks) {
      if (!(await ask())) return false;
    }
    return true;
  }
}

/** The shell's LeaveGuards, which Sign out asks. */
export const LeaveGuardsContext = createContext<LeaveGuards | null>(null);
