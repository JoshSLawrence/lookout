import { Tabs as RadixTabs } from "radix-ui";
import { useRef, useState, type FocusEvent, type ReactNode } from "react";

import { edgeFade, useHiddenEdges } from "./edgeFade";
import { cx, tabStyles } from "./styles";

// The scroll padding is the fade's width (edgeFade.ts), so a tab scrolled
// into view, and its focus ring, stop clear of the fade. A row scrolls in
// whole pixels while its tabs end at fractions of one, so a pixel of padding
// at its end lets the last tab, scrolled to, sit wholly inside it.
const listStyles = "flex gap-0.5 overflow-x-auto scroll-px-8 pe-px [scrollbar-width:thin]";

/**
 * Sends focus that comes into the row from outside it, by Tab or Shift+Tab,
 * to the open tab, as the ARIA authoring practices say, rather than to the
 * tab the arrow keys last left it on, where Radix's one stop in the row
 * stays. Inside the row, Tab and Shift+Tab still leave it, as from the open
 * tab. Returns whether it moved focus.
 */
function enterOpenTab(event: FocusEvent<HTMLElement>): boolean {
  const row = event.currentTarget;
  const from = event.relatedTarget;
  if (from instanceof Node && row.contains(from)) return false;
  const tab = event.target;
  if (!(tab instanceof HTMLElement) || tab.getAttribute("role") !== "tab") return false;
  if (tab.getAttribute("aria-selected") === "true") return false;
  const open = row.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
  if (!open) return false;
  open.focus();
  return true;
}

/**
 * Brings the tab that takes focus, such as by the arrow keys, fully into
 * view in a row that scrolls sideways.
 */
function revealFocused(event: FocusEvent<HTMLElement>) {
  if (event.target instanceof HTMLElement && event.target !== event.currentTarget) {
    event.target.scrollIntoView({ inline: "nearest", block: "nearest" });
  }
}

/**
 * Routed tabs: a row of TanStack Links, each with tabStyles, that marks the
 * open page's tab. Labels never wrap; a row wider than the page scrolls
 * sideways, fading out at each end with tabs hidden past it. The line under
 * the row belongs to what it sits in, so it can run the full width of the
 * page.
 */
export function TabNav({
  label,
  className,
  children,
}: {
  label: string;
  className?: string;
  children: ReactNode;
}) {
  const [row, setRow] = useState<HTMLElement | null>(null);
  const edges = useHiddenEdges(row);
  return (
    <nav
      ref={setRow}
      onFocus={revealFocused}
      aria-label={label}
      data-hidden-edges={edges}
      style={edgeFade(edges)}
      className={cx("mt-4", listStyles, className)}
    >
      {children}
    </nav>
  );
}

/**
 * A count beside a tab's label, such as pending Claim requests. It's only
 * what the eye sees: the tab's aria-label says it, after a comma, as
 * "Members, 4". A visually hidden ", " inside the tab would do in some
 * browsers, but Chromium puts a space before anything positioned out of
 * the flow, which made it "Members , 4". A real space comes before it, so
 * the visible text, "Members 4", is two words, as the name's are.
 */
export function TabCount({ children }: { children: ReactNode }) {
  return (
    <>
      {" "}
      <span className="ml-0.5 rounded-pill bg-neutral-soft px-1.5 py-px text-[11px] text-neutral-soft-fg">
        {children}
      </span>
    </>
  );
}

export interface Tab {
  value: string;
  label: string;
  count?: number;
  /** What the count counts, read after it, such as "pending": "Invitations, 2 pending". */
  countLabel?: string;
  content: ReactNode;
}

/** A tab's name with its count, such as "Members, 4" or "Invitations, 2 pending". */
function tabName({ label, count, countLabel }: Tab): string | undefined {
  if (count === undefined) return undefined;
  return `${label}, ${String(count)}${countLabel === undefined ? "" : ` ${countLabel}`}`;
}

/**
 * Local tabs, for views within one page. The arrow keys, Home and End move
 * focus between them, and Enter, Space or a click opens one, showing its
 * panel: activation is manual, so passing a tab neither loads its panel
 * nor, where the open tab lives in the URL, opens a history entry for it.
 * Tab and Shift+Tab into the row land on the open tab, wherever the arrows
 * left focus, and Tab from any tab goes on to the open panel. A row wider than the page scrolls sideways, fading out at
 * each end with tabs hidden past it. Every panel stays mounted, hidden
 * unless selected, so each tab's aria-controls points at a real element
 * and a panel keeps its state, such as a half-filled form, between visits.
 */
export function Tabs({
  label,
  tabs,
  value,
  defaultValue,
  onValueChange,
  className,
}: {
  label: string;
  tabs: Tab[];
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  className?: string;
}) {
  const [uncontrolled, setUncontrolled] = useState(defaultValue ?? tabs[0]?.value ?? "");
  const selected = value ?? uncontrolled;
  const [row, setRow] = useState<HTMLDivElement | null>(null);
  // A tab pressed with a pointer takes focus before it's open, so focus
  // that comes from one stays where it lands, rather than going to the open
  // tab as focus from Tab or Shift+Tab does.
  const pointing = useRef(false);
  const edges = useHiddenEdges(row);
  return (
    <RadixTabs.Root
      value={selected}
      activationMode="manual"
      onValueChange={(v) => {
        setUncontrolled(v);
        onValueChange?.(v);
      }}
      className={className}
    >
      {/* The line under the row stays whole where the tabs fade. */}
      <div className="border-b border-border">
        <RadixTabs.List
          ref={setRow}
          onPointerDown={() => {
            // Until the task that presses it is over, which is when the
            // pressed tab takes focus.
            pointing.current = true;
            setTimeout(() => {
              pointing.current = false;
            }, 0);
          }}
          onFocus={(event) => {
            if (pointing.current || !enterOpenTab(event)) revealFocused(event);
          }}
          aria-label={label}
          data-hidden-edges={edges}
          style={edgeFade(edges)}
          className={listStyles}
        >
          {tabs.map((t) => (
            <RadixTabs.Trigger
              key={t.value}
              value={t.value}
              aria-label={tabName(t)}
              className={tabStyles}
            >
              {t.label}
              {t.count !== undefined && <TabCount>{t.count}</TabCount>}
            </RadixTabs.Trigger>
          ))}
        </RadixTabs.List>
      </div>
      {tabs.map((t) => (
        <RadixTabs.Content
          key={t.value}
          value={t.value}
          forceMount
          hidden={t.value !== selected}
          className="pt-5"
        >
          {t.content}
        </RadixTabs.Content>
      ))}
    </RadixTabs.Root>
  );
}
