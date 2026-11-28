import { useId } from "react";

import { usePalette } from "../palette";
import type { PaletteId } from "../palettes";
import { marks } from "./marks";
import { cx } from "./ui";

/**
 * The Lookout mark, inlined: a colour scheme's own drawing (marks/), in its
 * --mark-* tokens, so dark mode can soften it (direction.md §7). It's the
 * page's scheme's, and changes with it, unless `palette` names another:
 * it then carries that data-palette, for that scheme's --mark-* tokens. It's
 * decorative: put it beside the wordmark, which names it.
 */
export function BrandMark({
  palette,
  size = 26,
  radius = 7,
  className,
}: {
  /** The scheme whose mark it is. By default, the page's. */
  palette?: PaletteId;
  size?: number;
  /** Of its shadow's corners, in pixels: the tile's own at this size. */
  radius?: number;
  className?: string;
}) {
  // Ids of its own, as the sidebar can be on the page twice: beside it and
  // in the drawer.
  const id = useId();
  const shown = usePalette().palette;
  const drawn = palette ?? shown;
  const Drawing = marks[drawn];
  return (
    <svg
      viewBox="0 0 32 32"
      width={size}
      height={size}
      aria-hidden
      data-testid="brand-mark"
      data-palette-mark={drawn}
      data-palette={palette}
      className={cx("shrink-0 shadow-sm", className)}
      style={{ borderRadius: radius }}
    >
      <Drawing id={id} />
    </svg>
  );
}
