import { useId, type ComponentProps, type ReactNode } from "react";

import { cx } from "./styles";

/**
 * One object with internal structure, or a group of settings: a surface
 * with a hairline, an optional heading with actions beside it, and an
 * optional footer on --surface-2, such as a form's submit button. It's a
 * section, named by its heading, so a screen reader lists it as a region.
 */
export function Card({
  title,
  description,
  actions,
  footer,
  className,
  children,
  ...props
}: Omit<ComponentProps<"section">, "title"> & {
  title?: ReactNode;
  description?: ReactNode;
  /** Beside the heading, right-aligned. */
  actions?: ReactNode;
  footer?: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={title === undefined ? undefined : id}
      className={cx(
        "min-w-0 overflow-hidden rounded-lg border border-border bg-surface text-fg shadow-sm",
        className,
      )}
      {...props}
    >
      {(title !== undefined || actions !== undefined) && (
        <div className="flex flex-wrap items-start gap-x-4 gap-y-2 px-[18px] pt-4">
          <div className="min-w-0 flex-[1_1_240px]">
            {title !== undefined && (
              <h2 id={id} className="text-subheading">
                {title}
              </h2>
            )}
            {description !== undefined && (
              <p className="mt-1 max-w-[70ch] text-sm text-fg-2">{description}</p>
            )}
          </div>
          {actions !== undefined && <div className="flex flex-wrap gap-1.5">{actions}</div>}
        </div>
      )}
      <div className="px-[18px] py-4">{children}</div>
      {footer !== undefined && (
        <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border bg-surface-2 px-[18px] py-3">
          {footer}
        </div>
      )}
    </section>
  );
}
