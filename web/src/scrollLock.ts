/**
 * Keeps --scrollbar-width on the root element as the width the window's
 * scrollbar takes, for the scroll lock in index.css: while a dialog or the
 * drawer is open, the body hides the scrollbar and makes up for it with a
 * margin this wide, so the page behind doesn't move.
 *
 * Radix's scroll-lock library measures it and injects a <style> with it,
 * which the CSP blocks. A property set through the CSSOM, as here, isn't
 * inline style to the CSP.
 *
 * It's measured whenever the root's size changes, as when a scrollbar comes
 * or goes, except while the page is locked: the scrollbar is hidden then,
 * and the width it had is the one wanted. Where scrollbars overlay the
 * page, as on a phone, it's 0.
 */
export function trackScrollbarWidth(): () => void {
  const root = document.documentElement;
  const measure = () => {
    if (document.body.hasAttribute("data-scroll-locked")) return;
    const width = Math.max(0, window.innerWidth - root.clientWidth);
    root.style.setProperty("--scrollbar-width", `${String(width)}px`);
  };
  measure();
  const observer = new ResizeObserver(measure);
  observer.observe(root);
  return () => {
    observer.disconnect();
  };
}
