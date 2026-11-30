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
 * three where it's narrow. One line doesn't wrap: it's cut where it runs out
 * of room, mid-word, where a one-line clamp would cut at the last whole word.
 * `whole` is for a page's title, which is never cut: the name wraps, and
 * breaks a string with no spaces, but has no limit and no tooltip.
 *
 * Its children are the name, or one element, such as a link, whose text is
 * the name: `<Name><Link className={dataLinkStyles}>…</Link></Name>`. When
 * what it renders is one element and nothing else, that element is what's
 * cut, so a link's focus ring, outside its own box, isn't clipped as it
 * would be by a box around it; it's as wide as its text, so the ring and
 * what can be clicked end where the name does. Anything else, such as text,
 * or a Fragment of text and links, is cut by the box. A name is cut only
 * where it links to its page, or where the page it's on shows it whole, so
 * nobody needs the tooltip, which holds the name as it's seen: words only a
 * screen reader hears (`sr-only`) aren't in it.
 *
 * It never sets a width. For a name column in a table that can run short of
 * room, put a `min-w-*` on the Name and set `anywhere`: the column keeps that
 * width, and a string with no spaces breaks inside it rather than widening
 * the table. Elsewhere leave `anywhere` off: without a `min-w-*`, a table
 * could squeeze the name to a letter a line.
 */
// Whole class names, so Tailwind finds them: for the name itself, and for
// the one element that holds it, which is as wide as its text up to the
// box's width. A line clamp is a display of its own, so never with block on
// the same element.
const clamps = { 1: "block truncate", 2: "line-clamp-2", 3: "line-clamp-3" } as const;
const childClamps = {
  1: "block *:block *:w-fit *:max-w-full *:truncate",
  2: "block *:w-fit *:max-w-full *:line-clamp-2",
  3: "block *:w-fit *:max-w-full *:line-clamp-3",
} as const;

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
  const element = useOneElement(ref, children);
  const title = useCutTitle(ref, !whole, element);
  return (
    <span
      ref={ref}
      data-name=""
      data-lines={whole ? undefined : lines}
      title={title}
      className={cx(
        // break-word unless anywhere: a table can't squeeze a name narrower
        // than its longest word, and a string with no spaces still breaks to
        // fit a box that has a width.
        "min-w-0",
        // One line of text is truncate's, which doesn't wrap.
        (whole || element || lines > 1) && "whitespace-normal",
        anywhere ? "[overflow-wrap:anywhere]" : "[overflow-wrap:break-word]",
        whole ? "block" : element ? childClamps[lines] : clamps[lines],
        className,
      )}
    >
      {children}
    </span>
  );
}

/**
 * Whether what the box holds, as rendered, is one element and nothing else,
 * such as a link: then that element is cut, and otherwise the box. It looks
 * again when the box's children change. A Fragment, or a component that
 * renders text, is known only once it's rendered.
 */
function useOneElement(ref: RefObject<HTMLElement | null>, children: ReactNode): boolean {
  const [one, setOne] = useState(false);
  // After a render with new children, before it's painted, so a name that
  // changes from an element to text, or back, is never painted cut the
  // wrong way. It renders again only if the answer changed. It's cheap, so
  // new children on every render of the parent cost little.
  useLayoutEffect(() => {
    const box = ref.current;
    if (box) setOne(holdsOneElement(box));
  }, [ref, children]);
  // And when what's in it changes without a render of its own.
  useLayoutEffect(() => {
    const box = ref.current;
    if (!box) return;
    const look = () => {
      setOne(holdsOneElement(box));
    };
    const changed = new MutationObserver(look);
    changed.observe(box, { childList: true });
    return () => {
      changed.disconnect();
    };
  }, [ref]);
  return one;
}

function holdsOneElement(box: HTMLElement) {
  return box.childNodes.length === 1 && box.firstChild?.nodeType === Node.ELEMENT_NODE;
}

/**
 * Whether el's text is wider than its content box. Whole pixels first,
 * scrollWidth against clientWidth with a pixel of slack, which also sees
 * what overflows that isn't text, such as a pseudo-element. Then, for the
 * pixel those can't see, the text's own width, from a Range, against the
 * box's width less its padding and border, to a layout unit, 1/64px. A
 * Range counts every text in el, also text placed outside the flow, such as
 * a screen reader's (sr-only), whose width has nothing to do with the
 * box's: so only a text within 2px of the box's width counts. Both are in
 * layout pixels, so a box drawn scaled, as a dialog is as it opens, isn't
 * taken for cut. jsdom has no Range rectangles, so there it's whole pixels
 * alone.
 */
function widerThan(el: Element): boolean {
  if (el.scrollWidth > el.clientWidth + 1) return true;
  const range = document.createRange();
  if (typeof range.getBoundingClientRect !== "function" || !(el instanceof HTMLElement)) {
    return false;
  }
  range.selectNodeContents(el);
  const drawn = el.getBoundingClientRect().width;
  // offsetWidth is the layout width in whole pixels: only a difference of
  // more than one is a transform, such as scale(0.98).
  const scale =
    el.offsetWidth > 0 && Math.abs(drawn - el.offsetWidth) > 1 ? drawn / el.offsetWidth : 1;
  const style = getComputedStyle(el);
  const sides = ["paddingLeft", "paddingRight", "borderLeftWidth", "borderRightWidth"] as const;
  const inner =
    drawn / scale - sides.reduce((sum, side) => sum + (parseFloat(style[side]) || 0), 0);
  const text = range.getBoundingClientRect().width / scale;
  return text > inner + 1 / 64 && text <= inner + 2;
}

/** The name as it's seen: its text without words only a screen reader hears. */
function seenText(box: HTMLElement): string {
  const copy = box.cloneNode(true) as HTMLElement;
  for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
  return copy.textContent;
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
      if (!cut) {
        setTitle(undefined);
        return;
      }
      // Below, a pixel of slack: a line's height can round up by a fraction.
      // At the side, none: one line cut by a fraction of a pixel still shows
      // its ellipsis.
      const more = cut.scrollHeight > cut.clientHeight + 1 || widerThan(cut);
      setTitle(more ? seenText(box) : undefined);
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
