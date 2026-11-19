import { useEffect, useState, type CSSProperties } from "react";

// A row of tabs that scrolls sideways fades out at each end with tabs hidden
// past it, so a row wider than a phone shows that it scrolls.

/** How wide the fade at a tab row's hidden edge is. */
const FADE = "32px";

/**
 * Which ends of a row that scrolls sideways have tabs hidden past them:
 * "start", "end", "both", or undefined when it all fits.
 */
export type HiddenEdges = "start" | "end" | "both" | undefined;

/**
 * Tracks which ends of el have content scrolled out of view, as it scrolls
 * and as it, or its content, changes size.
 */
export function useHiddenEdges(el: HTMLElement | null): HiddenEdges {
  const [edges, setEdges] = useState<HiddenEdges>();
  useEffect(() => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const check = () => {
      // Scrolled right-to-left, scrollLeft runs from 0 down to negative.
      const scrolled = Math.abs(el.scrollLeft);
      const start = scrolled > 1;
      const end = scrolled + el.clientWidth < el.scrollWidth - 1;
      setEdges(start && end ? "both" : start ? "start" : end ? "end" : undefined);
    };
    const observer = new ResizeObserver(check);
    observer.observe(el);
    for (const child of el.children) observer.observe(child);
    el.addEventListener("scroll", check, { passive: true });
    return () => {
      observer.disconnect();
      el.removeEventListener("scroll", check);
    };
  }, [el]);
  return edges;
}

/**
 * The mask that fades a tab row out at each end with tabs hidden past it,
 * so a row wider than the page shows that it scrolls. A mask, not a colour
 * over it, so it works on any background.
 */
export function edgeFade(edges: HiddenEdges): CSSProperties | undefined {
  if (edges === undefined) return undefined;
  const from = edges === "end" ? "black" : `transparent, black ${FADE}`;
  const to = edges === "start" ? "black" : `black calc(100% - ${FADE}), transparent`;
  const mask = `linear-gradient(to right, ${from}, ${to})`;
  return { maskImage: mask, WebkitMaskImage: mask };
}
