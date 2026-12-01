import { ChevronDown } from "lucide-react";
import { useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from "react";

import { useWidth } from "../../useWidth";
import { Button } from "./Button";
import { DropdownMenu, DropdownMenuItem } from "./DropdownMenu";
import { cx, linkStyles } from "./styles";

/** What the bar says of the selection: "All **25** shown are selected.", the count in bold. */
export interface SelectionWords {
  count: number;
  before: string;
  after: string;
  /** The link to the rest, by number: "Select all 886 that match these filters". */
  link?: string;
}

/** One of the bar's actions. */
export interface SelectionAction {
  /** Its label, which ends in "…", as it opens a dialog. */
  label: string;
  /** Whether it removes something: a red ghost, last. */
  danger?: boolean;
  onClick: () => void;
  ref?: Ref<HTMLButtonElement>;
}

/**
 * Where a table with selection reports itself (bulk-actions.md §3, B): its
 * status line, in a row 40px tall, which the selection bar takes the place
 * of while anything is selected, so the table doesn't move. The bar has
 * the count, its link to the rest, Clear, and the actions, the one that
 * removes last, as a red ghost, and no primary; nothing in it is disabled.
 * It sticks under the top bar as the page scrolls. It's a toolbar, one Tab
 * stop with the arrow keys between its buttons, and focus doesn't move to
 * it when it comes (§11.1). A hidden live region, always there, says what's
 * selected as it changes, and "Selection cleared". Below 640px of its own
 * width its actions take a line of their own; with more than two, the
 * first is a button and the rest are in a More menu, the one that removes
 * last (§11.2).
 */
export function SelectionBar({
  status,
  words,
  label,
  actions,
  onSelectAll,
  onClear,
  stick = true,
}: {
  /** Whether it sticks under the top bar while anything is selected: not in the gallery, which shows several. */
  stick?: boolean;
  /** The list's ListStatus, covered while anything is selected. */
  status: (covered: boolean) => ReactNode;
  /** What's selected, or undefined when nothing is. */
  words: SelectionWords | undefined;
  /** The toolbar's name: "Actions for the selected app registrations". */
  label: string;
  actions: SelectionAction[];
  onSelectAll: () => void;
  onClear: () => void;
}) {
  const said = words && `${words.before}${words.count.toLocaleString()}${words.after}`;
  const announcement = useAnnouncement(said?.replace(/\.$/, ""));
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Below 640px, more than two actions are the first, then More (§11.2).
  const [first, ...rest] = actions;
  const more = width > 0 && width < 640 && actions.length > 2 && first !== undefined;
  const shown = more ? [first] : actions;
  return (
    <div
      ref={root}
      className={cx(
        "mb-2 grid min-h-10 items-center *:[grid-area:1/1]",
        words && stick && "sticky top-[60px] z-20",
      )}
    >
      {status(words !== undefined)}
      {words && (
        <Toolbar
          label={label}
          present={[
            ...(words.link ? [0] : []),
            1,
            ...shown.map((_, i) => 2 + i),
            ...(more ? [2 + shown.length] : []),
          ]}
        >
          {(item) => (
            <div className="@container">
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 rounded-md border border-border-strong bg-surface py-[5px] pr-1.5 pl-3 text-[13px] text-fg-2 shadow-md @max-[40rem]:py-2 @max-[40rem]:pr-2">
                <p className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5">
                  <span>
                    {words.before}
                    <b className="font-semibold text-fg tabular-nums">
                      {words.count.toLocaleString()}
                    </b>
                    {words.after}
                  </span>
                  {words.link && (
                    <button
                      type="button"
                      {...item(0)}
                      onClick={onSelectAll}
                      className={cx("cursor-pointer font-medium", linkStyles)}
                    >
                      {words.link}
                    </button>
                  )}
                  <button
                    type="button"
                    {...item(1)}
                    onClick={onClear}
                    className={cx("cursor-pointer font-medium", linkStyles)}
                  >
                    Clear
                  </button>
                </p>
                {actions.length > 0 && (
                  <div className="flex flex-wrap gap-1.5 @max-[40rem]:w-full">
                    {shown.map((a, i) => (
                      <Button
                        key={a.label}
                        ref={a.ref}
                        size="sm"
                        variant={a.danger ? "danger" : "secondary"}
                        {...item(2 + i)}
                        onClick={a.onClick}
                        className="@max-[40rem]:flex-auto"
                      >
                        {a.label}
                      </Button>
                    ))}
                    {more && (
                      <DropdownMenu
                        align="end"
                        label={`More ${label.charAt(0).toLowerCase()}${label.slice(1)}`}
                        trigger={
                          <Button
                            size="sm"
                            variant="secondary"
                            {...item(2 + shown.length)}
                            className="@max-[40rem]:flex-auto"
                          >
                            More
                            <ChevronDown aria-hidden size={14} />
                          </Button>
                        }
                      >
                        {rest.map((a) => (
                          <DropdownMenuItem key={a.label} danger={a.danger} onSelect={a.onClick}>
                            {a.label}
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenu>
                    )}
                  </div>
                )}
              </div>
            </div>
          )}
        </Toolbar>
      )}
      {/* Polite, as a status line is, without being one: the list's own
          status line, ListStatus, stays the one that counts it. */}
      <p aria-live="polite" aria-atomic="true" className="sr-only" data-selection-announcement>
        {announcement}
      </p>
    </div>
  );
}

/** What the hidden status line says: the selection as it changes, and "Selection cleared" once it ends. */
function useAnnouncement(said: string | undefined): string {
  const [last, setLast] = useState<{ said: string | undefined; out: string }>({
    said,
    out: said ?? "",
  });
  if (last.said !== said) {
    const out = said ?? (last.said === undefined ? "" : "Selection cleared");
    setLast({ said, out });
    return out;
  }
  return last.out;
}

/**
 * A toolbar: one Tab stop, the arrow keys, Home and End between its
 * buttons. item(i) gives the ith its props; present lists those there, in
 * order, so the Tab stop is one that is.
 */
function Toolbar({
  label,
  present,
  children,
}: {
  label: string;
  present: number[];
  children: (
    item: (i: number) => { tabIndex: number; onFocus: () => void; "data-item": number },
  ) => ReactNode;
}) {
  const [active, setActive] = useState<number | undefined>(undefined);
  const root = useRef<HTMLDivElement>(null);
  const items = () => [...(root.current?.querySelectorAll<HTMLElement>("[data-item]") ?? [])];
  // Until one has had focus, or once the one that had has gone, the first is the Tab stop.
  const stop = active !== undefined && present.includes(active) ? active : present[0];
  const onKeyDown = (e: KeyboardEvent) => {
    const all = items();
    const at = all.findIndex((el) => el === document.activeElement);
    if (at < 0) return;
    const next =
      e.key === "ArrowRight" || e.key === "ArrowDown"
        ? (at + 1) % all.length
        : e.key === "ArrowLeft" || e.key === "ArrowUp"
          ? (at - 1 + all.length) % all.length
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? all.length - 1
              : undefined;
    if (next === undefined) return;
    e.preventDefault();
    all[next]?.focus();
  };
  return (
    <div ref={root} role="toolbar" aria-label={label} onKeyDown={onKeyDown}>
      {children((i) => ({
        tabIndex: i === stop ? 0 : -1,
        onFocus: () => {
          setActive(i);
        },
        "data-item": i,
      }))}
    </div>
  );
}
