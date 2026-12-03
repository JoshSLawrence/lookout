import { useBlocker, useRouter } from "@tanstack/react-router";
import {
  use,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { LeaveDialog } from "./LeaveDialog";
import { SaveBar, type SaveBarProblem } from "./SaveBar";
import {
  LeaveGuardsContext,
  changes,
  type SaveOutcome,
  type SettingToFix,
  type useSettingsForm,
} from "./useSettingsForm";
import { cx, linkStyles } from "./styles";

/** What a SettingsForm needs of useSettingsForm's state, whatever its settings. */
type SettingsFormControl = Pick<
  ReturnType<typeof useSettingsForm>,
  | "count"
  | "saving"
  | "checking"
  | "savingCount"
  | "outcome"
  | "save"
  | "discard"
  | "discardPart"
  | "attach"
  | "noteFocus"
  | "firstInvalid"
  | "focusLastSetting"
  | "afterSave"
  | "unsaved"
>;

function needs(n: number) {
  return `${String(n)} ${n === 1 ? "setting needs" : "settings need"} fixing before this can save.`;
}

/** A link to each setting that can't be saved as it is, by its label. */
function FixLinks({ fix }: { fix: SettingToFix[] }) {
  return (
    <ul className="mt-0.5 flex flex-wrap gap-x-3" aria-label="Settings to fix">
      {fix.map(({ id, label }) => (
        <li key={id}>
          <a
            href={`#${id}`}
            className={linkStyles}
            onClick={(e) => {
              e.preventDefault();
              document.getElementById(id)?.focus();
            }}
          >
            {label}
          </a>
        </li>
      ))}
    </ul>
  );
}

/** What the bar says above its row about the last Save, if anything. */
function problemOf(outcome: SaveOutcome | null, count: number): SaveBarProblem | undefined {
  if (outcome?.kind === "blocked") {
    return {
      tone: "danger",
      title: needs(outcome.fix.length),
      children: <FixLinks fix={outcome.fix} />,
    };
  }
  if (outcome?.kind !== "failed") return undefined;
  if (outcome.conflict) {
    return {
      tone: "warning",
      title: outcome.conflict.message,
      children: (
        <p>
          {count === 0
            ? "What they saved matches your changes, so nothing is left to save."
            : `Your ${changes(count)} ${count === 1 ? "wasn’t" : "weren’t"} saved. Discard yours to see theirs, then change what you still need.`}
        </p>
      ),
    };
  }
  const reasons = outcome.failures.filter((f) => f.refused === null);
  const { fix, unshown } = outcome;
  // Only settings to fix, each marked with why: the bar names them.
  if (outcome.saved === 0 && reasons.length === 0 && unshown.length === 0) {
    return {
      tone: "danger",
      title: needs(outcome.fix.length),
      children: <FixLinks fix={outcome.fix} />,
    };
  }
  return {
    tone: "danger",
    title:
      outcome.saved > 0
        ? `Saved ${String(outcome.saved)} of ${changes(outcome.total)}.`
        : "Nothing was saved.",
    children: (
      <>
        {outcome.saved > 0 && outcome.notes?.map((note) => <p key={note}>{note}</p>)}
        {reasons.map((f) => (
          <p key={f.name}>
            {f.subject} didn’t save: {f.error.message}
          </p>
        ))}
        {unshown.map(({ name, subject, message }) => (
          <p key={`${name} ${message}`}>
            {subject} didn’t save: {message}
          </p>
        ))}
        {fix.length > 0 && (
          <>
            <p>{needs(fix.length)}</p>
            <FixLinks fix={fix} />
          </>
        )}
        {outcome.saved === 0 && <p>Your changes are still here.</p>}
      </>
    ),
  };
}

/**
 * A page's or a tab's settings, as one form with one save bar (direction.md
 * §3, Saving settings). Give it useSettingsForm's state. Nothing applies
 * until Save; Discard puts every setting back. While something is saving,
 * every setting inside is disabled, so a second save can't start.
 *
 * Leaving it with changes unsaved asks first: a link, another tab of the
 * page, Back, Forward and Sign out open "Leave without saving?", and
 * closing or reloading the browser tab gets the browser's own question.
 * One while a save is under way opens it at once, saying it's saving,
 * and it's decided once the save ends. Going to sign-in because the
 * session has ended doesn't ask: nothing could save them.
 */
export function SettingsForm({
  form,
  label,
  place = label,
  className,
  children,
}: {
  form: SettingsFormControl;
  /** The form's accessible name, such as "Organization defaults". */
  label: string;
  /** Where the changes are, in the question on leaving: "on Organization defaults". */
  place?: string;
  className?: string;
  children: ReactNode;
}) {
  const { count, saving, checking, savingCount, outcome, attach } = form;
  const messageId = useId();
  const dirty = count > 0;

  // The question on leaving. Every way out that comes while it's open waits
  // for the same answer.
  const router = useRouter();
  const [asking, setAsking] = useState(false);
  const [leaveSaving, setLeaveSaving] = useState(false);
  // Whether ways out are waiting for the question's answer.
  const [grouped, setGrouped] = useState(false);
  const waiting = useRef<Waiter[]>([]);
  // The history entry the form is on, from when the question opened.
  const formEntry = useRef<number | undefined>(undefined);
  // While the form takes the browser back to its own entry, that move
  // isn't a way out.
  const returning = useRef(false);
  const focusAfterQuestion = useRef<HTMLElement | null>(null);
  // Whether Save and leave stayed, as it didn't save: focus goes back into
  // the form, to the setting that last had it, if none can't be saved.
  const stayedAfterSave = useRef(false);
  // What had focus as the question opened, such as a link in the drawer.
  const opener = useRef<Element | null>(null);
  // Whether the form is still on the page: once it's gone, nothing it left
  // waiting may decide, schedule, or move the browser (#388).
  const mounted = useRef(false);
  const dirtyRef = useRef(dirty);
  useLayoutEffect(() => {
    dirtyRef.current = dirty;
  });

  /**
   * Joins the group of ways out waiting for the question's answer, opening
   * it if it isn't open. Resolves true to block. A move through the history
   * (Back, Forward) is never blocked: the browser has already moved, and
   * the history would undo it relative to where it thinks the browser is,
   * which a second Back while the question is open makes wrong (#388). So
   * the form puts the browser back itself, then lets the move through to
   * the entry it's on.
   */
  const wait = useCallback(
    (through: WayOut) =>
      new Promise<boolean>((resolve) => {
        if (waiting.current.length === 0) {
          formEntry.current = indexOf(router.history.location.state);
          setGrouped(true);
          setAsking(true);
        }
        waiting.current.push({ through, resolve });
      }),
    [router],
  );
  const { afterSave, unsaved } = form;
  // Decisions waiting for what a save reloaded to render, each its own, so
  // one can't cancel another's; all cleared as the form goes.
  const reloadTimers = useRef(new Set<ReturnType<typeof setTimeout>>());
  /**
   * Runs decide once what a save just reloaded has rendered. TanStack Query
   * tells components about new data on a timer of its own, set as the data
   * came, during the save, so a page whose saved values come from a query
   * in a parent, as Defaults' do, renders them only after that. This
   * timer, set after it, runs after that render has committed, so
   * unsaved() is current.
   */
  const afterReload = useCallback((decide: () => void) => {
    if (!mounted.current) return;
    const timers = reloadTimers.current;
    const timer = setTimeout(() => {
      timers.delete(timer);
      decide();
    }, 0);
    timers.add(timer);
  }, []);
  useEffect(() => {
    const timers = reloadTimers.current;
    return () => {
      for (const timer of timers) clearTimeout(timer);
      timers.clear();
    };
  }, []);
  // The latest answer, for the question that answers itself (below).
  const answerRef = useRef<(leave: boolean) => Promise<void>>(() => Promise.resolve());
  /**
   * Whether to block a way out. Every way out joins one group, settled by
   * the question's one answer (answer below), so two can't race. While a
   * save is under way, the question opens at once, saying so, and with
   * only Keep editing to press until it ends: if everything saved, the
   * group goes, as leaving does, as the question answers itself once
   * nothing is unsaved; if not, the question stays, saying why (#417).
   * With nothing unsaved, as late in a save whose parts have all answered
   * and only its reload is left, it doesn't ask: it goes once the save
   * ends, unless that left something unsaved, as a link then does.
   */
  const shouldBlock = useCallback(
    (through: WayOut): Promise<boolean> => {
      if (waiting.current.length > 0 || dirtyRef.current) return wait(through);
      const saving = afterSave();
      if (!saving) return Promise.resolve(false);
      return saving.then(() => (dirtyRef.current ? wait(through) : false));
    },
    [wait, afterSave],
  );
  const ask = useCallback(() => shouldBlock("sign out").then((block) => !block), [shouldBlock]);

  /**
   * Puts the browser back on the form's entry, if a move through the
   * history took it away. False if it couldn't be sure it got there.
   */
  const returnToForm = async (): Promise<boolean> => {
    // Gone, the browser is wherever the page went: not the form's to move.
    if (!mounted.current) return true;
    const target = formEntry.current;
    const now = indexOf(window.history.state);
    if (target === undefined || now === undefined || now === target) return true;
    returning.current = true;
    const arrived = await new Promise<boolean>((resolve) => {
      const done = (ok: boolean) => {
        window.removeEventListener("popstate", onPop);
        clearTimeout(timer);
        resolve(ok);
      };
      const onPop = () => {
        done(true);
      };
      // In case the browser can't go there, so nothing waits for good.
      const timer = setTimeout(() => {
        done(false);
      }, 2000);
      window.addEventListener("popstate", onPop);
      window.history.go(target - now);
    });
    returning.current = false;
    return arrived;
  };

  /**
   * Which Save and leave is the question's: an answer, whoever gives it,
   * makes any before it stale, so it can't answer a later question.
   */
  const leaveToken = useRef(0);
  /** Whether the form has gone, read afresh, as after an await. */
  const gone = () => !mounted.current;
  /** Settles every way out waiting, with leave or stay. */
  const answer = async (leave: boolean) => {
    leaveToken.current++;
    if (!mounted.current) return;
    const waiters = waiting.current;
    waiting.current = [];
    setAsking(false);
    setGrouped(false);
    if (leave) {
      // A link, then Back or Forward under the same question: Back is the
      // later intent, and the browser is already there, so it goes, and the
      // link doesn't. Letting both through would push the link's entry on
      // top of the one Back reached, leaving the URL and the page apart.
      const historyMoved = waiters.some((w) => w.through === "history");
      for (const { through, resolve } of waiters) resolve(through === "link" && historyMoved);
      return;
    }
    // Staying, the browser comes back first, so every move through the
    // history then lands on the form's entry. If it didn't get there,
    // nothing moves, and the same ways out wait on the question again, so
    // the page stays on the form, with the changes, and the person chooses
    // again: Discard changes then goes where the browser is.
    const returned = await returnToForm();
    // Gone while it waited, such as on the session ending: the gone form's
    // queue would never settle them, so each goes, as on unmounting (#434).
    if (gone()) {
      for (const { resolve } of waiters) resolve(false);
      return;
    }
    if (!returned) {
      waiting.current = [...waiters, ...waiting.current];
      setGrouped(true);
      setAsking(true);
      return;
    }
    for (const { through, resolve } of waiters) resolve(through !== "history");
  };
  useEffect(() => {
    answerRef.current = answer;
  });
  /** What a Save and leave left for the question's close, if it's answered otherwise. */
  const forgetLeave = () => {
    focusAfterQuestion.current = null;
    stayedAfterSave.current = false;
  };

  // A group of ways out still waiting as the form goes, on the question or
  // on a save, such as on the session ending, is let through: nothing
  // blocks.
  useEffect(() => {
    const tokens = leaveToken;
    mounted.current = true;
    return () => {
      mounted.current = false;
      // What a Save and leave still had to decide is the gone form's.
      tokens.current++;
      const waiters = waiting.current;
      waiting.current = [];
      for (const { resolve } of waiters) resolve(false);
    };
  }, []);

  useBlocker({
    shouldBlockFn: useCallback(
      async ({ current, next, action }: { current: Place; next: Place; action: string }) => {
        if (returning.current) return false;
        // Nothing unsaved, no save under way that might leave some, and no
        // ways out waiting on one, which this one joins.
        if (!dirtyRef.current && !afterSave() && waiting.current.length === 0) return false;
        // The session ended, or Sign out has already asked.
        if (next.pathname === "/sign-in") return false;
        // A link within the view, such as to one of its cards.
        if (
          next.pathname === current.pathname &&
          JSON.stringify(next.search) === JSON.stringify(current.search)
        ) {
          return false;
        }
        return shouldBlock(action === "PUSH" || action === "REPLACE" ? "link" : "history");
      },
      [shouldBlock, afterSave],
    ),
    enableBeforeUnload: dirty,
    // On while ways out wait for an answer, even with nothing unsaved, as
    // after a conflict whose reload matched every change, until it comes.
    disabled: !dirty && !grouped,
  });

  // Sign out ends the session before it navigates, so it asks first.
  const guards = use(LeaveGuardsContext);
  useEffect(
    () => guards?.add(() => (dirtyRef.current || afterSave() ? ask() : Promise.resolve(true))),
    [guards, ask, afterSave],
  );

  // What the question says of a save it didn't start, from the bar: that
  // it's saving, then, if it failed, why, as the bar behind it does, until
  // it closes.
  const busy = saving && !leaveSaving;
  const [wasBusy, setWasBusy] = useState(false);
  const [busyFailed, setBusyFailed] = useState<string | null>(null);
  if (asking && busy !== wasBusy) {
    setWasBusy(busy);
    setBusyFailed(busy ? null : failureLine(outcome));
  } else if (!asking && (wasBusy || busyFailed !== null)) {
    setWasBusy(false);
    setBusyFailed(null);
  }
  const questionStatus =
    asking && busy
      ? {
          text: `${checking ? "Checking" : "Saving"} your change${savingCount === 1 ? "" : "s"}…`,
          failed: false,
        }
      : busyFailed !== null
        ? { text: busyFailed, failed: true }
        : undefined;

  const announcement = saving
    ? `${checking ? "Checking" : "Saving"} ${changes(savingCount)}…`
    : outcome?.kind === "saved"
      ? [`Saved ${changes(outcome.count)}.`, ...(outcome.notes ?? [])].join(" ")
      : outcome?.kind === "discarded"
        ? `Discarded ${changes(outcome.count)}.`
        : dirty
          ? changes(count, "unsaved")
          : "";
  const conflict = outcome?.kind === "failed" ? outcome.conflict : undefined;
  // A conflict stays in view even with nothing left unsaved, after its
  // reload of theirs matched every change, so its reason is seen. Any other
  // failed save goes with the last change, such as when a reload shows what
  // the person chose.
  const showBar = dirty || saving || outcome?.kind === "saved" || conflict !== undefined;

  // An open question about nothing answers itself, as there's nothing to
  // lose by leaving: as when a save from the bar saved every change, or
  // what it reloaded matches them. It answers once that has rendered and
  // the save has ended, so a way out that comes as it ends, such as a
  // second link, joins the group it lets go, and goes last.
  useEffect(() => {
    if (!asking || dirty || leaveSaving || saving) return;
    afterReload(() => {
      if (waiting.current.length > 0 && unsaved() === 0 && !afterSave()) {
        void answerRef.current(true);
      }
    });
  }, [asking, dirty, leaveSaving, saving, afterReload, unsaved, afterSave]);

  return (
    <>
      <form
        ref={attach}
        noValidate
        aria-label={label}
        className={className}
        onSubmit={(e) => {
          e.preventDefault();
          // Only its own submit: React carries one from a form inside it in
          // its tree, such as a Dialog's through its portal, up to it.
          if (e.target !== e.currentTarget) return;
          void form.save();
        }}
        onFocus={(e) => {
          // The setting that last had focus, which gets it back after a
          // save or a discard takes the bar's buttons away.
          if (e.target instanceof HTMLElement && !e.target.closest("[data-save-bar]")) {
            form.noteFocus(e.target);
          }
        }}
      >
        <fieldset
          disabled={saving}
          // The 20px above the bar, while it shows, which is the form's:
          // a margin of the bar's own would keep it from showing whole
          // as soon as the form has shown its height (SaveBar).
          className={cx("mx-0 mt-0 min-w-0 border-0 p-0", showBar ? "mb-5" : "mb-0")}
        >
          {children}
        </fieldset>
        {/* In the page while there's nothing to say, so the first change is heard. */}
        <p role="status" className="sr-only">
          {announcement}
        </p>
        {showBar && (
          <SaveBar
            // While it saves, how many it's saving, as a reload of what it
            // saved takes them out of the count.
            count={saving ? savingCount : count}
            saving={saving}
            checking={checking}
            saved={outcome?.kind === "saved" ? outcome.count : undefined}
            savedNote={outcome?.kind === "saved" ? outcome.notes?.join(" ") : undefined}
            problem={problemOf(outcome, count)}
            conflict={conflict !== undefined}
            onDiscard={form.discard}
            onDiscardTheirs={() => {
              if (conflict) void form.discardPart(conflict.part);
            }}
            messageId={messageId}
          />
        )}
      </form>
      <LeaveDialog
        open={asking}
        count={count}
        place={place}
        saving={leaveSaving}
        // A save it didn't start, from the bar: its answer is decided on
        // what that save leaves.
        busy={busy}
        status={questionStatus}
        onOpen={() => {
          // What has focus as it opens, such as a setting the API refused
          // that a save gave focus to, gets it back, as it closes.
          opener.current = document.activeElement;
        }}
        onDiscard={() => {
          form.discard();
          forgetLeave();
          void answer(true);
        }}
        onKeep={() => {
          forgetLeave();
          // A save from the bar that failed under the question: focus goes
          // to the first setting it left to fix, as after any save, if any.
          if (busyFailed !== null) focusAfterQuestion.current = form.firstInvalid();
          void answer(false);
        }}
        onSave={() => {
          const token = ++leaveToken.current;
          // Whether this Save and leave is still the question's to answer.
          const live = () => leaveToken.current === token;
          setLeaveSaving(true);
          // What it says now is of this save, in the bar.
          setBusyFailed(null);
          /**
           * Decides once its own save has ended: saved, or with nothing left
           * unsaved, as after a conflict whose reload of theirs matched
           * every change, it goes, as a held Back does. Otherwise it stays,
           * the question closes, and the bar says why; focus goes to the
           * first setting that can't be saved, if one can't.
           */
          const decide = (saved: boolean) => {
            if (!live()) return;
            setLeaveSaving(false);
            const leave = saved || unsaved() === 0;
            focusAfterQuestion.current = leave ? null : form.firstInvalid();
            stayedAfterSave.current = !leave;
            void answer(leave);
          };
          void form.save().then((saved) => {
            if (!live()) return;
            afterReload(() => {
              decide(saved);
            });
          });
        }}
        onCloseAutoFocus={(event) => {
          const target = focusAfterQuestion.current;
          focusAfterQuestion.current = null;
          const from = opener.current;
          opener.current = null;
          const stayed = stayedAfterSave.current;
          stayedAfterSave.current = false;
          if (target?.isConnected) {
            event.preventDefault();
            target.focus();
          } else if (
            stayed ||
            !(from instanceof HTMLElement) ||
            from === document.body ||
            !from.isConnected
          ) {
            // Save and leave didn't save, or what opened it has gone, such
            // as a link in the drawer, which closed: focus goes back to the
            // setting that last had it, by the bar that says why.
            event.preventDefault();
            form.focusLastSetting();
          } else {
            // Back to what had focus as it opened, as the question has no
            // trigger for Radix to give focus back to; if that can't take
            // it, such as a setting disabled while a save runs, to the
            // setting that last had it, or the page's heading.
            event.preventDefault();
            from.focus({ preventScroll: true });
            if (document.activeElement !== from) form.focusLastSetting();
          }
        }}
      />
    </>
  );
}

/** What the last save didn't save, in the bar's words, if it failed. */
function failureLine(outcome: SaveOutcome | null): string | null {
  if (outcome?.kind !== "failed") return null;
  const line = outcome.failures
    .map((f) => `${f.subject} didn’t save: ${f.error.message}`)
    .join(" ");
  return line === "" ? null : line;
}

/** A way out waiting for the question's answer, which resolves true to block it. */
interface Waiter {
  through: WayOut;
  resolve: (block: boolean) => void;
}

/** How a way out comes: a link (a push), Back or Forward, or Sign out. */
type WayOut = "link" | "history" | "sign out";

/** A history entry's number, as the router keeps it in its state. */
function indexOf(state: unknown): number | undefined {
  const index = (state as { __TSR_index?: unknown } | null)?.__TSR_index;
  return typeof index === "number" ? index : undefined;
}

/** The part of a router location the guard compares. */
interface Place {
  pathname: string;
  search: unknown;
}
