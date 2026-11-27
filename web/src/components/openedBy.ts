import { useState, type RefObject } from "react";

/**
 * What opened a dialog that has no button of its own, such as a row's menu:
 * the dialog is open for as long as it's rendered.
 */
export interface OpenedBy {
  onClose: () => void;
  /** Where focus goes as it closes. */
  returnFocus: RefObject<HTMLButtonElement | null>;
}

/**
 * Whether a dialog is open, by its own button or as openedBy says, and what
 * its Dialog needs of that.
 */
export function useOpen(openedBy: OpenedBy | undefined) {
  const [own, setOwn] = useState(false);
  return {
    open: openedBy !== undefined || own,
    setOpen: (open: boolean) => {
      if (openedBy === undefined) setOwn(open);
      else if (!open) openedBy.onClose();
    },
    onCloseAutoFocus:
      openedBy &&
      ((event: Event) => {
        event.preventDefault();
        openedBy.returnFocus.current?.focus({ preventScroll: true });
      }),
  };
}
