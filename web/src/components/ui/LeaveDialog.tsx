import { useEffect, useRef } from "react";

import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { cx } from "./styles";
import { changes } from "./useSettingsForm";

/**
 * The question on leaving a settings form with changes unsaved (direction.md
 * §3, Saving settings): Discard changes, Keep editing, which has focus, so
 * Enter and Escape both stay, and Save and leave. Under 480px the buttons
 * stack, each the full width, Save and leave on top.
 *
 * While a save it didn't start is under way (busy), such as a stop link's
 * Turn off pressed over it, Discard changes and Save and leave wait for it,
 * as what it leaves decides them; Keep editing, and Escape, still stay, as
 * they lose nothing. Its status line says what that save is doing, and if
 * it failed, why.
 */
export function LeaveDialog({
  open,
  count,
  place,
  saving = false,
  busy = false,
  status,
  onOpen,
  onDiscard,
  onKeep,
  onSave,
  onCloseAutoFocus,
}: {
  open: boolean;
  count: number;
  /** Where the changes are, after "on": "Organization defaults". */
  place: string;
  /** Whether Save and leave is saving. */
  saving?: boolean;
  /** Whether a save it didn't start is under way. */
  busy?: boolean;
  /** What that save is doing, or why it failed, for its status line. */
  status?: { text: string; failed: boolean };
  /** As it opens, before Keep editing takes focus: what has focus then is what had it. */
  onOpen?: () => void;
  onDiscard: () => void;
  onKeep: () => void;
  onSave: () => void;
  /** Runs as focus is about to go back; preventDefault to send it elsewhere. */
  onCloseAutoFocus?: (event: Event) => void;
}) {
  const keep = useRef<HTMLButtonElement>(null);
  // Busy, the buttons it disables can't keep focus, nor can what's gone,
  // such as a stop link's dialog that closed over it: Keep editing takes
  // it, so focus stays in the question, and Tab with it.
  useEffect(() => {
    if (!open || !busy) return;
    const active = document.activeElement;
    const content = keep.current?.closest("[role=dialog]");
    const lost = !content?.contains(active);
    if (lost || (active instanceof HTMLButtonElement && active.disabled)) keep.current?.focus();
  }, [open, busy]);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !saving) onKeep();
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      onOpenAutoFocus={(event) => {
        event.preventDefault();
        onOpen?.();
        keep.current?.focus();
      }}
      title="Leave without saving?"
      description={
        <>
          You have {changes(count, "unsaved")} on {place}. If you leave, they’re discarded.
          {/* In the dialog while it has nothing to say, so what it says is heard. */}
          <span
            role="status"
            className={
              status
                ? cx("mt-2 block font-medium", status.failed ? "text-danger" : "text-fg")
                : "sr-only"
            }
          >
            {status?.text}
          </span>
        </>
      }
      footer={
        <div className="flex w-full flex-col-reverse gap-2 min-[481px]:flex-row min-[481px]:justify-end">
          <Button
            variant="danger"
            disabled={saving || busy}
            onClick={onDiscard}
            className="max-[480px]:w-full min-[481px]:mr-auto"
          >
            Discard changes
          </Button>
          <Button ref={keep} disabled={saving} onClick={onKeep} className="max-[480px]:w-full">
            Keep editing
          </Button>
          <Button
            variant="primary"
            loading={saving}
            loadingLabel="Saving…"
            keepFocus
            disabled={busy}
            onClick={() => {
              if (!saving && !busy) onSave();
            }}
            className="max-[480px]:w-full"
          >
            Save and leave
          </Button>
        </div>
      }
    />
  );
}
