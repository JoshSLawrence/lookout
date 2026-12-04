import { useMutation } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useRef, useState } from "react";

import {
  Button,
  Dialog,
  DialogClose,
  ErrorAlert,
  SAVE_TIMEOUT_MS,
  withinTime,
  type SettingsFormState,
} from "./ui";

/**
 * An email footer's stop link, read once, when read can read it: when what
 * it's about has loaded. What it asked stays after onStopLinkRead takes it
 * out of the URL. A new linkKey reads it again.
 */
export function useStopLinkOutcome<TOutcome>(
  linkKey: string | undefined,
  read: (() => TOutcome) | undefined,
  onStopLinkRead: (() => void) | undefined,
) {
  const [readKey, setReadKey] = useState<string>();
  const [outcome, setOutcome] = useState<TOutcome>();
  const [asked, setAsked] = useState<TOutcome>();
  if (linkKey !== undefined && linkKey !== readKey && read) {
    const now = read();
    setReadKey(linkKey);
    setOutcome(now);
    setAsked(now);
  }
  const linkRead = useEffectEvent(() => onStopLinkRead?.());
  useEffect(() => {
    if (readKey !== undefined) linkRead();
  }, [readKey]);
  return {
    /** What the link asked, until its dialog closes. */
    outcome,
    /**
     * What the link asked, which stays once its dialog closes: the row it
     * named stays marked, so the switch it changed, or didn't, is easy to
     * find.
     */
    asked,
    /** Closes its dialog. */
    dismiss: () => {
      setOutcome(undefined);
    },
  };
}

/**
 * A stop link's question, "Turn off …?", and its Turn off, which saves the
 * group off at once, as the dialog was the question: an action, not a
 * change of the form's, whose other changes on the page stay unsaved, for
 * the bar. A save of the form under way ends first, so the two don't race,
 * and save builds this one from what it saved. The dialog stays open while
 * it's sent, and says why if it fails.
 */
export function useStopLinkTurnOff<TGroup, TSaved>({
  form,
  save,
  onTurnedOff,
  onClose,
  switchOf,
}: {
  form: SettingsFormState;
  /**
   * Saves group off, from what's saved now, within a save's time limit
   * (withinTime), and writes the answer to the query data.
   */
  save: (group: TGroup) => Promise<TSaved>;
  /** Hears it saved, to close the dialog and say so. */
  onTurnedOff: (saved: TSaved, group: TGroup) => void;
  /** Closes the dialog on Keep getting them or Escape, unless Turn off is being sent. */
  onClose: () => void;
  /** The switch the dialog is about, which focus goes back to. */
  switchOf: (group: TGroup) => HTMLElement | null | undefined;
}) {
  const turnOff = useMutation({
    mutationFn: async (group: TGroup) => {
      // Each wait has a save's time limit, as save's request has, so a hang
      // becomes a failure the dialog says, and it can be closed.
      const saving = form.afterSave();
      if (saving)
        await withinTime(
          saving.catch(() => false),
          SAVE_TIMEOUT_MS,
        );
      return save(group);
    },
    onSuccess: onTurnedOff,
  });
  /** What had focus as the stop dialog opened, such as a dialog under it. */
  const openedFrom = useRef<Element | null>(null);
  /**
   * Focus goes to the switch the dialog was about, as it closes, unless
   * another dialog is open under it, such as "Leave without saving?": the
   * switch is then behind that one, so focus goes back where it was in it.
   */
  const focusSwitch = (event: Event, group: TGroup) => {
    const target = switchOf(group);
    const from = openedFrom.current;
    openedFrom.current = null;
    if (target?.closest("[aria-hidden=true], [inert]")) {
      if (from instanceof HTMLElement && from.isConnected) {
        event.preventDefault();
        from.focus({ preventScroll: true });
      }
      return;
    }
    if (target) {
      event.preventDefault();
      target.focus({ preventScroll: true });
    }
  };
  return {
    /** The dialog, asking to turn group off. */
    dialog: (group: TGroup, title: string, description: string) => (
      <Dialog
        open
        onOpenChange={(open) => {
          // Not while Turn off is sent: the dialog shows how that ends.
          if (!open && !turnOff.isPending) onClose();
        }}
        onOpenAutoFocus={() => {
          openedFrom.current = document.activeElement;
        }}
        onCloseAutoFocus={(event) => {
          focusSwitch(event, group);
        }}
        title={title}
        description={description}
        footer={
          <>
            <DialogClose>
              <Button disabled={turnOff.isPending}>Keep getting them</Button>
            </DialogClose>
            <Button
              variant="primary"
              loading={turnOff.isPending}
              loadingLabel="Turning off…"
              // Focus stays on it while it's sent, and after a failure.
              keepFocus
              onClick={() => {
                if (!turnOff.isPending) turnOff.mutate(group);
              }}
            >
              Turn off
            </Button>
          </>
        }
      >
        {/* Nothing until a try fails, so the dialog has no empty body. */}
        {turnOff.error ? <ErrorAlert error={turnOff.error} /> : undefined}
      </Dialog>
    ),
  };
}
