import { useId, type ReactNode } from "react";

import { cx } from "./styles";

/**
 * One object with internal structure, such as a summary in a page's rail:
 * a titled head, a body, and an optional footer of small actions. Danger is
 * for a danger zone, such as Delete this Team.
 */
export function Card({
  title,
  description,
  actions,
  footer,
  tone,
  className,
  children,
}: {
  title: ReactNode;
  /** A line under the title. */
  description?: ReactNode;
  /** Beside the title, such as a status Pill. */
  actions?: ReactNode;
  /** Small actions under the body, such as Edit. */
  footer?: ReactNode;
  tone?: "danger";
  className?: string;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className={cx(
        "rounded-lg border bg-surface shadow-sm",
        tone === "danger"
          ? "border-[color-mix(in_srgb,var(--danger)_35%,var(--border))]"
          : "border-border",
        className,
      )}
    >
      <div className="border-b border-border px-[18px] py-3.5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h2
            id={id}
            className={cx("min-w-0 flex-1 text-subheading", tone === "danger" && "text-danger")}
          >
            {title}
          </h2>
          {actions}
        </div>
        {description !== undefined && <p className="mt-1 text-sm text-fg-2">{description}</p>}
      </div>
      <div className="px-[18px] py-4">{children}</div>
      {footer !== undefined && (
        <div className="flex flex-wrap gap-2 rounded-b-lg border-t border-border bg-surface-2 px-[18px] py-3">
          {footer}
        </div>
      )}
    </section>
  );
}
