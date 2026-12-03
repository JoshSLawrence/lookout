import { Lock } from "lucide-react";
import { useId } from "react";

import { ChangedMark, NotSavedText, notSaved } from "./ChangedMark";
import { controlMotion, cx } from "./styles";

/**
 * A setting that is on or off, such as which of a Team's email you get: a
 * button with role="switch". In a SettingsForm it's saved with the form's
 * Save, like any other setting, and while it differs from what's saved
 * (changed) it has a dot before it and its name ends "not saved"; the pages
 * not yet moved onto one save it as it's pressed. Its state is written
 * beside it, On or Off, so colour isn't the only signal. Space and Enter
 * press it, as any button.
 *
 * Disabled, it can't be pressed or focused. Locked, it can't be changed
 * either, but it stays focusable and says why beside it, in place of its
 * state, so the reason should say the state too: "Always on for this
 * address".
 */
export function Switch({
  checked,
  onCheckedChange,
  label,
  labelHidden = false,
  disabled = false,
  locked,
  changed,
  className,
}: {
  checked: boolean;
  /** Whether it differs from what's saved, in a settings form. */
  changed?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  /** Its name. Shown before it, unless labelHidden, when only a screen reader reads it. */
  label: string;
  labelHidden?: boolean;
  disabled?: boolean;
  /** Why it can't be changed, shown with a lock in place of its state. */
  locked?: string;
  className?: string;
}) {
  const id = useId();
  const reasonId = `${id}-locked`;
  const isLocked = locked !== undefined;
  return (
    <span className={cx("inline-flex min-w-0 items-center gap-2", className)}>
      {!labelHidden && (
        <label
          htmlFor={id}
          className={cx(
            "text-[13.5px] text-fg",
            disabled || isLocked ? "cursor-not-allowed" : "cursor-pointer",
          )}
        >
          <ChangedMark changed={changed} />
          {label}
          <NotSavedText changed={changed} />
        </label>
      )}
      {labelHidden && <ChangedMark changed={changed} className="mr-0" />}
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-label={labelHidden ? (changed === true ? `${label}${notSaved}` : label) : undefined}
        disabled={disabled}
        aria-disabled={isLocked ? true : undefined}
        aria-describedby={isLocked ? reasonId : undefined}
        onClick={() => {
          if (!isLocked) onCheckedChange?.(!checked);
        }}
        className={cx(
          "group inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-pill p-0.5",
          "bg-surface-3 shadow-[inset_0_0_0_1px_var(--border-strong)] aria-checked:bg-accent aria-checked:shadow-none",
          "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
          "disabled:cursor-not-allowed disabled:opacity-50 aria-disabled:cursor-not-allowed aria-disabled:opacity-50",
          controlMotion,
        )}
      >
        <span
          aria-hidden
          className={cx(
            "size-4 rounded-full bg-fg-3 shadow-sm group-aria-checked:translate-x-4 group-aria-checked:bg-accent-fg",
            controlMotion,
          )}
        />
      </button>
      {isLocked ? (
        <span
          id={reasonId}
          data-switch-reason=""
          className="inline-flex items-center gap-1 text-xs font-medium text-fg-3"
        >
          <Lock aria-hidden size={13} className="shrink-0" />
          {locked}
        </span>
      ) : (
        // The switch says its state to a screen reader itself.
        <span
          aria-hidden
          className={cx(
            "w-[26px] shrink-0 text-[12.5px] font-medium",
            checked ? "text-fg-2" : "text-fg-3",
          )}
        >
          {checked ? "On" : "Off"}
        </span>
      )}
    </span>
  );
}
