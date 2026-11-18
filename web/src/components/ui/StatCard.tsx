import { Link, type LinkProps } from "@tanstack/react-router";
import { CircleCheck, OctagonAlert, TriangleAlert, type LucideIcon } from "lucide-react";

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
  /** The Pill's text: the Severity's word and the share ("Some · 4%"), or what's wrong ("1 Broken"). */
  pill: string;
  /** The count's share of its total, from 0 to 1, for the bar. */
  share: number;
}

/**
 * One count, linking to the list behind it: a label, the number and a
 * detail line. With a tone, the number is coloured by how bad it is, with
 * an icon, a bar of its share and a Pill that say the same in shape and
 * words. Until the count loads it shows a placeholder, and a dash if it
 * couldn't be counted; the page says why once, not on each card.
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
  /** The count, or undefined until it loads. A string for one such as "100+". */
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
  // One sentence, in the order it shows: the label first, as it reads.
  const name = [
    `${label}: ${loaded ? String(shown) : failed ? "couldn’t count them" : "loading"}`,
    colour?.pill.replaceAll(" · ", ", "),
    detail,
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <li>
      <Link
        {...link}
        aria-label={name}
        className={cx(
          "flex h-full flex-col gap-1 rounded-lg border border-border bg-surface p-4 shadow-sm",
          "transition-colors duration-[120ms] ease-out hover:border-border-strong hover:bg-surface-2",
        )}
      >
        <span className="text-xs font-medium text-fg-3">{label}</span>
        <span className="flex min-h-8 items-center justify-between gap-2">
          <span
            className={cx(
              "text-[28px] leading-8 font-semibold tracking-[-0.01em] tabular-nums",
              colour ? severityText[colour.severity] : "text-fg",
            )}
          >
            {loaded ? shown : failed ? "–" : <Skeleton className="h-6 w-12" />}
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
              className="mt-0.5 mb-1 block h-1 overflow-hidden rounded-pill bg-surface-3"
            >
              <span
                className={cx("block h-full rounded-pill", severityBar[colour.severity])}
                style={{ width: `${String(barWidth(colour.share))}%` }}
              />
            </span>
            <Pill tone={severityTone[colour.severity]} dot className="mb-0.5 self-start">
              {colour.pill}
            </Pill>
          </>
        )}
        <span className="mt-auto min-h-4 pt-0.5 text-xs text-fg-2">
          {detail ?? (!loaded && !failed && <Skeleton className="mt-0.5 h-3 w-24" />)}
        </span>
      </Link>
    </li>
  );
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
  of,
}: {
  count: number;
  severity: Severity | undefined;
  /** The share, as formatShare writes it. */
  share: string;
  /** What it's a share of, for a screen reader: "73 client secrets". */
  of: string;
}) {
  if (severity === undefined || count === 0) return <>{count.toLocaleString()}</>;
  return (
    <Pill tone={severityTone[severity]}>
      <SeverityIcon severity={severity} className="size-3 shrink-0" />
      {count.toLocaleString()} · {share}
      <span className="sr-only">
        {" "}
        of {of}, {severityWord[severity].toLowerCase()}
      </span>
    </Pill>
  );
}

/** A Severity's icon, whose shape tells it apart without the colour. */
function SeverityIcon({ severity, className }: { severity: Severity; className: string }) {
  const Icon = severityIcon[severity];
  return <Icon aria-hidden className={className} />;
}
