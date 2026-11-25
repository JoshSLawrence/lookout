import { createContext, use, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { PageHeader, TabNav, pageWidth } from "./ui";

/** Where the open tab's action goes in the page header, once it's there. */
const ActionSlot = createContext<HTMLElement | null>(null);

/**
 * The open tab's own action, such as Register a vault or Refresh, put in the
 * page header, which the tabs share so that changing tab keeps the focus on
 * it. A tab renders it only while it's the one open. Outside a TabbedPage it
 * shows nothing.
 */
export function PageAction({ children }: { children: ReactNode }) {
  const slot = use(ActionSlot);
  return slot && createPortal(children, slot);
}

/**
 * A page whose tabs are routes of their own: one header, with the page's
 * actions, then the open tab's PageAction, over a row of tabs, over the open
 * tab.
 */
export function TabbedPage({
  title,
  pills,
  description,
  actions,
  tabs,
  children,
}: {
  /** The page's title, which names its row of tabs too. */
  title: string;
  pills?: ReactNode;
  description?: ReactNode;
  /** What can be done to the page whichever tab is open. */
  actions?: ReactNode;
  /** A Link for each tab, with tabStyles. */
  tabs: ReactNode;
  /** The open tab, such as the router's Outlet. */
  children: ReactNode;
}) {
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={title}
        pills={pills}
        description={description}
        actions={
          <>
            {actions}
            <div ref={setSlot} data-action-slot className="contents" />
          </>
        }
        className="mb-0"
      />
      <div className="border-b border-border">
        <TabNav label={title}>{tabs}</TabNav>
      </div>
      <div className="pt-5">
        <ActionSlot value={slot}>{children}</ActionSlot>
      </div>
    </main>
  );
}
