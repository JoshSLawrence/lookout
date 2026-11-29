import {
  Outlet,
  useElementScrollRestoration,
  useRouter,
  useRouterState,
} from "@tanstack/react-router";
import { useEffect, useRef } from "react";

/** How long after Back, Forward or a reload the window may follow the page as it grows. */
const FOLLOW_MS = 15_000;

/** What says the person is moving about the page themselves. */
const ownMoves = ["wheel", "touchstart", "keydown", "pointerdown"] as const;

/** The root route's component: every page, and what keeps its scroll position as it loads. */
export function RouterRoot() {
  return (
    <>
      <ScrollFollower />
      <Outlet />
    </>
  );
}

/**
 * After Back, Forward or a reload, the router puts the window back where its
 * history entry left it once the page has rendered (createAppRouter's
 * scrollRestoration). A page whose list loads again, as it's no longer in
 * the query cache, is short at first, so the window stops short of that
 * place. This follows the page as it grows until the window gets there, or
 * the person scrolls, presses a key or touches the page, or another page
 * opens. It renders nothing.
 */
function ScrollFollower() {
  const router = useRouter();
  const entry = useRouterState({ select: (s) => s.resolvedLocation?.state.__TSR_key });
  // Where the entry now shown left the window, from the router's own record.
  const saved = useElementScrollRestoration({ getElement: () => window });
  const top = saved?.scrollY;
  const left = saved?.scrollX ?? 0;
  // The entry Back, Forward or a reload last reached: at first, the one the
  // page loaded on.
  const traversed = useRef<string | undefined>(router.history.location.state.__TSR_key);
  useEffect(
    () =>
      router.history.subscribe(({ location, action }) => {
        traversed.current =
          action.type === "PUSH" || action.type === "REPLACE"
            ? undefined
            : location.state.__TSR_key;
      }),
    [router],
  );

  useEffect(() => {
    if (entry === undefined || entry !== traversed.current) return;
    // Without a layout, as in tests, nothing grows.
    if (top === undefined || top === 0 || typeof ResizeObserver === "undefined") return;
    const there = () => Math.abs(window.scrollY - top) < 1;
    const observer = new ResizeObserver(() => {
      if (!there()) window.scrollTo({ top, left });
      if (there()) stop();
    });
    const timer = setTimeout(stop, FOLLOW_MS);
    const unsubscribe = router.subscribe("onBeforeNavigate", stop);
    function stop() {
      observer.disconnect();
      clearTimeout(timer);
      unsubscribe();
      for (const move of ownMoves) window.removeEventListener(move, stop, true);
    }
    for (const move of ownMoves) {
      window.addEventListener(move, stop, { capture: true, passive: true });
    }
    observer.observe(document.body);
    return stop;
  }, [router, entry, top, left]);
  return null;
}
