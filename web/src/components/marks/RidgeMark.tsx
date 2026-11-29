/**
 * The Lookout mark, "ridge behind ridge": the fire-lookout tower against a
 * pale low sun, on the nearer of two ridges; the far one is the mark's ink
 * at 35%. Lookout has one mark, at every size and in every colour scheme:
 * a scheme changes only its --mark-* tokens. One drawing on a 32-unit grid:
 * web/public/favicon.svg and each scheme's favicon draw it too, with the
 * scheme's light values written in, and assets/icon.svg at 2x, so keep them
 * in step (marks.test.tsx checks they agree). It has a faint edge,
 * --mark-edge, that keeps the tile's rounded outline where its dark ground
 * meets a dark surface (direction.md §7). `id` makes its gradient's and
 * clip's ids its own.
 */
export function RidgeMark({ id }: { id: string }) {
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
        <circle cx="12" cy="15" r="8" className="fill-mark-sun" />
        <path
          d="M0 21 C6 19 12 21 18 20 C24 19 28 16 32 15 V32 H0 Z"
          className="fill-mark-ink"
          opacity="0.35"
        />
        <g className="fill-mark-ink">
          <path d="M12 4 L20 10 H4 Z" />
          <rect x="6" y="10" width="12" height="6" />
          <rect x="4" y="16" width="16" height="2" />
          <path d="M6 18 H8 L7 27 H5 Z M16 18 H18 L19 27 H17 Z" />
          <path d="M0 27 C8 25 14 26 20 27 C26 28 30 27 32 26 V32 H0 Z" />
        </g>
        <rect x="8" y="12" width="8" height="2" className="fill-mark-sun" />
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
