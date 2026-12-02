import type { LucideIcon } from "lucide-react";
import { Dialog as RadixDialog } from "radix-ui";
import { useRef, useState, type ReactNode } from "react";

import { Button } from "./Button";
import { PopoverContainer } from "./popoverContainer";
import { cx, type ButtonSize, type ButtonVariant } from "./styles";

/**
 * Whether Escape, pressed in target, is for a field rather than the dialog
 * around it. A combobox's: its list is open, or it has text to clear that
 * isn't the option chosen (the ARIA combobox pattern). A Combobox marks the
 * chosen option's untouched name with data-picked, so Escape there closes
 * the dialog rather than clearing the choice. A search box's: it has text,
 * which Escape empties (SearchBox).
 */
function escapeIsForField(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLInputElement)) return false;
  if (target.type === "search") return target.value !== "";
  return (
    target.getAttribute("role") === "combobox" &&
    (target.getAttribute("aria-expanded") === "true" ||
      (target.value !== "" && !target.hasAttribute("data-picked")))
  );
}

/**
 * A modal dialog: a title, a paragraph of consequence, its fields, and a
 * footer with Cancel and the verb. Focus moves to its first field (or
 * button), stays inside it, and goes back to what opened it when it closes.
 * Escape and the backdrop close it, though Escape in a combobox first
 * closes its list and clears text that isn't its choice, and Escape in a
 * search box with text first empties it. A popover inside
 * it, such as a Combobox's list, is portalled into its frame, outside the
 * part that scrolls, so it isn't cut off.
 */
export function Dialog({
  open,
  onOpenChange,
  onOpenAutoFocus,
  onCloseAutoFocus,
  trigger,
  title,
  subject,
  description,
  footer,
  form,
  fill = false,
  className,
  children,
}: {
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Runs as focus is about to go to its first field or button; preventDefault to send it elsewhere. */
  onOpenAutoFocus?: (event: Event) => void;
  /** Runs as focus is about to go back to the trigger; preventDefault to send it elsewhere. */
  onCloseAutoFocus?: (event: Event) => void;
  /** The button that opens it, when it isn't opened from state alone. */
  trigger?: ReactNode;
  title: ReactNode;
  /**
   * The name of the one object the dialog acts on, when a person chose it:
   * on its own line under the title, inside the same heading, so the title
   * says the kind and this names it.
   */
  subject?: ReactNode;
  description?: ReactNode;
  /** Cancel (a DialogClose) and the verb, right-aligned. */
  footer?: ReactNode;
  /**
   * Makes the fields and footer one form, named label, so the verb can be
   * its submit button and Enter in a field submits it, except in a Team or
   * member search, where Enter only picks. Its submit stays its own: it
   * doesn't reach a form the Dialog sits in, such as a settings form, though
   * React carries events up through the portal.
   */
  form?: { label: string; onSubmit: () => void };
  /**
   * Its fields take the height left between the title and the footer, as a
   * column, so a part of them that shrinks, such as a Table with a
   * maxHeight and a min-h-* of its own, scrolls inside it and the footer
   * stays in view however short the window (ListDialog).
   */
  fill?: boolean;
  className?: string;
  children?: ReactNode;
}) {
  // The frame, which doesn't scroll, for popovers inside to portal into.
  const [frame, setFrame] = useState<HTMLDivElement | null>(null);
  const body = (
    <>
      {children !== undefined && (
        <div
          className={cx(
            "px-[18px] py-3",
            // In a window too short even for what can't shrink, it scrolls,
            // so nothing runs under the footer.
            fill && "flex min-h-0 flex-1 flex-col overflow-y-auto",
          )}
        >
          {children}
        </div>
      )}
      {footer !== undefined && <DialogFooter>{footer}</DialogFooter>}
    </>
  );
  return (
    <RadixDialog.Root open={open} onOpenChange={onOpenChange}>
      {trigger !== undefined && <RadixDialog.Trigger asChild>{trigger}</RadixDialog.Trigger>}
      <RadixDialog.Portal>
        {/*
          The backdrop and the dialog in one element of the body, not one each
          as Radix's portal gives them. Something else may move the body's
          children: a password manager keeps its autofill button last by
          moving whatever is added after it to just before it. With the two
          apart, that could put the dialog before its backdrop, which then,
          at the same z-index, blurred and dimmed it.
        */}
        <div>
          <RadixDialog.Overlay className="fixed inset-0 z-50 bg-scrim backdrop-blur-[2px] data-[state=open]:animate-fade-in" />
          <RadixDialog.Content
            ref={setFrame}
            // Without a description, there's nothing to point aria-describedby at.
            {...(description === undefined ? { "aria-describedby": undefined } : {})}
            onOpenAutoFocus={onOpenAutoFocus}
            onCloseAutoFocus={onCloseAutoFocus}
            onEscapeKeyDown={(event) => {
              // A combobox with its list open, or with text in it that isn't
              // its choice, uses Escape first: to close the list, then to
              // clear the text. So does a search box with text, to empty it.
              if (escapeIsForField(event.target)) event.preventDefault();
            }}
            className={cx(
              "fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100dvh-32px)] w-[min(480px,calc(100vw-32px))] -translate-x-1/2 -translate-y-1/2 flex-col rounded-lg border border-border bg-surface text-fg shadow-lg data-[state=open]:animate-pop-in",
              className,
            )}
          >
            <PopoverContainer value={frame}>
              <div
                className={cx("min-h-0 overflow-y-auto rounded-[inherit]", fill && "flex flex-col")}
              >
                <div className="px-[18px] pt-4 pb-1">
                  <RadixDialog.Title className="text-heading">
                    {title}
                    {subject !== undefined && (
                      <>
                        {/* A space, so the accessible name doesn't run the two together. */}{" "}
                        <span className="block text-[14px] leading-5 font-semibold text-fg [overflow-wrap:anywhere]">
                          {subject}
                        </span>
                      </>
                    )}
                  </RadixDialog.Title>
                  {description !== undefined && (
                    <RadixDialog.Description className="mt-1.5 max-w-[70ch] text-fg-2">
                      {description}
                    </RadixDialog.Description>
                  )}
                </div>
                {form ? (
                  <form
                    className={fill ? "flex min-h-0 flex-1 flex-col" : undefined}
                    aria-label={form.label}
                    onSubmit={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      form.onSubmit();
                    }}
                  >
                    {body}
                  </form>
                ) : (
                  body
                )}
              </div>
            </PopoverContainer>
          </RadixDialog.Content>
        </div>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}

/** A dialog's row of buttons, for a footer inside the dialog's own form. */
export function DialogFooter({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap justify-end gap-2 px-[18px] pt-1 pb-4">{children}</div>;
}

/** Closes the dialog it's in: wrap Cancel in it. */
export function DialogClose({ children }: { children: ReactNode }) {
  return <RadixDialog.Close asChild>{children}</RadixDialog.Close>;
}

/**
 * The heading of the part of the page around el: its section, tab panel or
 * main, or that container itself when it has no heading. It's made
 * focusable from script only.
 */
function stableFocusTarget(el: HTMLElement | null): HTMLElement | null {
  const container = el?.closest<HTMLElement>("section, [role=tabpanel], main");
  if (!container) return null;
  const target = container.querySelector<HTMLElement>("h1, h2, h3") ?? container;
  if (!target.hasAttribute("tabindex")) target.tabIndex = -1;
  return target;
}

/**
 * A button for something hard to undo. It opens a dialog that says what
 * will happen, with Cancel, which has focus, and the verb. Once confirmed,
 * focus moves to the heading of the trigger's section, which outlasts the
 * trigger: the action usually disables or removes it. Focus the action
 * moved on itself, before the dialog was gone, stays where it is.
 */
export function ConfirmDialog({
  label,
  confirmLabel,
  dismissLabel = "Cancel",
  title,
  description,
  onConfirm,
  disabled,
  icon,
  size = "md",
  triggerVariant = "danger",
  triggerLabel,
}: {
  /** The trigger button's text, such as Remove. */
  label: string;
  /** The dialog's verb, naming what it acts on, such as "Remove Blake Member". */
  confirmLabel: string;
  /** The other button, when Cancel could be read as the verb, such as "Keep request". */
  dismissLabel?: string;
  /** Defaults to confirmLabel as a question. */
  title?: ReactNode;
  /** One paragraph of consequence. */
  description: ReactNode;
  onConfirm: () => void;
  disabled?: boolean;
  icon?: LucideIcon;
  size?: ButtonSize;
  triggerVariant?: ButtonVariant;
  /** The trigger's accessible name, when its text needs more context. */
  triggerLabel?: string;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  // Where focus goes once a confirmed dialog closes, as the action usually
  // disables or removes its trigger. Cancel returns focus to the trigger.
  const afterConfirm = useRef<HTMLElement | null>(null);
  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      onCloseAutoFocus={(event) => {
        const target = afterConfirm.current;
        afterConfirm.current = null;
        if (target === null) return;
        // The action may be done before the dialog is gone, and have moved
        // focus on itself, such as to what follows what it removed: it
        // stays there.
        const active = document.activeElement;
        if (active !== null && active !== document.body) {
          event.preventDefault();
          return;
        }
        if (target.isConnected) {
          event.preventDefault();
          target.focus({ preventScroll: true });
        }
      }}
      trigger={
        <Button
          ref={trigger}
          variant={triggerVariant}
          size={size}
          icon={icon}
          disabled={disabled}
          aria-label={triggerLabel}
        >
          {label}
        </Button>
      }
      title={title ?? `${confirmLabel}?`}
      description={description}
      footer={
        <>
          <DialogClose>
            <Button>{dismissLabel}</Button>
          </DialogClose>
          <Button
            variant="danger-solid"
            disabled={disabled}
            onClick={() => {
              afterConfirm.current = stableFocusTarget(trigger.current);
              setOpen(false);
              onConfirm();
            }}
          >
            {confirmLabel}
          </Button>
        </>
      }
    />
  );
}
