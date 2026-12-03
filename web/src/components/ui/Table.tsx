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
 * A numeric column's heading as two halves that don't break, split at the
 * space that makes the longer half shortest, so it takes at most two lines:
 * the column can't be narrower than that half. Whether it's one line or
 * two is the browser's table layout. Beside a column that takes the spare
 * width (`w-full`), every other column is as narrow as it can be, so the
 * heading is always two lines, at any width: as on the Overview's Your
 * Teams and the Entra tenants table. Otherwise it's one line where the
 * table has room, and two where it doesn't, as beside a long name. A short
 * one, of 10 characters or fewer, such as "To decide", stays one line, as
 * two would save a few pixels only. Undefined for one that stays one line,
 * or isn't text.
 */
function twoLines(label: ReactNode): [string, string] | undefined {
  if (typeof label !== "string" || label.length <= 10) return undefined;
  let best: number | undefined;
  for (let i = label.indexOf(" "); i !== -1; i = label.indexOf(" ", i + 1)) {
    const longer = Math.max(i, label.length - i - 1);
    if (best === undefined || longer < Math.max(best, label.length - best - 1)) best = i;
  }
  return best === undefined ? undefined : [label.slice(0, best), label.slice(best + 1)];
}

/**
 * Whether the Table is stacked, so that its rows and cells state their
 * roles: once they're blocks, a browser may no longer treat them as a
 * table's.
 */
const Stacked = createContext(false);

/**
 * A Table's body rows: a line between rows, and a tint on the one under the
 * pointer. A selected row is --surface-2, under the pointer or not.
 */
const bodyStyles =
  "[&>tr:hover>td]:bg-surface-2/60 [&>tr+tr>td]:border-t [&>tr+tr>td]:border-border [&>tr[data-selected]>td]:bg-surface-2";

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
  "[&>tr[data-selected]>td]:bg-surface-2 @max-[40rem]:[&>tr[data-selected]]:bg-surface-2",
);

/** The heading's box of a Table with selection (bulk-actions.md §5). */
export interface TableSelection {
  /** Whether no row shown is ticked, some are, or all. */
  head: "none" | "some" | "all";
  /** Its accessible name: "Select all 25 shown". */
  label: string;
  /** Ticks every row shown, or, when all are, unticks them. */
  onToggle: () => void;
}

/** The box column's width and its cells' padding: the whole cell is the box's target. */
const boxColumn = "w-10 min-w-10 p-0";

/**
 * A checkbox that fills its cell, so the target is 40px wide and as tall
 * as the row (WCAG 2.5.8). Shift and a click, or Shift and Space, report
 * shift. indeterminate shows a dash, read as mixed.
 */
function Box({
  checked,
  indeterminate = false,
  label,
  onChange,
  top = false,
}: {
  checked: boolean;
  indeterminate?: boolean;
  label: string;
  onChange: (on: boolean, shift: boolean) => void;
  top?: boolean;
}) {
  const shift = useRef(false);
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = indeterminate;
  }, [indeterminate]);
  return (
    <label
      className={cx(
        "grid min-h-10 w-10 cursor-pointer justify-items-center",
        top ? "items-start pt-3" : "items-center",
      )}
    >
      <input
        ref={ref}
        type="checkbox"
        aria-label={label}
        checked={checked}
        onKeyDown={(e) => {
          shift.current = e.shiftKey;
        }}
        onKeyUp={() => {
          shift.current = false;
        }}
        onClick={(e) => {
          onChange(e.currentTarget.checked, e.shiftKey || shift.current);
        }}
        // The click reports the change, with Shift; this keeps React's checked in step.
        onChange={() => undefined}
        className="m-0 size-4 cursor-pointer accent-accent"
      />
    </label>
  );
}

/**
 * A row's box, the first cell of a Table with selection, named for its
 * row ("Select Payroll API"). top puts it at the top of a row that's a
 * block of lines, as on a phone, beside the name (§11.2); children go
 * under it, in the same 40px, such as the row's expander on a phone, so
 * the name keeps the room a column of their own would take.
 */
export function SelectCell({
  checked,
  label,
  onChange,
  top = false,
  children,
}: {
  checked: boolean;
  label: string;
  /** on is the box's new state; shift, whether Shift was held, to tick the rows between. */
  onChange: (on: boolean, shift: boolean) => void;
  top?: boolean;
  children?: ReactNode;
}) {
  const stacked = useContext(Stacked);
  return (
    <td
      role={stacked ? "cell" : undefined}
      className={cx(boxColumn, top ? "align-top" : "align-middle")}
    >
      <Box checked={checked} label={label} onChange={onChange} top={top} />
      {children !== undefined && <div className="grid justify-items-center pb-2">{children}</div>}
    </td>
  );
}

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
 * page, and a numeric column's heading wraps to two lines rather than
 * widening it; with maxHeight, it scrolls down inside it too, under a sticky
 * header. A stacked one doesn't scroll sideways: under 640px of its own
 * width, each row's cells stack, and its headings are visually hidden.
 */
export function Table({
  head,
  label,
  busy = false,
  maxHeight,
  foot,
  stack = false,
  selection,
  className,
  children,
}: {
  head: Column[];
  /**
   * Gives the table a first column of boxes, its heading the box that
   * ticks the rows shown (bulk-actions.md §5). Each row then starts with a
   * SelectCell, and a selected row has data-selected.
   */
  selection?: TableSelection;
  /**
   * The table's accessible name, and its region's once it scrolls. Without
   * it, the region takes the name of the heading the table sits under.
   */
  label?: string;
  /** Whether its rows are loading, as a skeleton's are (aria-busy). */
  busy?: boolean;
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
        // Relative, so what's placed absolutely inside, such as words only a
        // screen reader hears (sr-only), is clipped by it and can't widen
        // the page.
        "relative overflow-x-auto rounded-lg border border-border bg-surface shadow-sm",
        // A stacked table measures the container, not the window.
        stack && "@container",
        className,
      )}
      style={maxHeight === undefined ? undefined : { maxHeight }}
    >
      <table
        // A stacked table's parts are blocks on a phone, so they state the
        // roles they'd have anyway, at every width.
        role={stack ? "table" : undefined}
        aria-label={label}
        aria-busy={busy || undefined}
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
            {selection && (
              <th
                role={stack ? "columnheader" : undefined}
                scope="col"
                className={cx(
                  "sticky top-0 z-[1] border-b border-border bg-surface-2 align-middle",
                  boxColumn,
                )}
              >
                <Box
                  checked={selection.head === "all"}
                  indeterminate={selection.head === "some"}
                  label={selection.label}
                  onChange={() => {
                    selection.onToggle();
                  }}
                />
              </th>
            )}
            {head.map((column, i) => {
              const c = typeof column === "string" ? { label: column } : column;
              // A numeric column's heading wraps to two lines rather than
              // widening the table (direction.md §3, Tables).
              const halves = c.kind === "num" && !c.hidden ? twoLines(c.label) : undefined;
              return (
                <th
                  // Headings can repeat, such as two empty ones.
                  key={i}
                  role={stack ? "columnheader" : undefined}
                  scope="col"
                  className={cx(
                    "sticky top-0 z-[1] border-b border-border bg-surface-2 px-3 py-2.5 text-xs font-medium text-fg-3",
                    // Its halves don't break, so it's two lines at most.
                    !halves && "whitespace-nowrap",
                    c.kind && kindStyles[c.kind],
                    c.className,
                  )}
                >
                  {halves ? (
                    <>
                      <span className="whitespace-nowrap">{halves[0]}</span>{" "}
                      <span className="whitespace-nowrap">{halves[1]}</span>
                    </>
                  ) : c.hidden || c.kind === "actions" ? (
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
