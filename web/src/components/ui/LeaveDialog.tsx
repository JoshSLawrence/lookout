import { useRef } from "react";

import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { changes } from "./useSettingsForm";

/**
 * The question on leaving a settings form with changes unsaved (direction.md
 * §3, Saving settings): Discard changes, Keep editing, which has focus, so
 * Enter and Escape both stay, and Save and leave. Under 480px the buttons
 * stack, each the full width, Save and leave on top.
 */
export function LeaveDialog({
  open,
  count,
  place,
  saving = false,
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
  onDiscard: () => void;
  onKeep: () => void;
  onSave: () => void;
  /** Runs as focus is about to go back; preventDefault to send it elsewhere. */
  onCloseAutoFocus?: (event: Event) => void;
}) {
  const keep = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !saving) onKeep();
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      onOpenAutoFocus={(event) => {
        event.preventDefault();
        keep.current?.focus();
      }}
      title="Leave without saving?"
      description={`You have ${changes(count, "unsaved")} on ${place}. If you leave, they’re discarded.`}
      footer={
        <div className="flex w-full flex-col-reverse gap-2 min-[481px]:flex-row min-[481px]:justify-end">
          <Button
            variant="danger"
            disabled={saving}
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
            onClick={() => {
              if (!saving) onSave();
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
