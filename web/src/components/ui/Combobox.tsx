import { Check, ChevronDown } from "lucide-react";
import { Popover } from "radix-ui";
import {
  use,
  useEffect,
  useEffectEvent,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { flushSync } from "react-dom";

import { isComposing } from "../../composing";
import { Field, Input } from "./Field";
import { PopoverContainer } from "./popoverContainer";
import { cx } from "./styles";

/** One suggestion: what's chosen, by its ID, and the text it's listed and chosen by. */
export interface ComboboxOption {
  id: string;
  label: string;
}

/**
 * Which row is highlighted: one by its ID, or, until the options for it
 * arrive, the first, the last or the chosen one (else the first).
 */
type Highlight = { id: string } | "first" | "last" | "chosen";

/**
 * One input with a chevron, whose suggestions open in a popover under it,
 * over whatever is below, and close again (the ARIA combobox pattern,
 * direction.md §3). It knows nothing of what it lists: its parent gives it
 * the text, the options, which is chosen and the lines to show, and keeps
 * whether it's open, so it can load the options once it is.
 *
 * - The list opens on typing, on ↓ or ↑, and on the chevron, never on
 *   focus. It closes on choosing, on Escape, when the text is emptied and
 *   when focus leaves.
 * - Enter only ever chooses, never submitting the form around it, and does
 *   nothing while busy, or on the Enter that confirms IME composition.
 * - Escape closes the list, then clears text that isn't the chosen option;
 *   with neither, a dialog around it takes it.
 * - Choose one (the default): the input shows the chosen option's label,
 *   selected on focus so typing replaces it, and the parent clears the
 *   choice when the text changes. Focus leaving with text that's exactly
 *   one listed option's label, ignoring case and outer spaces, chooses it;
 *   any other text is cleared. While the options are pending, focus
 *   leaving waits for those for its text, and then does the same, unless
 *   focus is back by then. A press outside it chooses such an option at
 *   once, before focus leaves, so that the press works on what choosing
 *   enables, such as a dialog's verb.
 * - clearOnPick: choosing empties the input, to choose another, and text
 *   left when focus leaves is cleared.
 */
export function Combobox({
  label,
  value,
  onValueChange,
  options,
  chosenId,
  picked = false,
  onPick,
  clearOnPick = false,
  open,
  onOpenChange,
  busy = false,
  pending = false,
  message,
  footer,
  announcement = "",
  placeholder,
  maxLength,
  showLabel,
  className,
  children,
}: {
  /** The input's label, which names the listbox too. */
  label: string;
  /** The text in the input. */
  value: string;
  onValueChange: (value: string) => void;
  /** The suggestions, best first. */
  options: ComboboxOption[];
  /** The chosen option, marked with a check where it's listed. */
  chosenId?: string | undefined;
  /** Whether the text is the chosen option's label, untouched (data-picked). */
  picked?: boolean;
  onPick: (option: ComboboxOption) => void;
  /** Empty the input on choosing, to choose another. */
  clearOnPick?: boolean;
  /** Whether the list is open: the parent keeps it, to load the options once it is. */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The options are for earlier text, and new ones are loading: Enter waits for them. */
  busy?: boolean;
  /**
   * The options for the text are still to come, whatever is listed, and
   * keep loading once focus leaves: it waits for them to choose by the text.
   */
  pending?: boolean;
  /** The one line the popover shows instead of options, such as that nothing matches. */
  message?: ReactNode;
  /** A line under the options that isn't one, such as that more match than are shown. */
  footer?: ReactNode;
  /** What a screen reader hears once the options settle, such as "5 Teams match." */
  announcement?: string;
  placeholder?: string;
  maxLength?: number;
  /** The chevron's accessible name, such as "Show Teams". */
  showLabel: string;
  className?: string;
  /** Under the input, such as an error. */
  children?: ReactNode;
}) {
  const listId = useId();
  const input = useRef<HTMLInputElement>(null);
  const anchor = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const container = use(PopoverContainer);
  const [highlight, setHighlight] = useState<Highlight>("first");
  // Set as the input gains focus, so the mouseup of the press that focused
  // it doesn't undo the selection that focus made.
  const selectedOnFocus = useRef(false);
  const [focused, setFocused] = useState(false);
  // Focus left while the options were pending: it chooses by the text once
  // they're in.
  const waiting = useRef(false);

  const shown = open && (options.length > 0 || message !== undefined);
  const expanded = shown && options.length > 0;
  let active = -1;
  if (expanded) {
    if (typeof highlight === "object") {
      active = Math.max(
        options.findIndex((o) => o.id === highlight.id),
        0,
      );
    } else if (highlight === "last") {
      active = options.length - 1;
    } else if (highlight === "chosen") {
      active = Math.max(
        options.findIndex((o) => o.id === chosenId),
        0,
      );
    } else {
      active = 0;
    }
  }
  const activeOption = options[active];
  const optionId = (o: ComboboxOption) => `${listId}-${o.id}`;

  // The highlighted row stays in view as the arrow keys move, where the
  // list scrolls, as on a phone with its keyboard up.
  const activeDomId = activeOption ? optionId(activeOption) : undefined;
  useEffect(() => {
    if (activeDomId === undefined) return;
    document.getElementById(activeDomId)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [activeDomId]);

  const pick = (o: ComboboxOption) => {
    onPick(o);
    onOpenChange(false);
    setHighlight("chosen");
  };

  const openWith = (h: Highlight) => {
    setHighlight(h);
    onOpenChange(true);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    selectedOnFocus.current = false;
    // Keys that compose text, such as the Enter that confirms Japanese,
    // neither choose nor move the highlight.
    if (isComposing(e)) return;
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp": {
        e.preventDefault();
        const down = e.key === "ArrowDown";
        if (!open) {
          openWith(down ? "chosen" : "last");
          return;
        }
        if (options.length === 0) return;
        const next =
          active === -1
            ? down
              ? 0
              : options.length - 1
            : Math.min(Math.max(active + (down ? 1 : -1), 0), options.length - 1);
        const o = options[next];
        if (o) setHighlight({ id: o.id });
        return;
      }
      case "Enter":
        // Enter only ever chooses: submitting the form around it, with a
        // name half typed, would act on what was chosen before, or drop
        // what's typed here.
        e.preventDefault();
        if (expanded && !busy && activeOption) pick(activeOption);
        return;
      case "Escape":
        // A dialog around it leaves Escape to it while the list is open, or
        // while it has text that isn't the chosen option (Dialog.tsx).
        if (open) {
          e.preventDefault();
          onOpenChange(false);
        } else if (value !== "" && !picked) {
          e.preventDefault();
          onValueChange("");
        }
        return;
      // Tab moves on without choosing; the blur that follows closes it.
    }
  };

  /** The one listed option whose label the text is, ignoring case and outer spaces. */
  const exactOption = () => {
    if (clearOnPick || picked) return undefined;
    const text = value.trim().toLowerCase();
    const exact = options.filter((o) => o.label.trim().toLowerCase() === text);
    return exact.length === 1 ? exact[0] : undefined;
  };

  /** What focus leaving does: choose the text's option, wait for the options, or clear it. */
  const leave = () => {
    if (picked || value === "") return;
    const exact = exactOption();
    if (exact) {
      onPick(exact);
    } else if (pending && !clearOnPick) {
      waiting.current = true;
    } else {
      onValueChange("");
    }
  };

  const onBlur = () => {
    setFocused(false);
    onOpenChange(false);
    leave();
  };

  // Once the options for the text it left are in.
  const settle = useEffectEvent(() => {
    if (!waiting.current || pending) return;
    waiting.current = false;
    leave();
  });
  useEffect(() => {
    settle();
  }, [pending]);

  // A press outside chooses before focus leaves, which is on mousedown,
  // after this: by then what choosing enables, such as a dialog's verb, is
  // enabled, so the click isn't lost on it. With the keyboard, or a screen
  // reader, focus leaves first, which chooses, before the verb is reached.
  const pressed = useEffectEvent((e: PointerEvent) => {
    const at = e.target;
    if (!(at instanceof Node) || anchor.current?.contains(at) || content.current?.contains(at)) {
      return;
    }
    const exact = exactOption();
    if (exact) {
      flushSync(() => {
        onPick(exact);
      });
    }
  });
  useEffect(() => {
    if (!focused) return;
    const onPointerDown = (e: PointerEvent) => {
      pressed(e);
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
    };
  }, [focused]);

  return (
    <Field label={label} className={className}>
      <Popover.Root
        open={shown}
        onOpenChange={(o) => {
          if (!o) onOpenChange(false);
        }}
      >
        <Popover.Anchor asChild>
          <div ref={anchor} className="relative">
            <Input
              ref={input}
              role="combobox"
              aria-autocomplete="list"
              aria-expanded={expanded}
              aria-controls={expanded ? listId : undefined}
              aria-activedescendant={activeDomId}
              data-picked={picked ? "" : undefined}
              value={value}
              maxLength={maxLength}
              autoComplete="off"
              spellCheck={false}
              placeholder={placeholder}
              className="pr-[34px]"
              onChange={(e) => {
                const text = e.target.value;
                onValueChange(text);
                setHighlight("first");
                onOpenChange(text.trim() !== "");
              }}
              onKeyDown={onKeyDown}
              onFocus={(e) => {
                setFocused(true);
                // Back before the options came: the text is the person's again.
                waiting.current = false;
                if (clearOnPick) return;
                e.target.select();
                selectedOnFocus.current = true;
              }}
              onMouseUp={(e) => {
                if (selectedOnFocus.current) e.preventDefault();
                selectedOnFocus.current = false;
              }}
              onBlur={onBlur}
            />
            <button
              type="button"
              tabIndex={-1}
              aria-label={showLabel}
              aria-expanded={expanded}
              aria-controls={expanded ? listId : undefined}
              // Focus stays in the input.
              onMouseDown={(e) => {
                e.preventDefault();
              }}
              onClick={() => {
                if (open) {
                  onOpenChange(false);
                } else {
                  input.current?.focus();
                  openWith("chosen");
                }
              }}
              className="absolute inset-y-0 right-0 flex w-8 cursor-pointer items-center justify-center rounded-r-sm text-fg-3 hover:text-fg"
            >
              <ChevronDown aria-hidden size={15} />
            </button>
          </div>
        </Popover.Anchor>
        <Popover.Portal container={container ?? undefined}>
          <Popover.Content
            ref={content}
            // It isn't a dialog: it holds the listbox, and focus never
            // leaves the input.
            role={undefined}
            side="bottom"
            align="start"
            sideOffset={4}
            collisionPadding={8}
            onOpenAutoFocus={(e) => {
              e.preventDefault();
            }}
            onCloseAutoFocus={(e) => {
              e.preventDefault();
            }}
            // The input's own keys close it.
            onEscapeKeyDown={(e) => {
              e.preventDefault();
            }}
            onInteractOutside={(e) => {
              if (e.target instanceof Node && anchor.current?.contains(e.target)) {
                e.preventDefault();
              }
            }}
            // Focus stays in the input, wherever the list is pressed.
            onMouseDown={(e) => {
              e.preventDefault();
            }}
            className={cx(
              "z-50 w-[max(var(--radix-popover-trigger-width),220px)] max-w-[var(--radix-popover-content-available-width)]",
              "max-h-[var(--radix-popover-content-available-height)] overflow-y-auto",
              "rounded-md border border-border bg-surface p-1 text-fg shadow-md data-[state=open]:animate-fade-down",
            )}
          >
            {options.length > 0 ? (
              <ul
                id={listId}
                role="listbox"
                aria-label={label}
                aria-busy={busy || undefined}
                className={cx(busy && "opacity-60")}
              >
                {options.map((o, i) => {
                  const chosen = o.id === chosenId;
                  return (
                    <li
                      key={o.id}
                      id={optionId(o)}
                      role="option"
                      aria-selected={chosen}
                      data-active={i === active ? true : undefined}
                      onClick={() => {
                        pick(o);
                      }}
                      className={cx(
                        "flex cursor-pointer items-start gap-2.5 rounded-sm px-2 py-1.5 text-[13.5px] leading-5 text-fg",
                        "hover:bg-surface-2 data-active:bg-surface-2 data-active:shadow-[inset_0_0_0_2px_var(--ring)]",
                        "aria-selected:bg-accent-soft aria-selected:text-accent-soft-fg",
                      )}
                    >
                      <span className="min-w-0 flex-1 font-medium [overflow-wrap:anywhere]">
                        {o.label}
                      </span>
                      {chosen && <Check aria-hidden size={15} className="mt-0.5 shrink-0" />}
                    </li>
                  );
                })}
              </ul>
            ) : (
              <p className="px-2 py-1.5 text-xs text-fg-3">{message}</p>
            )}
            {options.length > 0 && footer !== undefined && (
              <p className="mt-1 border-t border-border px-2 pt-1.5 pb-1 text-xs text-fg-3">
                {footer}
              </p>
            )}
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
      {/* Not role=status: a page may have one of its own, and this one is
          only for screen readers to hear the results change. */}
      <p aria-live="polite" className="sr-only">
        {announcement}
      </p>
      {children}
    </Field>
  );
}
