import { Plus, X } from "lucide-react";
import type { ReactNode } from "react";

import { controlFocus, controlMotion, cx } from "./styles";

/**
 * One value in a short list someone builds, such as an allowed domain: a
 * pill at least 24px tall, --accent-soft, with an optional note after the
 * value ("sender") and, if it can be removed, an × button whose accessible
 * name is removeLabel. A value too long for the line wraps anywhere, so
 * its end stays visible. Put chips in a list (ul/li) named for what they
 * are.
 */
export function Chip({
  children,
  note,
  onRemove,
  removeLabel,
  disabled = false,
}: {
  children: ReactNode;
  /** A word or two about the value, after it: "sender". */
  note?: ReactNode;
  /** Removes it. Without it, the chip has no × button. */
  onRemove?: () => void;
  /** The × button's accessible name: "Remove fabrikam.example". */
  removeLabel?: string;
  disabled?: boolean;
}) {
  return (
    <span
      className={cx(
        "inline-flex min-h-6 max-w-full min-w-0 items-center gap-1 rounded-[12px] bg-accent-soft py-0.5 pl-2.5 text-xs font-medium text-accent-soft-fg",
        onRemove ? "pr-1" : "pr-2.5",
      )}
    >
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
      {/* A space for the accessible name; a flex container doesn't lay it out. */}
      {note !== undefined && " "}
      {note !== undefined && <span className="font-normal whitespace-nowrap">· {note}</span>}
      {onRemove && (
        <button
          type="button"
          aria-label={removeLabel}
          disabled={disabled}
          onClick={onRemove}
          className={cx(
            "grid size-[18px] shrink-0 cursor-pointer place-items-center rounded-full hover:bg-[color-mix(in_srgb,currentColor_15%,transparent)] disabled:cursor-not-allowed disabled:opacity-50",
            controlMotion,
            controlFocus,
          )}
        >
          <X aria-hidden size={12} />
        </button>
      )}
    </span>
  );
}

/**
 * A value Lookout suggests adding to a list of chips, one press to add: a
 * 24px dashed pill button, --surface, with a + and an optional note after
 * the value ("3 members"). Its accessible name is its text, after action,
 * which only a screen reader reads: "Allow fabrikam.example · 3 members",
 * so it still starts with what it shows less the verb, as voice control
 * needs.
 */
export function SuggestionChip({
  children,
  note,
  onAdd,
  action,
  disabled = false,
}: {
  children: ReactNode;
  note?: ReactNode;
  onAdd: () => void;
  /** The verb a screen reader reads before the value: "Allow". */
  action?: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onAdd}
      className={cx(
        "inline-flex min-h-6 max-w-full min-w-0 cursor-pointer items-center gap-1 rounded-[12px] border border-dashed border-border-strong bg-surface px-2.5 py-0.5 text-xs font-medium text-fg-2 hover:bg-surface-2 hover:text-fg disabled:cursor-not-allowed disabled:opacity-50",
        controlMotion,
        controlFocus,
      )}
    >
      <Plus aria-hidden size={12} className="shrink-0" />
      {action !== undefined && <span className="sr-only">{action} </span>}
      <span className="min-w-0 text-left [overflow-wrap:anywhere]">{children}</span>
      {note !== undefined && " "}
      {note !== undefined && (
        <span className="font-normal whitespace-nowrap text-fg-3">· {note}</span>
      )}
    </button>
  );
}
