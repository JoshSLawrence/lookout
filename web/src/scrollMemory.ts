import { useRouter } from "@tanstack/react-router";
import { useEffect } from "react";

import { EntryMemory, entryKey } from "./entryMemory";

/** How long after Back or Forward the window may follow the page as it grows. */
const FOLLOW_MS = 15_000;

/** What says the person is moving about the page themselves. */
const ownMoves = ["wheel", "touchstart", "keydown", "pointerdown"] as const;

/** Where the window was when each history entry was left, by the entry's key. */
const scrolled = new EntryMemory<{ left: number; top: number }>();

/** What openAtTop asks of the scroll memory RouterRoot runs, while it runs. */
let running: { openAtTop: (entry: string) => void } | undefined;

/**
 * Opens the page of the entry Back or Forward just returned to at the top,
 * rather than where it was left, and stops following it as it grows: for a
 * paged list that comes back without its rows, which opens at its first
 * page, at the top (lists-at-scale.md §4.5). Anywhere else, such as on an
 * entry a filter changed, it does nothing.
 */
export function openAtTop(entry: string) {
  running?.openAtTop(entry);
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
 * pass. A paged list, which comes back whole or at its first page, asks for
 * the top instead with openAtTop.
 */
export function useScrollMemory() {
  const router = useRouter();
  useEffect(() => {
    // The browser's own restoring would fight this one.
    const before = window.history.scrollRestoration;
    window.history.scrollRestoration = "manual";

    // The entry Back or Forward last reached, until it has rendered.
    let traversed: string | undefined;
    // The entry Back or Forward last reached, while the history is on it.
    let returnedTo: string | undefined;
    // The entry the router rendered last, and those to open at the top once
    // they render.
    let rendered: string | undefined;
    const toTop = new Set<string>();
    // The entry the history is on, and those replaced since the last page
    // rendered, which aren't left: they're the same entry under a new key.
    let current = entryKey(router.history.location);
    const replaced = new Set<string>();
    const unsubscribeHistory = router.history.subscribe(({ location, action }) => {
      const key = entryKey(location);
      if (action.type === "REPLACE") {
        replaced.add(current);
        EntryMemory.replaced(current, key);
      }
      traversed = action.type === "PUSH" || action.type === "REPLACE" ? undefined : key;
      returnedTo = traversed;
      current = key;
    });
    // Where the window is as an entry is left, before the next page renders.
    const unsubscribeLeave = router.subscribe("onBeforeLoad", ({ fromLocation }) => {
      if (fromLocation && !replaced.has(entryKey(fromLocation))) {
        scrolled.set(entryKey(fromLocation), { left: window.scrollX, top: window.scrollY });
      }
    });
    let stopFollowing: (() => void) | undefined;
    // After the router's own, which puts a page it opens at the top.
    const unsubscribeRendered = router.subscribe("onRendered", ({ toLocation }) => {
      replaced.clear();
      stopFollowing?.();
      const key = entryKey(toLocation);
      rendered = key;
      const atTop = toTop.has(key);
      toTop.clear();
      const saved = traversed === key && !atTop ? scrolled.get(key) : undefined;
      traversed = undefined;
      if (atTop) window.scrollTo({ left: 0, top: 0 });
      if (saved) stopFollowing = follow(saved);
    });
    running = {
      openAtTop: (entry) => {
        if (entry !== returnedTo) return;
        if (entry !== rendered) {
          toTop.add(entry);
          return;
        }
        stopFollowing?.();
        window.scrollTo({ left: 0, top: 0 });
      },
    };
    const unsubscribeNext = router.subscribe("onBeforeNavigate", () => {
      stopFollowing?.();
    });
    return () => {
      running = undefined;
      stopFollowing?.();
      unsubscribeHistory();
      unsubscribeLeave();
      unsubscribeRendered();
      unsubscribeNext();
      window.history.scrollRestoration = before;
    };
  }, [router]);
}

/**
 * Scrolls the window to where it was, and on as the page grows; answers how
 * to stop. Moving the window any other way, such as by its scrollbar,
 * stops it too.
 */
function follow({ left, top }: { left: number; top: number }): () => void {
  window.scrollTo({ left, top });
  const there = () => Math.abs(window.scrollY - top) < 1;
  // Without a layout, as in tests, nothing grows.
  if (there() || typeof ResizeObserver === "undefined") return () => undefined;
  const root = document.documentElement;
  // The browser keeps what's in view where it is as the page grows above it
  // (scroll anchoring), which moves the window by part of what the page
  // grew. While this follows, it doesn't, so the page moves the window by
  // itself only by cutting it short.
  const anchoring = root.style.overflowAnchor;
  root.style.overflowAnchor = "none";
  const height = () => root.scrollHeight;
  // Where this last put the window, which the page may have cut short, and
  // how tall the page was then.
  let put = window.scrollY;
  let tall = height();
  const reach = () => {
    if (!there()) window.scrollTo({ left, top });
    put = window.scrollY;
    tall = height();
    if (there()) stop();
  };
  const observer = new ResizeObserver(reach);
  // The window moved from where this put it. The page moves it by itself
  // only by cutting it short, so the window is at the page's new end. Any
  // other move is the person's, by the scrollbar, find in page or assistive
  // tech, and stops this, even when the page grew at the same moment.
  const moved = () => {
    const y = window.scrollY;
    if (Math.abs(y - put) < 1) return;
    const now = height();
    // Within a pixel and a half, as a zoomed page scrolls by fractions.
    const clamped = now < tall && Math.abs(y - (now - root.clientHeight)) <= 1.5;
    if (clamped) reach();
    else stop();
  };
  const timer = setTimeout(stop, FOLLOW_MS);
  function stop() {
    root.style.overflowAnchor = anchoring;
    observer.disconnect();
    clearTimeout(timer);
    window.removeEventListener("scroll", moved);
    for (const move of ownMoves) window.removeEventListener(move, stop, true);
  }
  for (const move of ownMoves) {
    window.addEventListener(move, stop, { capture: true, passive: true });
  }
  window.addEventListener("scroll", moved, { passive: true });
  observer.observe(document.body);
  return stop;
}
