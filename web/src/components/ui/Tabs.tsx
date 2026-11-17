import { Tabs as RadixTabs } from "radix-ui";
import { useState, type ReactNode } from "react";

import { cx, tabStyles } from "./styles";

const listStyles = "flex gap-0.5 overflow-x-auto [scrollbar-width:thin]";

/**
 * Routed tabs: a row of TanStack Links, each with tabStyles, that marks the
 * open page's tab. Labels never wrap; a row wider than the page scrolls
 * sideways. The line under the row belongs to what it sits in, so it can run
 * the full width of the page.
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
  return (
    <nav aria-label={label} className={cx("mt-4", listStyles, className)}>
      {children}
    </nav>
  );
}

/**
 * A count beside a tab's label, such as pending Claim requests. A screen
 * reader reads it after a comma: "Members, 4".
 */
export function TabCount({ children }: { children: ReactNode }) {
  return (
    <>
      <span className="sr-only">, </span>
      <span className="ml-1.5 rounded-pill bg-neutral-soft px-1.5 py-px text-[11px] text-neutral-soft-fg">
        {children}
      </span>
    </>
  );
}

export interface Tab {
  value: string;
  label: ReactNode;
  count?: number;
  content: ReactNode;
}

/**
 * Local tabs, for views within one page. The arrow keys move between them,
 * and selecting one shows its panel. Every panel stays mounted, hidden
 * unless selected, so each tab's aria-controls points at a real element and
 * a panel keeps its state, such as a half-filled form, between visits.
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
  return (
    <RadixTabs.Root
      value={selected}
      onValueChange={(v) => {
        setUncontrolled(v);
        onValueChange?.(v);
      }}
      className={className}
    >
      <RadixTabs.List aria-label={label} className={cx(listStyles, "border-b border-border")}>
        {tabs.map((t) => (
          <RadixTabs.Trigger key={t.value} value={t.value} className={tabStyles}>
            {t.label}
            {t.count !== undefined && <TabCount>{t.count}</TabCount>}
          </RadixTabs.Trigger>
        ))}
      </RadixTabs.List>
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
