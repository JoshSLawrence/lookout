import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";

import { cx } from "./styles";

/**
 * A name a person chose, such as an app registration's, a Team's or a
 * member's, which can be 120 characters or more (docs/design/direction.md
 * §3, Names). It wraps to at most two lines and then ends in an ellipsis,
 * with the whole name in the browser's own tooltip, its `title`, only while
 * it's cut. A string with no spaces, such as a Key Vault secret's name,
 * breaks to fit a box that has a width. In a table column, which is as wide
 * as its content allows, it can't be narrower than its longest word.
 *
 * `lines` changes the limit, for a name with a rule of its own: a Key Vault
 * secret's name in a bindings table is one line where the table is wide and
 * three where it's narrow. `whole` is for a page's title, which is never
 * cut: the name wraps, and breaks a string with no spaces, but has no limit
 * and no tooltip.
 *
 * Its children are the name, or a link whose text is the name, which keeps
 * its own look: `<Name><Link className={dataLinkStyles}>…</Link></Name>`. A
 * name is cut only where it links to its page, or where the page it's on
 * shows it whole, so nobody needs the tooltip.
 *
 * It never sets a width. In a table, give its column the spare width, and
 * a `min-w-*` where the table could squeeze it to a few characters.
 */
// Whole class names, so Tailwind finds them. Each is a display of its own,
// so never with block.
const clamps = { 1: "line-clamp-1", 2: "line-clamp-2", 3: "line-clamp-3" } as const;

export function Name({
  children,
  lines = 2,
  whole = false,
  className,
}: {
  children: ReactNode;
  /** How many lines before it's cut. Two, unless the name has a rule of its own. */
  lines?: 1 | 2 | 3;
  whole?: boolean;
  className?: string;
}) {
  const ref = useRef<HTMLSpanElement>(null);
  const title = useCutTitle(ref, !whole, children);
  return (
    <span
      ref={ref}
      data-name=""
      data-lines={whole ? undefined : lines}
      title={title}
      className={cx(
        // break-word, not anywhere: a table can't squeeze a name narrower than
        // its longest word, and a string with no spaces still breaks to fit
        // a box that has a width.
        "min-w-0 whitespace-normal [overflow-wrap:break-word]",
        whole ? "block" : clamps[lines],
        className,
      )}
    >
      {children}
    </span>
  );
}

/**
 * The element's text while it's cut, which is while its content is taller
 * or wider than its box; otherwise undefined. It measures again when the box
 * changes size, when its children change and once the fonts have loaded.
 */
function useCutTitle(
  ref: RefObject<HTMLElement | null>,
  enabled: boolean,
  children: ReactNode,
): string | undefined {
  const [title, setTitle] = useState<string>();
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !enabled) {
      setTitle(undefined);
      return;
    }
    let live = true;
    const measure = () => {
      if (!live) return;
      // A pixel of slack: a line's height can round up by a fraction.
      const cut = el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1;
      setTitle(cut ? el.textContent : undefined);
    };
    measure();
    const observer =
      typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    observer?.observe(el);
    // Text can reflow when a font arrives without the box changing size.
    // jsdom has no document.fonts.
    if ("fonts" in document) void document.fonts.ready.then(measure);
    return () => {
      live = false;
      observer?.disconnect();
    };
  }, [ref, enabled, children]);
  return title;
}
