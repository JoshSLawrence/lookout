import type { ReactNode } from "react";

import { cx, toneStyles, type Tone } from "./styles";

export type PillTone = Tone | "outline";

/**
 * A status or classification. A dot marks a status (Expires in 1 day,
 * Active); none marks a classification (Managed, Team owner). Outline is for
 * a value that isn't a status (Yes, No expiry). The text always says what
 * the colour does.
 */
export function Pill({
  tone = "neutral",
  dot = false,
  className,
  children,
}: {
  tone?: PillTone;
  dot?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <span
      className={cx(
        "inline-flex h-[22px] items-center gap-[5px] rounded-pill px-2 text-[11.5px] leading-none font-medium whitespace-nowrap",
        tone === "outline"
          ? "bg-transparent text-fg-2 shadow-[inset_0_0_0_1px_var(--border-strong)]"
          : toneStyles[tone],
        className,
      )}
    >
      {dot && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-current opacity-80" />}
      {children}
    </span>
  );
}

/** A neutral Pill with no dot, for counts and classifications. */
export function Badge({ children }: { children: ReactNode }) {
  return <Pill>{children}</Pill>;
}
