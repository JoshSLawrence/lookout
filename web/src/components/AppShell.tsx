import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Outlet, useNavigate, useParams } from "@tanstack/react-router";
import { Menu, RefreshCw, TriangleAlert } from "lucide-react";
import { Dialog as RadixDialog } from "radix-ui";
import { useEffect, useRef, useState, type ReactNode } from "react";

import { entraTenantsQuery, signOut } from "../api/queries";
import { cantSync, lastSyncFailed } from "../entraTenants";
import { formatLag } from "../labels";
import { clearSignedOut, markSignedOut } from "../signIn";
import { Breadcrumbs } from "./Breadcrumbs";
import { HelpMenu } from "./HelpMenu";
import { Sidebar } from "./Sidebar";
import { SignOutContext, type SignOut } from "./SignOut";
import { Button, LeaveGuards, LeaveGuardsContext, pageWidth } from "./ui";

// Below this width the sidebar is a drawer (direction.md §3).
const drawerQuery = "(width < 860px)";

/**
 * The frame around every signed-in page: the sidebar, and a top bar with
 * the breadcrumbs, the last sync and the Help menu. On a phone the sidebar is a drawer
 * that the top bar's menu button opens.
 */
export function AppShell({
  children = <Outlet />,
}: {
  /** The page, when it isn't a route's. */
  children?: ReactNode;
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [drawerOpen, setDrawerOpen] = useState(false);
  // The settings forms on the page, which Sign out asks before it ends the
  // session, as the router can't once the session has gone.
  const [leaveGuards] = useState(() => new LeaveGuards());
  // Whether Sign out is waiting for the forms' answer, so a second press,
  // such as during a save, doesn't sign out twice.
  const confirming = useRef(false);
  const signOutMutation = useMutation({
    // Recorded first, so a request that finds the session gone before the
    // navigation below lands on the signed-out page too.
    mutationFn: () => {
      markSignedOut();
      return signOut();
    },
    onError: clearSignedOut,
    onSuccess: async () => {
      queryClient.clear();
      // The signed-out page, which doesn't sign straight back in.
      await navigate({ to: "/sign-in", search: { signedOut: true } });
    },
  });
  const signOutControl: SignOut = {
    signOut: () => {
      if (confirming.current || signOutMutation.isPending) return;
      confirming.current = true;
      void leaveGuards
        .confirm()
        .then((leave) => {
          if (leave) signOutMutation.mutate();
        })
        .finally(() => {
          confirming.current = false;
        });
    },
    signingOut: signOutMutation.isPending,
  };
  const sidebar = (
    <Sidebar onSignOut={signOutControl.signOut} signingOut={signOutControl.signingOut} />
  );

  // A window widened past the phone layout shows the sidebar beside the
  // page, so the drawer closes.
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const media = window.matchMedia(drawerQuery);
    const onChange = () => {
      if (!media.matches) setDrawerOpen(false);
    };
    media.addEventListener("change", onChange);
    return () => {
      media.removeEventListener("change", onChange);
    };
  }, []);

  return (
    <div className="min-h-dvh min-[860px]:grid min-[860px]:grid-cols-[248px_minmax(0,1fr)]">
      <div className="sticky top-0 h-dvh border-r border-border max-[860px]:hidden">{sidebar}</div>
      <RadixDialog.Root open={drawerOpen} onOpenChange={setDrawerOpen}>
        <div className="min-w-0">
          <header className="sticky top-0 z-30 flex h-[52px] items-center gap-3 border-b border-border bg-bg/85 px-4 backdrop-blur-md min-[860px]:px-6 min-[1024px]:px-8">
            <RadixDialog.Trigger asChild>
              <Button
                variant="ghost"
                icon={Menu}
                aria-label="Open navigation"
                className="-ml-2 min-[860px]:hidden"
              />
            </RadixDialog.Trigger>
            <Breadcrumbs />
            <div className="ml-auto flex shrink-0 items-center gap-2">
              <SyncStatus />
              <HelpMenu />
            </div>
          </header>
          {signOutMutation.isError && (
            <p role="alert" className={`${pageWidth} pt-4 text-sm text-danger`}>
              {signOutMutation.error.message}
            </p>
          )}
          <LeaveGuardsContext value={leaveGuards}>
            <SignOutContext value={signOutControl}>{children}</SignOutContext>
          </LeaveGuardsContext>
        </div>
        <RadixDialog.Portal>
          {/* Its scrim and itself in one element of the body, as a Dialog's are (ui/Dialog.tsx). */}
          <div>
            <RadixDialog.Overlay
              data-testid="drawer-scrim"
              className="fixed inset-0 z-50 bg-scrim data-[state=open]:animate-fade-in min-[860px]:hidden"
            />
            <RadixDialog.Content
              aria-describedby={undefined}
              // Following a link in it, to a page or another Organization,
              // closes it. Its menus are portals, but their clicks bubble here
              // through React.
              onClick={(e) => {
                if (e.target instanceof Element && e.target.closest("a[href]")) {
                  setDrawerOpen(false);
                }
              }}
              className="fixed inset-y-0 left-0 z-50 w-[280px] max-w-[85vw] border-r border-border shadow-lg data-[state=open]:animate-drawer-in min-[860px]:hidden"
            >
              <RadixDialog.Title className="sr-only">Navigation</RadixDialog.Title>
              {sidebar}
            </RadixDialog.Content>
          </div>
        </RadixDialog.Portal>
      </RadixDialog.Root>
    </div>
  );
}

/**
 * When Lookout last synced the open Organization's Entra tenants: the
 * longest ago of them, so a stale one isn't hidden by a fresh one.
 */
function SyncStatus() {
  const { orgSlug } = useParams({ strict: false });
  const tenants = useQuery({
    ...entraTenantsQuery(orgSlug ?? ""),
    enabled: orgSlug !== undefined,
    refetchInterval: 30_000,
  });
  if (orgSlug === undefined || !tenants.data || tenants.data.length === 0) return null;

  // Danger only for what the Overview counts; a warning for a sync that
  // failed once.
  const cant = tenants.data.some(cantSync);
  const failed = cant || tenants.data.some(lastSyncFailed);
  const lags = tenants.data.map((t) => t.sync.lagSeconds);
  const text = cant
    ? "Can’t sync"
    : failed
      ? "Last sync failed"
      : lags.some((lag) => lag === null)
        ? "Not synced yet"
        : `Synced ${formatLag(Math.max(...(lags as number[])))} ago`;
  const Icon = failed ? TriangleAlert : RefreshCw;

  return (
    <p className="flex shrink-0 items-center gap-1.5 text-[12.5px] whitespace-nowrap text-fg-2 max-[860px]:hidden">
      <Icon
        aria-hidden
        size={14}
        className={cant ? "text-danger" : failed ? "text-warning-soft-fg" : "text-fg-3"}
      />
      {text}
    </p>
  );
}
