import { useId } from "react";

import { cx } from "./ui";

/**
 * The Lookout mark, inlined: the 32-grid variant of web/public/favicon.svg,
 * coloured by the --mark-* tokens, so dark mode can soften it
 * (direction.md §7). A faint edge, --mark-edge, keeps the tile's rounded
 * outline where its dark ground meets a dark surface. Keep its shapes in step with favicon.svg. It's
 * decorative: put it beside the wordmark, which names it.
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
        <circle cx="16" cy="19" r="10" className="fill-mark-sun" />
        <g className="fill-mark-ink">
          <path d="M0 27 C6 26 10 25.5 16 25.5 C22 25.5 26 26 32 26.5 V32 H0 Z" />
          <path d="M16 3 L25 10 H7 Z" />
          <rect x="10" y="10" width="12" height="6" />
          <rect x="8" y="16" width="16" height="2" />
          <path d="M9 18 H12 L10 26 H6 Z M20 18 H23 L26 26 H22 Z" />
        </g>
        <rect x="12" y="12" width="8" height="2" className="fill-mark-sun" />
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
