import { Link, type LinkProps } from "@tanstack/react-router";
import {
  ArrowRight,
  CircleCheck,
  OctagonAlert,
  TriangleAlert,
  type LucideIcon,
} from "lucide-react";
import type { ReactNode } from "react";

import { severityTone, severityWord, type Severity } from "../../severity";
import { Pill } from "./Pill";
import { Skeleton } from "./Skeleton";
import { cx } from "./styles";

/** Each Severity's icon: its shape tells them apart without the colour. */
const severityIcon: Record<Severity, LucideIcon> = {
  none: CircleCheck,
  some: TriangleAlert,
  many: OctagonAlert,
};

/** A severity figure's colour: the soft pairs' foregrounds, which read on --surface. */
const severityText: Record<Severity, string> = {
  none: "text-success-soft-fg",
  some: "text-warning-soft-fg",
  many: "text-danger-soft-fg",
};

const severityBar: Record<Severity, string> = {
  none: "bg-success-soft-fg",
  some: "bg-warning-soft-fg",
  many: "bg-danger-soft-fg",
};

/** What colours a StatCard: how bad its count is, and its share of the total. */
export interface StatCardTone {
  severity: Severity;
  /**
   * The Pill's text: the Severity's word and the share ("Some · 4%"), or
   * what's wrong, one Pill each (["1 Broken", "1 failing"]).
   */
  pill: string | readonly string[];
  /**
   * The count's share of its total, from 0 to 1, for the bar. Undefined
   * for a count that's a share of nothing: the bar's place is left empty,
   * so a row of cards lines up.
   */
  share?: number;
}

/**
 * One count, linking to the list behind it: a label, the number and a
 * detail line. With a tone, the number is coloured by how bad it is, with
 * an icon, a bar of its share, if it has one, and a Pill that say the same in shape and
 * words. Until the count loads it shows a placeholder, and a dash if it
 * couldn't be counted; the page says why once, not on each card.
 *
 * It goes in a StatCardGrid, whose rows it shares, so each part lines up
 * with the same part of the cards beside it.
 */
export function StatCard({
  label,
  count,
  failed = false,
  detail,
  tone,
  link,
}: {
  label: string;
  /** The count, or undefined until it loads. A string for one such as "100+", or a share, "94%". */
  count: number | string | undefined;
  failed?: boolean;
  /** One line under the count, such as its total. Undefined shows a placeholder while it loads. */
  detail?: string;
  tone?: StatCardTone;
  link: LinkProps;
}) {
  const loaded = count !== undefined;
  const shown = typeof count === "number" ? count.toLocaleString() : count;
  const colour = loaded ? tone : undefined;
  const pills = typeof colour?.pill === "string" ? [colour.pill] : (colour?.pill ?? []);

  // Its name is its text, so it says what it shows, read as one sentence in
  // the order it shows: "Expired, unmanaged: 312, Many, 31%, of 1,012
  // client secrets". Screen readers get the punctuation, and words for the
  // dash and the Pill's dot.
  return (
    // Three rows, the label, the figures and the detail, each the grid's
    // own (subgrid), so the tallest label or detail in a row of cards sets
    // that row's height for all of them, and each starts level with the
    // same part of the cards beside it. The link's 4px gap replaces the
    // grid's 12px one between its rows, so the parts are as far apart as
    // in a card on its own. The figures have fixed heights until the
    // Pills, so they line up within theirs.
    <li className="row-span-3 grid grid-cols-1 grid-rows-subgrid">
      <Link
        {...link}
        className={cx(
          "group row-span-3 grid grid-cols-1 grid-rows-subgrid gap-1 rounded-lg border border-border bg-surface p-4 shadow-sm",
          "transition-colors duration-[120ms] ease-out hover:border-border-strong hover:bg-surface-2",
        )}
      >
        {/* The arrow says the whole card opens something, without hover. */}
        <span className="flex items-start justify-between gap-2 text-xs font-medium text-fg-3">
          <span className="min-w-0">
            {label}
            <span className="sr-only">:</span>
          </span>
          <ArrowRight
            aria-hidden
            className="mt-px size-3.5 shrink-0 transition-colors duration-[120ms] ease-out group-hover:text-link"
          />
        </span>{" "}
        <span className="flex flex-col gap-1">
          <span className="flex min-h-8 items-center justify-between gap-2">
            <span
              className={cx(
                "text-[28px] leading-8 font-semibold tracking-[-0.01em] tabular-nums",
                colour ? severityText[colour.severity] : "text-fg",
              )}
            >
              {loaded ? (
                shown
              ) : failed ? (
                <>
                  <span aria-hidden>–</span>
                  <span className="sr-only">couldn’t count them</span>
                </>
              ) : (
                <>
                  <Skeleton className="h-6 w-12" />
                  <span className="sr-only">loading</span>
                </>
              )}
            </span>
            {colour && (
              <SeverityIcon
                severity={colour.severity}
                className={cx("size-[18px] shrink-0", severityText[colour.severity])}
              />
            )}
          </span>
          {colour && (
            <>
              <span
                aria-hidden
                className={cx(
                  "mt-0.5 mb-1 block h-1 overflow-hidden rounded-pill",
                  colour.share !== undefined && "bg-surface-3",
                )}
              >
                {colour.share !== undefined && (
                  <span
                    className={cx("block h-full rounded-pill", severityBar[colour.severity])}
                    style={{ width: `${String(barWidth(colour.share))}%` }}
                  />
                )}
              </span>
              <span className="sr-only">,</span>{" "}
              {/* One Pill per part, wrapping onto more lines as the card
                  narrows; one that's still too wide is cut short, so none
                  ever runs past the card. */}
              <span className="mb-0.5 flex min-w-0 flex-wrap gap-1">
                {pills.map((p) => (
                  <Pill
                    key={p}
                    tone={severityTone[colour.severity]}
                    dot
                    className="max-w-full min-w-0"
                  >
                    <span aria-hidden className="min-w-0 truncate">
                      {p}
                    </span>
                  </Pill>
                ))}
                <span className="sr-only">
                  {pills.map((p) => p.replaceAll(" · ", ", ")).join(", ")}
                </span>
              </span>
            </>
          )}
        </span>
        <span className="min-h-4 self-start pt-0.5 text-xs text-fg-2">
          {detail ? (
            <>
              <span className="sr-only">,</span> {detail}
            </>
          ) : (
            !loaded && !failed && <Skeleton className="mt-0.5 h-3 w-24" />
          )}
        </span>
      </Link>
    </li>
  );
}

/**
 * A row of StatCards: two across, and four from 1180px. Each card takes
 * three of its rows, so the cards side by side share them and line up.
 */
export function StatCardGrid({ children }: { children: ReactNode }) {
  return <ul className="grid grid-cols-2 gap-3 min-[1180px]:grid-cols-4">{children}</ul>;
}

/** The bar's width, in percent: none at 0, and otherwise wide enough to see. */
function barWidth(share: number): number {
  if (share <= 0) return 0;
  return Math.max(3, Math.min(100, Math.round(share * 100)));
}

/**
 * A count in a table or a definition list, toned by its Severity: a Pill
 * with the Severity's icon, so its shape says what the colour does, and the
 * share. Zero shows as a plain 0.
 */
export function SeverityCount({
  count,
  severity,
  share,
  spoken,
}: {
  count: number;
  severity: Severity | undefined;
  /** The share, as formatShare writes it. */
  share: string;
  /**
   * What a screen reader says in its place, as a sentence with the share,
   * the total and the Severity's word: "14 expired client secrets, 19% of
   * 73, many". By default, the count and share with the word.
   */
  spoken?: string;
}) {
  if (severity === undefined || count === 0) return <>{count.toLocaleString()}</>;
  return (
    <Pill tone={severityTone[severity]}>
      <SeverityIcon severity={severity} className="size-3 shrink-0" />
      <span aria-hidden>
        {count.toLocaleString()} · {share}
      </span>
      <span className="sr-only">
        {spoken ?? `${count.toLocaleString()}, ${share}, ${severityWord[severity].toLowerCase()}`}
      </span>
    </Pill>
  );
}

/** A Severity's icon, whose shape tells it apart without the colour. */
function SeverityIcon({ severity, className }: { severity: Severity; className: string }) {
  const Icon = severityIcon[severity];
  return <Icon aria-hidden className={className} />;
}
