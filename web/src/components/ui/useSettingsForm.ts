import { createContext, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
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
  keys: readonly (keyof V & string)[];
  /**
   * Sends it, built from values: what's saved now with every change laid
   * over it, so it never sends back an old value of a setting nobody
   * touched. It should put what the API answers in the cache, so the form
   * shows it once the changes are gone.
   */
  save: (values: V) => Promise<unknown>;
  /**
   * Whether an error means someone else changed it first, and if so what
   * to say: the form offers to discard the changes and show theirs, and
   * doesn't merge.
   */
  conflict?: (error: Error) => ReactNode;
}

/** A control that can't be saved as it is, for the bar's list of them. */
export interface SettingToFix {
  id: string;
  label: string;
}

/** A part that didn't save, and why. */
export interface PartFailure {
  name: string;
  error: Error;
  /** How many of the changes it held. */
  count: number;
}

/** What the last press of Save or Discard did, until the next change. */
export type SaveOutcome =
  | { kind: "saved"; count: number }
  | { kind: "discarded"; count: number }
  /** Nothing was sent: these settings can't be saved yet. */
  | { kind: "blocked"; fix: SettingToFix[] }
  | {
      kind: "failed";
      /** How many changes saved, and how many there were. */
      saved: number;
      total: number;
      failures: PartFailure[];
      /** The settings the API refused, as the form marks them once it has shown why. */
      fix: SettingToFix[];
      /** What a conflict's part says, if one was refused as someone else changed it first. */
      conflict?: { part: string; message: ReactNode };
    };

/** How long "Saved 3 changes." stays in the bar. */
export const SAVED_MS = 4000;

/** How many requests one Save sends at once. */
const AT_ONCE = 4;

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

/** The form's controls that are marked invalid, in the order they're on the page. */
function invalidControls(form: HTMLFormElement | null): SettingToFix[] {
  if (!form) return [];
  const seen = new Set<string>();
  return [...form.querySelectorAll<HTMLElement>('[aria-invalid="true"]')].flatMap((el) => {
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
   * Whether an error is the API refusing settings it says why about under
   * each, such as a 422's violations, rather than one to say in the bar.
   */
  refusesSettings?: (error: Error) => boolean;
  /**
   * Once a save's last request has ended, whatever each did: the one
   * reload of what the saved parts change elsewhere.
   */
  onSettled?: () => Promise<unknown>;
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
  refusesSettings = () => false,
  onSettled,
}: SettingsFormOptions<V>) {
  const [edits, setEdits] = useState<Partial<V>>({});
  const [saving, setSaving] = useState(false);
  const [outcome, setOutcome] = useState<SaveOutcome | null>(null);
  const formRef = useRef<HTMLFormElement>(null);
  // The setting that last had focus, to give it back after a save or a
  // discard takes away the button that had it.
  const lastFocused = useRef<HTMLElement | null>(null);
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const savingNow = useRef(false);

  useEffect(
    () => () => {
      clearTimeout(savedTimer.current);
    },
    [],
  );

  const isChanged = (key: keyof V & string): boolean =>
    Object.hasOwn(edits, key) && !same(edits[key], saved[key]);
  const changedKeys = (Object.keys(edits) as (keyof V & string)[]).filter(isChanged);
  const count = changedKeys.length;
  const values = { ...saved };
  for (const key of changedKeys) values[key] = edits[key] as V[typeof key];

  // Kept for the save, which reads them after awaiting.
  const latest = useRef({ saved, edits, parts, invalid, refusesSettings, onSettled, count });
  useEffect(() => {
    latest.current = { saved, edits, parts, invalid, refusesSettings, onSettled, count };
  });

  const set = useCallback(<K extends keyof V & string>(key: K, value: V[K]) => {
    if (savingNow.current) return;
    clearTimeout(savedTimer.current);
    setOutcome(null);
    // A setting put back is no longer a change.
    setEdits((e) =>
      same(value, latest.current.saved[key]) ? without(e, [key]) : { ...e, [key]: value },
    );
  }, []);

  /** Gives focus back to the setting that last had it, or to the page's heading. */
  const restoreFocus = () => {
    const form = formRef.current;
    const active = document.activeElement;
    // Still on something of the form's, such as Save after a part failed.
    if (active instanceof HTMLElement && active !== document.body && form?.contains(active)) {
      if (!(active instanceof HTMLButtonElement && active.disabled)) return;
    }
    const last = lastFocused.current;
    if (last?.isConnected && !(last as HTMLInputElement).disabled) {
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
    await latest.current.onSettled?.().catch(() => undefined);
  };

  /**
   * Sends each part that changed, at most four at once, then reloads once.
   * True when nothing is left unsaved.
   */
  const save = async (): Promise<boolean> => {
    if (savingNow.current) return false;
    const now = latest.current;
    if (now.count === 0) return true;
    clearTimeout(savedTimer.current);
    const keys = (Object.keys(now.edits) as (keyof V & string)[]).filter(
      (k) => !same(now.edits[k], now.saved[k]),
    );
    const toSend = { ...now.saved };
    for (const key of keys) toSend[key] = now.edits[key] as V[typeof key];
    if (now.invalid(toSend)) {
      const fix = invalidControls(formRef.current);
      setOutcome({ kind: "blocked", fix });
      focusFirst(fix);
      return false;
    }
    const todo = now.parts
      .map((part) => ({ part, held: keys.filter((k) => part.keys.includes(k)) }))
      .filter(({ held }) => held.length > 0);
    savingNow.current = true;
    setSaving(true);
    setOutcome(null);
    const results = await settleAtMost(
      todo.map(
        ({ part }) =>
          () =>
            part.save(toSend),
      ),
      AT_ONCE,
    );
    const savedKeys = new Set<string>();
    const failures: PartFailure[] = [];
    let conflict: { part: string; message: ReactNode } | undefined;
    todo.forEach(({ part, held }, i) => {
      const result = results[i];
      if (result?.status === "fulfilled") {
        for (const key of held) savedKeys.add(key);
        return;
      }
      const error =
        result?.reason instanceof Error ? result.reason : new Error(String(result?.reason));
      const said = part.conflict?.(error);
      if (said !== undefined && said !== null && said !== false && !conflict) {
        conflict = { part: part.name, message: said };
      }
      failures.push({ name: part.name, error, count: held.length });
    });
    await now.onSettled?.().catch(() => undefined);
    savingNow.current = false;
    const total = keys.length;
    if (failures.length === 0) {
      // At once, so the settings are enabled again to take focus back.
      flushSync(() => {
        setEdits({});
        setSaving(false);
        setOutcome({ kind: "saved", count: total });
      });
      savedTimer.current = setTimeout(() => {
        setOutcome((o) => (o?.kind === "saved" ? null : o));
      }, SAVED_MS);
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
        failures,
        fix: [],
        conflict,
      });
    });
    const refused = failures.some((f) => latest.current.refusesSettings(f.error));
    const fix = refused ? invalidControls(formRef.current) : [];
    if (fix.length > 0) {
      setOutcome((o) => (o?.kind === "failed" ? { ...o, fix } : o));
      focusFirst(fix);
    } else {
      restoreFocus();
    }
    return false;
  };

  /** Why a part didn't save in the last Save, if it didn't. */
  const errorOf = (name: string): Error | null =>
    outcome?.kind === "failed"
      ? (outcome.failures.find((f) => f.name === name)?.error ?? null)
      : null;

  /** The form element, for the SettingsForm's ref. */
  const attach = useCallback((el: HTMLFormElement | null) => {
    formRef.current = el;
  }, []);
  /** Notes the setting that has focus, to give it back after a save or a discard. */
  const noteFocus = useCallback((el: HTMLElement) => {
    lastFocused.current = el;
  }, []);
  /** The first of the form's settings that can't be saved as it is. */
  const firstInvalid = (): HTMLElement | null =>
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]') ?? null;

  return {
    values,
    set,
    isChanged,
    count,
    saving,
    outcome,
    errorOf,
    save,
    discard,
    discardPart,
    refusesSettings,
    attach,
    noteFocus,
    firstInvalid,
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
