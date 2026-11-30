import {
  isValidElement,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";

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
 * Its children are the name, or one element, such as a link, whose text is
 * the name: `<Name><Link className={dataLinkStyles}>…</Link></Name>`. That
 * element is what's cut, so a link's focus ring, outside its own box, isn't
 * clipped as it would be by a box around it. A name is cut only where it
 * links to its page, or where the page it's on shows it whole, so nobody
 * needs the tooltip.
 *
 * It never sets a width. In a table, give its column the spare width, and
 * a `min-w-*` where the table could squeeze it to a few characters; with
 * one, `anywhere` lets a string with no spaces break anywhere, so it can't
 * widen the column either. Without one, `anywhere` would let the table
 * squeeze the name to a letter a line.
 */
// Whole class names, so Tailwind finds them: for the name itself, and for
// the one element that holds it. Each is a display of its own, so never with
// block on the same element.
const clamps = { 1: "line-clamp-1", 2: "line-clamp-2", 3: "line-clamp-3" } as const;
const childClamps = { 1: "*:line-clamp-1", 2: "*:line-clamp-2", 3: "*:line-clamp-3" } as const;

export function Name({
  children,
  lines = 2,
  whole = false,
  anywhere = false,
  className,
}: {
  children: ReactNode;
  /** How many lines before it's cut. Two, unless the name has a rule of its own. */
  lines?: 1 | 2 | 3;
  whole?: boolean;
  /** Break anywhere, for a name in a table cell with a min-w-* of its own. */
  anywhere?: boolean;
  className?: string;
}) {
  const ref = useRef<HTMLSpanElement>(null);
  // An element is cut itself; plain text, the box around it.
  const element = isValidElement(children);
  const title = useCutTitle(ref, !whole, element);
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
        "min-w-0 whitespace-normal",
        anywhere ? "[overflow-wrap:anywhere]" : "[overflow-wrap:break-word]",
        whole ? "block" : element ? `block ${childClamps[lines]}` : clamps[lines],
        className,
      )}
    >
      {children}
    </span>
  );
}

/**
 * The name's text while it's cut, which is while what's cut, the box or the
 * one element in it, holds more than it shows; otherwise undefined. It
 * measures again when the box changes size, when the text changes and once
 * the fonts have loaded, not on every render.
 */
function useCutTitle(
  ref: RefObject<HTMLElement | null>,
  enabled: boolean,
  element: boolean,
): string | undefined {
  const [title, setTitle] = useState<string>();
  useLayoutEffect(() => {
    const box = ref.current;
    if (!box || !enabled) {
      setTitle(undefined);
      return;
    }
    let live = true;
    const measure = () => {
      if (!live) return;
      const cut = element ? box.firstElementChild : box;
      if (!cut) return;
      // A pixel of slack: a line's height can round up by a fraction.
      const more = cut.scrollHeight > cut.clientHeight + 1 || cut.scrollWidth > cut.clientWidth + 1;
      setTitle(more ? box.textContent : undefined);
    };
    measure();
    const resized = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    resized?.observe(box);
    const changed = new MutationObserver(measure);
    changed.observe(box, { childList: true, subtree: true, characterData: true });
    // Text can reflow when a font arrives without the box changing size.
    // jsdom has no document.fonts.
    if ("fonts" in document) void document.fonts.ready.then(measure);
    return () => {
      live = false;
      resized?.disconnect();
      changed.disconnect();
    };
  }, [ref, enabled, element]);
  return title;
}
