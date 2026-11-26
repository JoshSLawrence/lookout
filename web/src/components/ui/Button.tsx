import { LoaderCircle, type LucideIcon } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";

import { buttonStyles, cx, type ButtonSize, type ButtonVariant } from "./styles";

export type ButtonProps = ComponentProps<"button"> & {
  variant?: ButtonVariant;
  size?: ButtonSize;
  /** A leading icon, 15px. With no children, it's a square icon button. */
  icon?: LucideIcon;
  /**
   * Whether the button's action is running. Pass it, even as false, to
   * reserve the room the loading state needs, so the button keeps its width.
   */
  loading?: boolean;
  /** The label while loading, present-progressive: "Claiming…". */
  loadingLabel?: ReactNode;
  /**
   * Keeps the button focusable while loading, marked aria-disabled rather
   * than disabled, for a button focus returns to as its action starts,
   * such as a menu's trigger. A disabled button would drop focus to the
   * page. Its click handler, or the menu, must then ignore it meanwhile.
   */
  keepFocus?: boolean;
};

/**
 * A button. While loading, it keeps its width, swaps its icon for a
 * spinner, shows loadingLabel and sets aria-busy.
 */
export function Button({
  variant = "secondary",
  size = "md",
  icon: Icon,
  loading,
  loadingLabel,
  keepFocus = false,
  disabled,
  className,
  children,
  ...props
}: ButtonProps) {
  const busy = loading === true;
  const iconOnly = children === undefined || children === null || children === false;
  const idle = (
    <>
      {Icon && <Icon aria-hidden size={15} className="shrink-0" />}
      {children}
    </>
  );
  return (
    <button
      type="button"
      data-variant={variant}
      className={cx(buttonStyles(variant, size, { iconOnly }), className)}
      disabled={disabled === true || (busy && !keepFocus)}
      aria-disabled={busy && keepFocus ? true : undefined}
      aria-busy={busy ? true : undefined}
      {...props}
    >
      {loading === undefined ? (
        idle
      ) : (
        // Both states share one grid cell, so the button is as wide as the
        // wider of the two, whichever is showing.
        <span className="grid place-items-center">
          <span
            aria-hidden={loading || undefined}
            className={cx(
              "col-start-1 row-start-1 inline-flex items-center gap-1.5",
              loading && "invisible",
            )}
          >
            {idle}
          </span>
          <span
            aria-hidden={!loading || undefined}
            className={cx(
              "col-start-1 row-start-1 inline-flex items-center gap-1.5",
              !loading && "invisible",
            )}
          >
            <LoaderCircle aria-hidden size={14} className="shrink-0 animate-spin" />
            {!iconOnly && (loadingLabel ?? children)}
          </span>
        </span>
      )}
    </button>
  );
}

/**
 * A row of actions: primary first, then secondary, then ghost utilities.
 * It never wraps inside itself. Stacked, it's one column instead, primary
 * on top, each button as wide as the widest, for a table row on a phone.
 */
export function ActionGroup({
  stacked = false,
  className,
  ...props
}: ComponentProps<"div"> & { stacked?: boolean }) {
  return (
    <div
      className={cx(
        stacked ? "inline-grid justify-items-stretch gap-1.5" : "inline-flex items-center gap-1.5",
        "whitespace-nowrap",
        className,
      )}
      {...props}
    />
  );
}
