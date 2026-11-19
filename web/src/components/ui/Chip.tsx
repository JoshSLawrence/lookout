import { Plus, X } from "lucide-react";
import type { ReactNode } from "react";

import { controlFocus, controlMotion, cx } from "./styles";

/**
 * One value in a short list someone builds, such as an allowed domain: a
 * 24px pill, --accent-soft, with an optional note after the value
 * ("sender") and, if it can be removed, an × button whose accessible name
 * is removeLabel. Put chips in a list (ul/li) named for what they are.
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
        "inline-flex h-6 max-w-full min-w-0 items-center gap-1 rounded-pill bg-accent-soft pl-2.5 text-xs font-medium text-accent-soft-fg",
        onRemove ? "pr-1" : "pr-2.5",
      )}
    >
      <span className="min-w-0 truncate">{children}</span>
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
 * the value ("3 members").
 */
export function SuggestionChip({
  children,
  note,
  onAdd,
  label,
  disabled = false,
}: {
  children: ReactNode;
  note?: ReactNode;
  onAdd: () => void;
  /** Its accessible name: "Add fabrikam.example, used by 3 members". */
  label?: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      disabled={disabled}
      onClick={onAdd}
      className={cx(
        "inline-flex h-6 max-w-full min-w-0 cursor-pointer items-center gap-1 rounded-pill border border-dashed border-border-strong bg-surface px-2.5 text-xs font-medium text-fg-2 hover:bg-surface-2 hover:text-fg disabled:cursor-not-allowed disabled:opacity-50",
        controlMotion,
        controlFocus,
      )}
    >
      <Plus aria-hidden size={12} className="shrink-0" />
      <span className="min-w-0 truncate">{children}</span>
      {note !== undefined && (
        <span className="font-normal whitespace-nowrap text-fg-3">· {note}</span>
      )}
    </button>
  );
}
