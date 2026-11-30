import { useBlocker } from "@tanstack/react-router";
import { use, useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";

import { LeaveDialog } from "./LeaveDialog";
import { SaveBar, type SaveBarProblem } from "./SaveBar";
import {
  LeaveGuardsContext,
  changes,
  type SaveOutcome,
  type SettingToFix,
  type useSettingsForm,
} from "./useSettingsForm";
import { linkStyles } from "./styles";

/** What a SettingsForm needs of useSettingsForm's state, whatever its settings. */
type SettingsFormControl = Pick<
  ReturnType<typeof useSettingsForm>,
  | "count"
  | "saving"
  | "outcome"
  | "save"
  | "discard"
  | "discardPart"
  | "refusesSettings"
  | "attach"
  | "noteFocus"
  | "firstInvalid"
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
function problemOf(
  outcome: SaveOutcome | null,
  count: number,
  refuses: (error: Error) => boolean,
): SaveBarProblem | undefined {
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
          Your {changes(count)} {count === 1 ? "wasn’t" : "weren’t"} saved. Discard yours to see
          theirs, then change what you still need.
        </p>
      ),
    };
  }
  const reasons = outcome.failures.filter((f) => !refuses(f.error));
  const refused = outcome.failures.length > reasons.length;
  if (outcome.saved === 0 && reasons.length === 0) {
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
        {reasons.map((f) => (
          <p key={f.name}>
            The {f.name} didn’t save: {f.error.message}
          </p>
        ))}
        {refused && (
          <>
            <p>{needs(outcome.fix.length)}</p>
            <FixLinks fix={outcome.fix} />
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
 * Going to sign-in because the session has ended doesn't ask: nothing
 * could save them.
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
  const { count, saving, outcome, attach } = form;
  const messageId = useId();
  const dirty = count > 0;

  // The question on leaving: whoever asked it waits for the answer.
  const [asking, setAsking] = useState(false);
  const [leaveSaving, setLeaveSaving] = useState(false);
  const answerRef = useRef<((leave: boolean) => void) | null>(null);
  const focusAfterQuestion = useRef<HTMLElement | null>(null);
  const dirtyRef = useRef(dirty);
  useEffect(() => {
    dirtyRef.current = dirty;
  });

  const ask = useCallback(() => {
    // One question at a time: a second way out while it's open stays.
    if (answerRef.current) return Promise.resolve(false);
    return new Promise<boolean>((resolve) => {
      answerRef.current = resolve;
      setAsking(true);
    });
  }, []);
  const answer = (leave: boolean) => {
    const resolve = answerRef.current;
    answerRef.current = null;
    setAsking(false);
    resolve?.(leave);
  };

  useBlocker({
    shouldBlockFn: useCallback(
      async ({ current, next }: { current: Place; next: Place }) => {
        if (!dirtyRef.current) return false;
        // The session ended, or Sign out has already asked.
        if (next.pathname === "/sign-in") return false;
        // A link within the view, such as to one of its cards.
        if (
          next.pathname === current.pathname &&
          JSON.stringify(next.search) === JSON.stringify(current.search)
        ) {
          return false;
        }
        return !(await ask());
      },
      [ask],
    ),
    enableBeforeUnload: dirty,
    disabled: !dirty,
  });

  // Sign out ends the session before it navigates, so it asks first.
  const guards = use(LeaveGuardsContext);
  useEffect(
    () => guards?.add(() => (dirtyRef.current ? ask() : Promise.resolve(true))),
    [guards, ask],
  );

  const announcement = saving
    ? `Saving ${changes(count)}…`
    : outcome?.kind === "saved"
      ? `Saved ${changes(outcome.count)}.`
      : outcome?.kind === "discarded"
        ? `Discarded ${changes(outcome.count)}.`
        : dirty
          ? changes(count, "unsaved")
          : "";
  const showBar = dirty || saving || outcome?.kind === "saved";
  const conflict = outcome?.kind === "failed" ? outcome.conflict : undefined;

  return (
    <>
      <form
        ref={attach}
        noValidate
        aria-label={label}
        className={className}
        onSubmit={(e) => {
          e.preventDefault();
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
        <fieldset disabled={saving} className="m-0 min-w-0 border-0 p-0">
          {children}
        </fieldset>
        {/* In the page while there's nothing to say, so the first change is heard. */}
        <p role="status" className="sr-only">
          {announcement}
        </p>
        {showBar && (
          <SaveBar
            count={count}
            saving={saving}
            saved={outcome?.kind === "saved" ? outcome.count : undefined}
            problem={problemOf(outcome, count, form.refusesSettings)}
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
        onDiscard={() => {
          form.discard();
          answer(true);
        }}
        onKeep={() => {
          answer(false);
        }}
        onSave={() => {
          setLeaveSaving(true);
          void form.save().then((saved) => {
            setLeaveSaving(false);
            // It stays, and the bar says why; focus goes to the first
            // setting that can't be saved, if one can't.
            focusAfterQuestion.current = saved ? null : form.firstInvalid();
            answer(saved);
          });
        }}
        onCloseAutoFocus={(event) => {
          const target = focusAfterQuestion.current;
          focusAfterQuestion.current = null;
          if (target?.isConnected) {
            event.preventDefault();
            target.focus();
          }
        }}
      />
    </>
  );
}

/** The part of a router location the guard compares. */
interface Place {
  pathname: string;
  search: unknown;
}
