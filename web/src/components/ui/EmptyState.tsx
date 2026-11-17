import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { cx } from "./styles";

/**
 * What a list shows when it has nothing in it: "nothing yet", with an
 * action to add the first, or "nothing matches", with Clear filters.
 */
export function EmptyState({
  icon: Icon,
  title,
  action,
  className,
  children,
}: {
  icon?: LucideIcon;
  title: ReactNode;
  /** One small primary button, such as Create a Team or Clear filters. */
  action?: ReactNode;
  className?: string;
  /** One sentence. */
  children?: ReactNode;
}) {
  return (
    <div
      className={cx(
        "rounded-lg border border-dashed border-border-strong bg-surface px-5 py-7 text-center text-fg-2",
        className,
      )}
    >
      {Icon && <Icon aria-hidden size={28} className="mx-auto mb-2 text-fg-3" />}
      <p className="text-subheading text-fg">{title}</p>
      {children !== undefined && <p className="mx-auto mt-1 max-w-[60ch]">{children}</p>}
      {action !== undefined && <div className="mt-3">{action}</div>}
    </div>
  );
}
