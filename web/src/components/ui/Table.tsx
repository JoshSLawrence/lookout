import { ChevronRight } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";

import { controlMotion, cx } from "./styles";

/** A column heading: its text, or that and how its cells align. */
export type Column =
  | string
  | {
      label: ReactNode;
      /** num: right-aligned tabular numbers. actions: right-aligned, nowrap. */
      kind?: "num" | "actions";
      /** Visually hidden, for a column of expanders or actions. */
      hidden?: boolean;
      className?: string;
    };

const kindStyles = {
  num: "text-right tabular-nums",
  actions: "text-right whitespace-nowrap",
} as const;

/**
 * A table in a bordered container. Wide tables scroll inside it, never the
 * page; with maxHeight, it scrolls down inside it too, under a sticky
 * header.
 */
export function Table({
  head,
  label,
  maxHeight,
  className,
  children,
}: {
  head: Column[];
  /** The table's accessible name, when nothing on the page labels it. */
  label?: string;
  maxHeight?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      className={cx(
        "overflow-x-auto rounded-lg border border-border bg-surface shadow-sm",
        className,
      )}
      style={maxHeight === undefined ? undefined : { maxHeight }}
    >
      <table aria-label={label} className="w-full border-collapse text-left text-[13.5px]">
        <thead>
          <tr>
            {head.map((column, i) => {
              const c = typeof column === "string" ? { label: column } : column;
              return (
                <th
                  // Headings can repeat, such as two empty ones.
                  key={i}
                  scope="col"
                  className={cx(
                    "sticky top-0 z-[1] border-b border-border bg-surface-2 px-3 py-2.5 text-xs font-medium whitespace-nowrap text-fg-3",
                    c.kind && kindStyles[c.kind],
                    c.className,
                  )}
                >
                  {c.hidden ? <span className="sr-only">{c.label}</span> : c.label}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody className="text-fg [&>tr:hover>td]:bg-surface-2/60 [&>tr+tr>td]:border-t [&>tr+tr>td]:border-border">
          {children}
        </tbody>
      </table>
    </div>
  );
}

/** A table cell. num and actions align it as their column. */
export function Cell({
  num,
  actions,
  className,
  ...props
}: ComponentProps<"td"> & { num?: boolean; actions?: boolean }) {
  return (
    <td
      className={cx(
        "px-2.5 py-[9px] align-middle",
        num && kindStyles.num,
        actions && "text-right whitespace-nowrap",
        className,
      )}
      {...props}
    />
  );
}

/**
 * The button that shows and hides a row's details. Its label names what it
 * shows, such as "the client secrets of Payroll API", after Show or Hide.
 */
export function Expander({
  expanded,
  onToggle,
  label,
  controls,
}: {
  expanded: boolean;
  onToggle: () => void;
  label: string;
  /** The id of the element it shows. */
  controls?: string;
}) {
  return (
    <button
      type="button"
      aria-expanded={expanded}
      aria-controls={controls}
      aria-label={`${expanded ? "Hide" : "Show"} ${label}`}
      onClick={onToggle}
      className={cx(
        "grid size-6 cursor-pointer place-items-center rounded-sm text-fg-3 hover:bg-surface-3 hover:text-fg aria-expanded:rotate-90",
        controlMotion,
        "duration-[180ms]",
      )}
    >
      <ChevronRight aria-hidden size={16} />
    </button>
  );
}
