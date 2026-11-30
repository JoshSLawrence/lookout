import { useLayoutEffect, useState, type RefObject } from "react";

/** The width of an element's content box, as a ResizeObserver reports it. */
function contentWidth(el: HTMLElement): number {
  const style = getComputedStyle(el);
  const sides = [
    style.paddingLeft,
    style.paddingRight,
    style.borderLeftWidth,
    style.borderRightWidth,
  ].reduce((sum, side) => sum + (parseFloat(side) || 0), 0);
  return el.getBoundingClientRect().width - sides;
}

/**
 * The width of ref's element, kept up to date, or 0 until it's measured. While
 * it's hidden, as a tab's panel may be, it's the last width it had. It's
 * measured once before the first paint too, so a layout that depends on it
 * is right in the first frame: a list Back draws whole puts the window
 * back before a ResizeObserver would say how wide it is, and a layout that
 * changed then would move the rows (lists-at-scale.md §4.5).
 */
export function useWidth(ref: RefObject<HTMLElement | null>): number {
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const now = contentWidth(el);
    if (now > 0) setWidth(now);
    const observer = new ResizeObserver(([entry]) => {
      if (entry && entry.contentRect.width > 0) setWidth(entry.contentRect.width);
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [ref]);
  return width;
}
