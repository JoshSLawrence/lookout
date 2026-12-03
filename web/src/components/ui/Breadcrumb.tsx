import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { Name } from "./Name";
import { cx } from "./styles";

export interface Crumb {
  id: string;
  label: ReactNode;
  /** Where it leads. Every crumb has one but the last, the open page. */
  link?: LinkProps;
}

/**
 * The top bar's trail to the open page (docs/design/direction.md, Top
 * bar), such as Contoso / App registrations / billing-api. The last crumb
 * is the open page.
 *
 * Its names can be long, so a crumb you can click keeps its text up to 26
 * characters, and is then cut. The open page's crumb takes what's left and
 * is cut first: the title under it has the whole name. Under 860px only
 * the last two show, and the parent keeps up to 60% of the bar, so there's
 * always a way up. A cut crumb has its whole name in its tooltip (Name).
 */
export function Breadcrumb({ crumbs }: { crumbs: Crumb[] }) {
  if (crumbs.length === 0) return null;
  return (
    // As wide as the bar lets it be, so the parent's 60% is of the bar.
    <nav aria-label="Breadcrumb" className="min-w-0 flex-1">
      <ol className="flex min-w-0 items-center gap-1.5 text-[13px] text-fg-3">
        {crumbs.map((c, i) => {
          const last = i === crumbs.length - 1;
          const parent = i === crumbs.length - 2;
          return (
            <li
              key={c.id}
              className={cx(
                "flex items-center gap-1.5",
                // The open page takes what's left, and nothing more, so
                // it's the first to be cut. Where even the crumbs you can
                // click don't fit, it keeps a few characters, so the trail
                // doesn't end in a slash.
                last ? "min-w-[6ch] flex-1" : "min-w-0",
                !last && !parent && "max-[860px]:hidden",
                parent && "max-[860px]:max-w-[60%]",
              )}
            >
              {i > 0 && (
                <span aria-hidden className={cx("shrink-0", parent && "max-[860px]:hidden")}>
                  /
                </span>
              )}
              {last ? (
                <Name lines={1}>
                  <span aria-current="page" className="font-medium text-fg">
                    {c.label}
                  </span>
                </Name>
              ) : (
                <Name lines={1} className="max-w-[26ch]">
                  <Link
                    {...c.link}
                    // An ancestor of the open page, never the page itself.
                    activeOptions={{ exact: true }}
                    className="rounded-sm text-fg-2 transition-colors duration-[120ms] ease-out hover:text-fg"
                  >
                    {c.label}
                  </Link>
                </Name>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
