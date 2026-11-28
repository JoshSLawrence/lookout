/**
 * Tidewater's mark, "tower in the firs": the fire-lookout tower between two
 * firs above the water, against a pale low sun, with its reflection below.
 * One drawing on a 32-unit grid, the same at every size: web/public/
 * favicon.svg and assets/icon.svg draw it too, so keep the three in step
 * (marks.test.tsx checks the favicon agrees).
 * It's coloured by the --mark-* tokens, with a faint edge, --mark-edge, that
 * keeps the tile's rounded outline where its dark ground meets a dark
 * surface (direction.md §7). `id` makes its gradient's and clip's ids its
 * own.
 */
export function TidewaterMark({ id }: { id: string }) {
  const sky = `${id}-sky`;
  const tile = `${id}-tile`;
  return (
    <>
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
    </>
  );
}
