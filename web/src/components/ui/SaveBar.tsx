import { CircleCheck } from "lucide-react";
import type { ReactNode } from "react";

import { Button } from "./Button";
import { Callout } from "./Callout";
import { changes } from "./useSettingsForm";
import { cx } from "./styles";

/** What the bar says above its row: why the last Save didn't save everything. */
export interface SaveBarProblem {
  tone: "danger" | "warning";
  title: ReactNode;
  children?: ReactNode;
}

/**
 * A settings form's one save bar (direction.md §3, Saving settings), its
 * last child. It's on the page only while something isn't saved, and for a
 * few seconds after a save, so no Save is ever greyed out. It sticks to the
 * bottom of the window while the form is on screen, at every width, and
 * rests at the form's end once that's reached. The 20px above it is its
 * form's, not a margin of its own: a sticky box can't take its margin past
 * its form's top, so with one it couldn't show whole until the form had
 * shown its height and the margin.
 *
 * Changed, it has the count, Discard and Save, which is the form's submit
 * button. Saving, Save keeps focus and Discard is disabled. Saved, it says
 * so, with no buttons. A problem opens above the row, as an alert; a
 * conflict, someone else having saved first, puts "Discard mine and show
 * theirs" in place of both buttons.
 */
export function SaveBar({
  count,
  saving = false,
  checking = false,
  saved,
  savedNote,
  problem,
  conflict,
  onDiscard,
  onDiscardTheirs,
  messageId,
  className,
}: {
  /** How many settings differ from what's saved. */
  count: number;
  saving?: boolean;
  /**
   * Whether the save is still checking before it sends anything, such as
   * while a dry run's question is open: "Checking 3 changes…".
   */
  checking?: boolean;
  /** How many changes the last Save saved, while it says so. */
  saved?: number;
  /** What follows "Saved 3 changes.", such as how many extra addresses it blocked. */
  savedNote?: string;
  problem?: SaveBarProblem;
  /** Someone else saved first: the problem says who, and this is the one way on. */
  conflict?: boolean;
  onDiscard: () => void;
  onDiscardTheirs?: () => void;
  /** The id of its count, which describes Save. */
  messageId?: string;
  className?: string;
}) {
  const showSaved = saved !== undefined && !saving && count === 0;
  // Nothing left to save, such as after a conflict whose reload of theirs
  // matched every change: only why, until the next change.
  const onlyProblem = problem !== undefined && !saving && saved === undefined && count === 0;
  return (
    <div
      role="region"
      aria-label="Unsaved changes"
      data-save-bar=""
      className={cx(
        "sticky bottom-[calc(8px+env(safe-area-inset-bottom))] z-20 flex animate-bar-in flex-wrap items-center gap-x-2.5 gap-y-2 rounded-lg border border-border-strong bg-surface py-2 pr-2 pl-3 shadow-md sm:bottom-[calc(12px+env(safe-area-inset-bottom))] sm:py-2.5 sm:pr-3 sm:pl-4",
        className,
      )}
    >
      {problem && (
        <Callout
          tone={problem.tone}
          role="alert"
          title={problem.title}
          className="-ml-1 basis-full"
        >
          {problem.children}
        </Callout>
      )}
      {onlyProblem ? null : showSaved ? (
        <p
          id={messageId}
          className="flex min-h-[34px] min-w-0 flex-auto items-center gap-2 text-[13.5px] font-medium text-success-soft-fg"
        >
          <CircleCheck aria-hidden size={16} className="shrink-0" />
          <span>
            Saved {changes(saved)}.{savedNote ? ` ${savedNote}` : ""}
          </span>
        </p>
      ) : (
        <>
          <p
            id={messageId}
            className="flex min-w-0 flex-auto items-center text-[13.5px] font-medium text-fg"
          >
            {saving ? (
              `${checking ? "Checking" : "Saving"} ${changes(count)}…`
            ) : (
              <>
                <span
                  aria-hidden
                  className="mr-2 inline-block size-1.5 shrink-0 rounded-full bg-fg"
                />
                {changes(count, "unsaved")}
              </>
            )}
          </p>
          <div className="ml-auto inline-flex shrink-0 gap-1.5">
            {conflict ? (
              <Button onClick={onDiscardTheirs}>Discard mine and show theirs</Button>
            ) : (
              <>
                <Button disabled={saving} onClick={onDiscard}>
                  Discard
                </Button>
                <Button
                  type="submit"
                  variant="primary"
                  loading={saving}
                  // Nothing is sent while it checks, so it doesn't say it's saving.
                  loadingLabel={checking ? "Checking…" : "Saving…"}
                  keepFocus
                  aria-describedby={messageId}
                >
                  Save
                </Button>
              </>
            )}
          </div>
        </>
      )}
    </div>
  );
}
