import { createContext, use, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { PageHeader, TabNav, Tabs, pageWidth, type Tab } from "./ui";

/** Where the open tab's action goes in the page header, once it's there. */
const ActionSlot = createContext<HTMLElement | null>(null);

/**
 * The open tab's own action, such as Register a vault or Refresh, put in the
 * page header, which the tabs share so that changing tab keeps the focus on
 * it. It shows only while its tab is the one open. Outside a TabbedPage it
 * shows nothing.
 */
export function PageAction({ children }: { children: ReactNode }) {
  const slot = use(ActionSlot);
  return slot && createPortal(children, slot);
}

interface HeaderProps {
  /** The page's title, which names its row of tabs too. */
  title: string;
  pills?: ReactNode;
  description?: ReactNode;
  /** What can be done to the page whichever tab is open, after the open tab's own action. */
  actions?: ReactNode;
  /** What's said of the page whichever tab is open, between its header and its tabs. */
  notices?: ReactNode;
}

/** Tabs that are routes of their own: a Link for each, over the router's Outlet. */
interface RoutedTabs {
  /** A Link for each tab, with tabStyles. */
  tabs: ReactNode;
  /** The open tab, such as the router's Outlet. */
  children: ReactNode;
}

/** Tabs of one route, such as those ?tab= opens. Every panel stays mounted (Tabs). */
interface LocalTabs {
  tabs: Tab[];
  /** The open tab's value. */
  open: string;
  onOpen: (value: string) => void;
}

/**
 * A page of tabs: one header, with the open tab's PageAction and then the
 * page's own actions, over a row of tabs, over the open tab. The tabs are
 * routes of their own, or parts of one route.
 */
export function TabbedPage(props: HeaderProps & (RoutedTabs | LocalTabs)) {
  const { title, pills, description, actions, notices } = props;
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={title}
        pills={pills}
        description={description}
        actions={
          <>
            <div ref={setSlot} data-action-slot className="contents" />
            {actions}
          </>
        }
        className="mb-0"
      />
      {notices}
      {"open" in props ? (
        <Tabs
          label={title}
          className="mt-4"
          value={props.open}
          onValueChange={props.onOpen}
          tabs={props.tabs.map((t) => ({
            ...t,
            // The other panels are mounted too, with nothing in the header.
            content: (
              <ActionSlot value={t.value === props.open ? slot : null}>{t.content}</ActionSlot>
            ),
          }))}
        />
      ) : (
        <>
          <div className="border-b border-border">
            <TabNav label={title}>{props.tabs}</TabNav>
          </div>
          <div className="pt-5">
            <ActionSlot value={slot}>{props.children}</ActionSlot>
          </div>
        </>
      )}
    </main>
  );
}
