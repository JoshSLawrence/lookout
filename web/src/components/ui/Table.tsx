import { ChevronRight } from "lucide-react";
import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react";

import { controlMotion, cx } from "./styles";

/** A column heading: its text, or that and how its cells align. */
export type Column =
  | string
  | {
      label: ReactNode;
      /**
       * num: right-aligned tabular numbers. actions: right-aligned, nowrap,
       * its heading always visually hidden.
       */
      kind?: "num" | "actions";
      /** Visually hidden, for a column of expanders. */
      hidden?: boolean;
      className?: string;
    };

const kindStyles = {
  num: "text-right tabular-nums",
  actions: "text-right whitespace-nowrap",
} as const;

/**
 * Whether the Table is stacked, so that its rows and cells state their
 * roles: once they're blocks, a browser may no longer treat them as a
 * table's.
 */
const Stacked = createContext(false);

/** A Table's body rows: a line between rows, and a tint on the one under the pointer. */
const bodyStyles =
  "[&>tr:hover>td]:bg-surface-2/60 [&>tr+tr>td]:border-t [&>tr+tr>td]:border-border";

/**
 * A stacked Table's body: under 640px of the Table's own width, each row a
 * block of its cells, one under another, in column order; from 640px, as
 * any Table's.
 */
const stackedBodyStyles = cx(
  "@min-[40rem]:[&>tr:hover>td]:bg-surface-2/60 @min-[40rem]:[&>tr+tr>td]:border-t @min-[40rem]:[&>tr+tr>td]:border-border",
  "@max-[40rem]:block @max-[40rem]:[&>tr]:block @max-[40rem]:[&>tr]:px-3 @max-[40rem]:[&>tr]:py-2.5",
  "@max-[40rem]:[&>tr+tr]:border-t @max-[40rem]:[&>tr+tr]:border-border @max-[40rem]:[&>tr:hover]:bg-surface-2/60",
  "@max-[40rem]:[&>tr>td]:block @max-[40rem]:[&>tr>td]:min-w-0 @max-[40rem]:[&>tr>td]:p-0",
);

/** Whether the element's content is larger than it, so that it scrolls. */
function useScrolls(ref: RefObject<HTMLElement | null>): boolean {
  const [scrolls, setScrolls] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const check = () => {
      setScrolls(el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight);
    };
    const observer = new ResizeObserver(check);
    observer.observe(el);
    // The table grows as rows arrive, without the container resizing.
    if (el.firstElementChild) observer.observe(el.firstElementChild);
    return () => {
      observer.disconnect();
    };
  }, [ref]);
  return scrolls;
}

/**
 * The name of the part of the page el is in: the first heading of its
 * section, tab panel or main, or the tab panel's own name. Table when
 * there's none.
 */
function surroundingName(el: HTMLElement | null): string {
  let container = el?.parentElement?.closest<HTMLElement>("section, [role=tabpanel], main");
  while (container) {
    const heading = container.querySelector("h1, h2, h3")?.textContent.trim();
    if (heading) return heading;
    const own = container.getAttribute("aria-label");
    if (own) return own;
    container = container.parentElement?.closest<HTMLElement>("section, [role=tabpanel], main");
  }
  return "Table";
}

/**
 * A table in a bordered container. Wide tables scroll inside it, never the
 * page; with maxHeight, it scrolls down inside it too, under a sticky
 * header. A stacked one doesn't scroll sideways: under 640px of its own
 * width, each row's cells stack, and its headings are visually hidden.
 */
export function Table({
  head,
  label,
  maxHeight,
  foot,
  stack = false,
  className,
  children,
}: {
  head: Column[];
  /**
   * The table's accessible name, and its region's once it scrolls. Without
   * it, the region takes the name of the heading the table sits under.
   */
  label?: string;
  maxHeight?: string;
  /** Rows under the body, such as totals: a tfoot on --surface-2. */
  foot?: ReactNode;
  /**
   * Stacks each row's cells where the table is narrower than 640px, as on a
   * phone: for a table whose rows are a sentence, the audit log and each
   * Activity (direction.md §3, Tables). Its rows are Rows and its cells
   * Cells, so that they state their roles.
   */
  stack?: boolean;
  className?: string;
  children: ReactNode;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const scrolls = useScrolls(scroller);
  // Without a label, the region takes the name of the part of the page
  // the table is in, once it scrolls and so becomes a tab stop.
  const [fallback, setFallback] = useState<string>();
  useEffect(() => {
    if (scrolls && label === undefined) setFallback(surroundingName(scroller.current));
  }, [scrolls, label]);
  return (
    <div
      ref={scroller}
      // A table wider than its container, such as on a phone, scrolls
      // inside it, so the keyboard must be able to reach it to scroll it,
      // and a screen reader must be able to say what it is.
      tabIndex={scrolls ? 0 : undefined}
      role={scrolls ? "region" : undefined}
      aria-label={scrolls ? (label ?? fallback) : undefined}
      className={cx(
        "overflow-x-auto rounded-lg border border-border bg-surface shadow-sm",
        // A stacked table measures the container, not the window.
        stack && "@container relative",
        className,
      )}
      style={maxHeight === undefined ? undefined : { maxHeight }}
    >
      <table
        // A stacked table's parts are blocks on a phone, so they state the
        // roles they'd have anyway, at every width.
        role={stack ? "table" : undefined}
        aria-label={label}
        className={cx(
          "w-full border-collapse text-left text-[13.5px]",
          stack && "@max-[40rem]:block",
        )}
      >
        {/* Stacked, the headings are clipped, not removed, so a screen reader still hears each with its cell. */}
        <thead
          role={stack ? "rowgroup" : undefined}
          className={stack ? "@max-[40rem]:sr-only" : undefined}
        >
          <tr role={stack ? "row" : undefined}>
            {head.map((column, i) => {
              const c = typeof column === "string" ? { label: column } : column;
              return (
                <th
                  // Headings can repeat, such as two empty ones.
                  key={i}
                  role={stack ? "columnheader" : undefined}
                  scope="col"
                  className={cx(
                    "sticky top-0 z-[1] border-b border-border bg-surface-2 px-3 py-2.5 text-xs font-medium whitespace-nowrap text-fg-3",
                    c.kind && kindStyles[c.kind],
                    c.className,
                  )}
                >
                  {c.hidden || c.kind === "actions" ? (
                    <span className="sr-only">{c.label}</span>
                  ) : (
                    c.label
                  )}
                </th>
              );
            })}
          </tr>
        </thead>
        <Stacked value={stack}>
          <tbody
            role={stack ? "rowgroup" : undefined}
            className={cx("text-fg", stack ? stackedBodyStyles : bodyStyles)}
          >
            {children}
          </tbody>
          {foot !== undefined && (
            <tfoot
              role={stack ? "rowgroup" : undefined}
              className="border-t border-border bg-surface-2 text-xs text-fg-2"
            >
              {foot}
            </tfoot>
          )}
        </Stacked>
      </table>
    </div>
  );
}

/** A table row. In a stacked Table, it states its role. */
export function Row(props: ComponentProps<"tr">) {
  const stacked = useContext(Stacked);
  return <tr role={stacked ? "row" : undefined} {...props} />;
}

/**
 * A table cell. num and actions align it as their column. In a stacked
 * Table, it states its role.
 */
export function Cell({
  num,
  actions,
  className,
  ...props
}: ComponentProps<"td"> & { num?: boolean; actions?: boolean }) {
  const stacked = useContext(Stacked);
  return (
    <td
      role={stacked ? "cell" : undefined}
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
