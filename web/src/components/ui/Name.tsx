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
 * The text nodes of a name that are seen: not words only a screen reader
 * hears (sr-only), placed outside the line, nor an icon's (svg). What's
 * measured for a cut, and what's in the title, are the same text.
 */
function seenTexts(el: Node): Text[] {
  const texts: Text[] = [];
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!node.parentElement?.closest(".sr-only, svg")) texts.push(node as Text);
  }
  return texts;
}

/** The name as it's seen. */
function seenText(box: HTMLElement): string {
  return seenTexts(box)
    .map((t) => t.data)
    .join("");
}

/**
 * Whether el's seen text is wider than its content box. Whole pixels first,
 * scrollWidth against clientWidth with a pixel of slack, which also sees
 * what overflows that isn't text, such as a pseudo-element. Then, for the
 * pixel those can't see, the seen text's own width, the union of its
 * Ranges, against the box's width less its padding and border. Both are in
 * layout pixels, from the computed width, which a transform doesn't change,
 * so a box drawn scaled, as a dialog is as it opens, isn't taken for cut.
 * Without a transform, the drawn widths are exact, and any overflow is a
 * cut: WebKit, which lays out in 1/64 of a CSS pixel whatever the density,
 * and Firefox, in 1/60, draw an ellipsis for any overflow at all, even a
 * fraction of a unit. Chromium, which lays out in 1/64 of a device pixel,
 * draws one only from two units over, so there a name one unit over has a
 * title and no ellipsis: a title no ellipsis needs is harmless, and an
 * ellipsis with no title isn't. Under a transform, the computed width, a
 * rounded string ("121.594px" for 121.59375), undoes it, and the widths are
 * rounded to Chromium's layout units, one unit over being a cut.
 * jsdom has no Range rectangles, so there it's whole pixels alone.
 */
function widerThan(el: Element): boolean {
  if (el.scrollWidth > el.clientWidth + 1) return true;
  const range = document.createRange();
  if (typeof range.getBoundingClientRect !== "function") return false;
  let left = Infinity;
  let right = -Infinity;
  for (const text of seenTexts(el)) {
    range.selectNodeContents(text);
    const r = range.getBoundingClientRect();
    if (r.width === 0) continue;
    left = Math.min(left, r.left);
    right = Math.max(right, r.right);
  }
  if (right < left) return false;
  const style = getComputedStyle(el);
  const px = (v: string) => parseFloat(v) || 0;
  const sides =
    px(style.paddingLeft) +
    px(style.paddingRight) +
    px(style.borderLeftWidth) +
    px(style.borderRightWidth);
  const drawn = el.getBoundingClientRect().width;
  // The computed width is the content box's, or the border box's with
  // box-sizing: border-box, as Tailwind's preflight gives every element.
  // What's measured is always a block, or a line clamp's -webkit-box, so
  // its width is never auto; if it were, the drawn width would stand in.
  const width = parseFloat(style.width);
  const laidOut = Number.isNaN(width)
    ? drawn
    : style.boxSizing === "border-box"
      ? width
      : width + sides;
  const text = right - left;
  // A transform, such as a dialog's scale(0.98) as it opens, draws the box
  // at another width than it's laid out at, by far more than the computed
  // width's rounding to 6 significant digits, about 5e-6 of it.
  if (laidOut > 0 && Math.abs(drawn - laidOut) > laidOut * 1e-4) {
    // Undone with the computed width, whose rounding leaves noise of a
    // fraction of a layout unit, 1/64 of a device pixel in Chromium
    // (devicePixelRatio counts the display's density and the browser's
    // zoom): so it's cut at a whole unit over, after rounding.
    const scale = drawn / laidOut;
    const perPx = 64 * (window.devicePixelRatio || 1);
    const units = (x: number) => Math.round(x * perPx);
    return units(text / scale) - units(laidOut - sides) >= 1;
  }
  // Otherwise both widths are the browser's own, with no noise: any overflow
  // is a cut, past a float's error. WebKit and Firefox draw an ellipsis for
  // any overflow, even a fraction of a layout unit; Chromium only from two
  // units, 1/64 of a device pixel, over, so there a name one unit over has a
  // title and no ellipsis, which is harmless where a missing one isn't.
  return text - (drawn - sides) > 1e-4;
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
      // At the side, widerThan: one line cut by a fraction of a pixel still
      // shows its ellipsis, so it's measured to one of the browser's layout
      // units, 1/64 of a device pixel.
      const more = cut.scrollHeight > cut.clientHeight + 1 || widerThan(cut);
      setTitle(more ? seenText(box) : undefined);
      // In development only, how many times it has measured, so a test can
      // wait for it to measure again. Vite takes it out of the build.
      if (import.meta.env.DEV) box.dataset.measured = String(Number(box.dataset.measured ?? 0) + 1);
    };
    measure();
    const resized = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    resized?.observe(box);
    const changed = new MutationObserver(measure);
    changed.observe(box, { childList: true, subtree: true, characterData: true });
    // Text can reflow when a font arrives without the box changing size.
    // jsdom has no document.fonts.
    if ("fonts" in document) void document.fonts.ready.then(measure);
    // And a layout unit is smaller or larger when the window moves to a
    // display of another density, or the browser zooms, which needn't
    // resize the box: a media query for the density it has now says when
    // it changes, and is set again for the new one.
    let density: MediaQueryList | undefined;
    const watchDensity = () => {
      density?.removeEventListener("change", densityChanged);
      if (typeof window.matchMedia !== "function") return;
      density = window.matchMedia(`(resolution: ${String(window.devicePixelRatio)}dppx)`);
      density.addEventListener("change", densityChanged);
    };
    function densityChanged() {
      measure();
      watchDensity();
    }
    watchDensity();
    return () => {
      live = false;
      resized?.disconnect();
      changed.disconnect();
      density?.removeEventListener("change", densityChanged);
    };
  }, [ref, enabled, element]);
  return title;
}
