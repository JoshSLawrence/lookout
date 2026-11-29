import { Outlet, useRouter } from "@tanstack/react-router";
import { useEffect } from "react";

import { EntryMemory, entryKey } from "./entryMemory";

/** How long after Back or Forward the window may follow the page as it grows. */
const FOLLOW_MS = 15_000;

/** What says the person is moving about the page themselves. */
const ownMoves = ["wheel", "touchstart", "keydown", "pointerdown"] as const;

/** Where the window was when each history entry was left, by the entry's key. */
const scrolled = new EntryMemory<{ left: number; top: number }>();

/** The root route's component: every page, and what returns the window to where it was. */
export function RouterRoot() {
  useScrollMemory();
  return <Outlet />;
}

/**
 * Back and Forward return the window to where its history entry left it
 * (direction.md §3, Back and Forward), from memory: nothing goes in browser
 * storage, so a reload or a new tab starts at the top. The router's own
 * scroll restoration would keep its positions in session storage, so it's
 * off; the router still puts a page it opens at the top, or leaves a tab
 * where it is.
 *
 * A page whose list loads again, as it's no longer in the query cache, is
 * short at first, so the window stops short of its place. It follows the
 * page as it grows until the window gets there, or the person scrolls,
 * presses a key or touches the page, or another page opens, or 15 seconds
 * pass.
 */
function useScrollMemory() {
  const router = useRouter();
  useEffect(() => {
    // The browser's own restoring would fight this one.
    const before = window.history.scrollRestoration;
    window.history.scrollRestoration = "manual";

    // The entry Back or Forward last reached, until it has rendered.
    let traversed: string | undefined;
    const unsubscribeHistory = router.history.subscribe(({ location, action }) => {
      traversed =
        action.type === "PUSH" || action.type === "REPLACE" ? undefined : entryKey(location);
    });
    // Where the window is as an entry is left, before the next page renders.
    const unsubscribeLeave = router.subscribe("onBeforeLoad", ({ fromLocation }) => {
      if (fromLocation) {
        scrolled.set(entryKey(fromLocation), { left: window.scrollX, top: window.scrollY });
      }
    });
    let stopFollowing: (() => void) | undefined;
    // After the router's own, which puts a page it opens at the top.
    const unsubscribeRendered = router.subscribe("onRendered", ({ toLocation }) => {
      stopFollowing?.();
      const key = entryKey(toLocation);
      const saved = traversed === key ? scrolled.get(key) : undefined;
      traversed = undefined;
      if (saved) stopFollowing = follow(saved);
    });
    const unsubscribeNext = router.subscribe("onBeforeNavigate", () => {
      stopFollowing?.();
    });
    return () => {
      stopFollowing?.();
      unsubscribeHistory();
      unsubscribeLeave();
      unsubscribeRendered();
      unsubscribeNext();
      window.history.scrollRestoration = before;
    };
  }, [router]);
}

/** Scrolls the window to where it was, and on as the page grows; answers how to stop. */
function follow({ left, top }: { left: number; top: number }): () => void {
  window.scrollTo({ left, top });
  const there = () => Math.abs(window.scrollY - top) < 1;
  // Without a layout, as in tests, nothing grows.
  if (there() || typeof ResizeObserver === "undefined") return () => undefined;
  const observer = new ResizeObserver(() => {
    if (!there()) window.scrollTo({ left, top });
    if (there()) stop();
  });
  const timer = setTimeout(stop, FOLLOW_MS);
  function stop() {
    observer.disconnect();
    clearTimeout(timer);
    for (const move of ownMoves) window.removeEventListener(move, stop, true);
  }
  for (const move of ownMoves) {
    window.addEventListener(move, stop, { capture: true, passive: true });
  }
  observer.observe(document.body);
  return stop;
}
