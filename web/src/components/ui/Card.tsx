import { useId, type ReactNode } from "react";

import { cx } from "./styles";

/**
 * One object with internal structure, such as an Entra tenant or a group of
 * settings: a head with its title, pills and actions, a body, and an
 * optional footer on --surface-2. With region, it's a landmark named by its
 * title, for a list of objects a screen reader can jump between. The danger
 * tone is for a danger zone, such as Delete this Team: a --danger-border
 * and a red title.
 */
export function Card({
  title,
  pills,
  actions,
  description,
  footer,
  region = false,
  tone = "default",
  className,
  bodyClassName,
  children,
}: {
  title?: ReactNode;
  /** Beside the title: status and classification Pills. */
  pills?: ReactNode;
  /** Right of the title: small buttons acting on the whole card. */
  actions?: ReactNode;
  /** A sentence under the title. */
  description?: ReactNode;
  /** A row of actions or a note, under the body. */
  footer?: ReactNode;
  /** Whether it's a region, named by its title. */
  region?: boolean;
  tone?: "default" | "danger";
  className?: string;
  bodyClassName?: string;
  children?: ReactNode;
}) {
  const titleId = useId();
  const hasHead = title !== undefined || actions !== undefined;
  return (
    <section
      aria-labelledby={region && title !== undefined ? titleId : undefined}
      className={cx(
        "rounded-lg border bg-surface text-fg shadow-sm",
        tone === "danger" ? "border-danger-border" : "border-border",
        className,
      )}
    >
      {hasHead && (
        <div className="border-b border-border px-[18px] py-3.5">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            {title !== undefined && (
              <h2
                id={titleId}
                className={cx(
                  "min-w-0 text-subheading [overflow-wrap:anywhere]",
                  tone === "danger" && "text-danger",
                )}
              >
                {title}
              </h2>
            )}
            {pills}
            {actions !== undefined && (
              <div className="ml-auto flex flex-wrap items-center gap-1.5">{actions}</div>
            )}
          </div>
          {description !== undefined && (
            <p className="mt-1 max-w-[72ch] text-sm text-fg-2">{description}</p>
          )}
        </div>
      )}
      {children !== undefined && (
        <div className={cx("px-[18px] py-4", bodyClassName)}>{children}</div>
      )}
      {footer !== undefined && (
        <div className="flex flex-wrap items-center gap-2 rounded-b-lg border-t border-border bg-surface-2 px-[18px] py-3">
          {footer}
        </div>
      )}
    </section>
  );
}
