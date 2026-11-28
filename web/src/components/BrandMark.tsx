import { useId } from "react";

import { cx } from "./ui";

/**
 * The Lookout mark, "tower in the firs", inlined: the tower between two firs
 * above the water, against a pale low sun, with its reflection below. It's
 * the one drawing of web/public/favicon.svg and assets/icon.svg, the same at
 * every size: keep the three in step. It's coloured by the --mark-* tokens,
 * so dark mode can soften it (direction.md §7). A faint edge, --mark-edge,
 * keeps the tile's rounded outline where its dark ground meets a dark
 * surface. It's decorative: put it beside the wordmark, which names it.
 */
export function BrandMark({ size = 26, className }: { size?: number; className?: string }) {
  // Ids of its own, as the sidebar can be on the page twice: beside it and
  // in the drawer.
  const id = useId();
  const sky = `${id}-sky`;
  const tile = `${id}-tile`;
  return (
    <svg
      viewBox="0 0 32 32"
      width={size}
      height={size}
      aria-hidden
      data-testid="brand-mark"
      className={cx("shrink-0 rounded-[7px] shadow-sm", className)}
    >
      <defs>
        <linearGradient id={sky} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" style={{ stopColor: "var(--mark-sky-1)" }} />
          <stop offset="1" style={{ stopColor: "var(--mark-sky-2)" }} />
        </linearGradient>
        <clipPath id={tile}>
          <rect width="32" height="32" rx="7" />
        </clipPath>
      </defs>
      <g clipPath={`url(#${tile})`}>
        <rect width="32" height="32" fill={`url(#${sky})`} />
        <circle cx="16" cy="17" r="8.5" className="fill-mark-sun" />
        <g className="fill-mark-ink">
          <path d="M3.5 11 L6.5 18 H5.5 L8 26 H-1 L1.5 18 H0.5 Z M28.5 11 L31.5 18 H30.5 L33 26 H24 L26.5 18 H25.5 Z" />
          <path d="M16 4 L24 10 H8 Z" />
          <rect x="10" y="10" width="12" height="6" />
          <rect x="8" y="16" width="16" height="2" />
          <path d="M10 18 H12 L11 26 H9 Z M20 18 H22 L23 26 H21 Z" />
        </g>
        <rect y="26" width="32" height="6" className="fill-mark-sky-1" />
        <rect x="12" y="12" width="8" height="2" className="fill-mark-sun" />
        <rect x="11" y="28" width="10" height="2" rx="1" className="fill-mark-sun" />
      </g>
      <rect
        x="0.5"
        y="0.5"
        width="31"
        height="31"
        rx="6.5"
        fill="none"
        strokeWidth="1"
        className="stroke-mark-edge"
      />
    </svg>
  );
}
