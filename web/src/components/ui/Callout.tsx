import { CircleAlert, CircleCheck, Info, TriangleAlert, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { cx, toneStyles } from "./styles";

export type CalloutTone = "info" | "warning" | "danger" | "success";

const icons: Record<CalloutTone, LucideIcon> = {
  info: Info,
  warning: TriangleAlert,
  danger: CircleAlert,
  success: CircleCheck,
};

/**
 * An inline notice near what it's about, such as an error with what to do
 * about it. A danger callout is an alert, so a screen reader reads it out
 * when it appears.
 */
export function Callout({
  tone = "info",
  title,
  role,
  icon,
  className,
  children,
}: {
  tone?: CalloutTone;
  title?: ReactNode;
  /** In place of the tone's icon, 16px, such as a spinner while something runs. */
  icon?: ReactNode;
  /** Defaults to alert for danger, and none for the other tones. */
  role?: "alert" | "status" | "none";
  className?: string;
  children?: ReactNode;
}) {
  const Icon = icons[tone];
  const effectiveRole = role ?? (tone === "danger" ? "alert" : undefined);
  return (
    <div
      role={effectiveRole === "none" ? undefined : effectiveRole}
      className={cx("flex gap-2.5 rounded-md px-3 py-2.5 text-[13px]", toneStyles[tone], className)}
    >
      {icon ?? <Icon aria-hidden size={16} className="mt-px shrink-0" />}
      <div className="min-w-0">
        {title !== undefined && <p className="font-semibold">{title}</p>}
        {children}
      </div>
    </div>
  );
}

/** An error to show the person, with what to do about it. */
export function ErrorAlert({ error }: { error: Error | null }) {
  if (!error) return null;
  return (
    <Callout tone="danger" className="mt-4">
      <p>{error.message}</p>
    </Callout>
  );
}

/** A warning, such as a setting that needs attention. */
export function Notice({ children }: { children: ReactNode }) {
  return (
    <Callout tone="warning" className="mt-4">
      <p>{children}</p>
    </Callout>
  );
}
