import { Lock } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";

import { placeNames, scaleFor } from "../rotationSchedule";
import { useWidth } from "../useWidth";
import { cx } from "./ui";

/** One value of the schedule, which has a point on the line. */
export interface SchedulePoint {
  /** Its days, or null while what's typed isn't a number: it then has no point. */
  days: number | null;
  /** Whether it's the value of the level above, not one set at this level: its circle is hollow. */
  inherited?: boolean;
  /** Where it's Locked, if it is: a lock in place of its circle, grey if a level above Locks it. */
  locked?: "here" | "above";
  /** Whether it can't be saved as it is, which its row says: its point and name are red. */
  invalid?: boolean;
}

/** A point as it's drawn: its place on the line, and its name and days under it. */
interface DrawnPoint extends SchedulePoint {
  key: string;
  /** From the line's left, in pixels. */
  at: number;
  name: string;
  detail: string;
  /** Its colour, a Tailwind text class, unless it's invalid. */
  colour: string;
}

/** The space at each end of the line, for half a point, in pixels. */
const END = 9;
/** Where the line is, from the top, in pixels. */
const LINE = 10;
/** A name and its days, with the space under them, in rem, as they grow with the text. */
const NAME_ROW = 2.5;
/** Under this width the names are shorter, and so is the break. */
const NARROW = 440;

function inDays(n: number): string {
  return `${String(n)} ${n === 1 ? "day" : "days"}`;
}

/**
 * The life of one client secret as a line of five points, in time order:
 * Created, Heads-up email, Rotates, Deletion warning and Expires, each with
 * its days under it, then how long applications have to pick up the new
 * one (docs/design/proposals/rotation-timeline.md §3). Both client secrets
 * work where the line is in the accent. Where the line can't hold the whole
 * Lifetime, a break after Created says days are left out.
 *
 * It only shows: the values are set, or listed, under it, which says the
 * same to a screen reader, so the line itself is hidden from one.
 */
export function RotationSchedule({
  lifetime,
  headsUp,
  rotation,
  deletionWarning,
  typing = false,
}: {
  /** The Lifetime: the first point, always at the line's left end. */
  lifetime: SchedulePoint & { days: number };
  /** Each of these is days before expiry. */
  headsUp: SchedulePoint;
  rotation: SchedulePoint;
  deletionWarning: SchedulePoint;
  /** Whether a number is still being typed: the line keeps its scale until it's finished. */
  typing?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const width = useWidth(ref);
  const narrow = width < NARROW;

  const fitting = scaleFor(
    [headsUp, rotation, deletionWarning].flatMap(({ days }) => (days === null ? [] : [days])),
    lifetime.days,
  );
  const [kept, setKept] = useState(fitting);
  if (!typing && kept !== fitting) setKept(fitting);
  const scale = typing ? Math.min(kept, lifetime.days) : fitting;

  const whole = scale === lifetime.days;
  const gap = narrow ? 28 : 44;
  const start = whole ? END : END + gap;
  const end = Math.max(start, width - END);
  /** Where a point is, that many days before expiry; at the scale's start if it's before that. */
  const xOf = (days: number) => start + (1 - Math.min(days, scale) / scale) * (end - start);

  const points: DrawnPoint[] = [
    {
      ...lifetime,
      key: "created",
      at: END,
      name: "Created",
      detail: `${narrow ? "" : "lasts "}${inDays(lifetime.days)}`,
      colour: "text-fg",
    },
  ];
  const add = (
    key: string,
    name: string,
    colour: string,
    point: SchedulePoint,
    detail?: string,
  ) => {
    const { days } = point;
    if (days === null) return;
    points.push({ ...point, key, name, colour, at: xOf(days), detail: detail ?? inDays(days) });
  };
  add("headsUp", narrow ? "Heads-up" : "Heads-up email", "text-fg-3", headsUp);
  add("rotation", "Rotates", "text-accent", rotation);
  add("deletionWarning", "Deletion warning", "text-fg-3", deletionWarning);
  add("expires", "Expires", "text-fg", { days: 0 }, "deleted that day");

  // How wide each name is, which says where it fits: measured before it's
  // painted, and again if the font loads after it.
  const words = points.map(({ key, name, detail }) => `${key} ${name} ${detail}`).join("\n");
  const [nameWidths, setNameWidths] = useState<number[]>([]);
  useLayoutEffect(() => {
    const names = [...(ref.current?.querySelectorAll<HTMLElement>("[data-point-name]") ?? [])];
    const measure = () => {
      const now = names.map((el) => el.offsetWidth);
      setNameWidths((was) => (was.join() === now.join() ? was : now));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    for (const el of names) observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [words]);
  const places = placeNames(
    points.map(({ at }, i) => ({ at, width: nameWidths[i] ?? 0 })),
    width,
  );
  const rows = 1 + Math.max(...places.map(({ row }) => row));

  // The points settle into place when a value changes, and not when the
  // line is first drawn or its width changes.
  const drawing = `${String(scale)}\n${words}`;
  const [drawn, setDrawn] = useState({ width, drawing, settle: false });
  if (drawn.width !== width || drawn.drawing !== drawing) {
    setDrawn({ width, drawing, settle: drawn.width === width });
  }
  const settle = drawn.settle && "transition-[left,width] duration-[180ms] ease-out";

  const overlap = rotation.days;
  const overlaps = overlap !== null && overlap >= 1 && overlap < lifetime.days;

  return (
    <div className="pt-1 pb-4">
      <div
        ref={ref}
        aria-hidden
        className="relative select-none"
        style={{ height: `calc(${String(LINE + 10)}px + ${String(rows * NAME_ROW)}rem)` }}
      >
        <div
          className="absolute h-[3px] rounded-full bg-border-strong"
          style={{ top: LINE - 1.5, left: END, right: END }}
        />
        {overlaps && (
          <div
            data-overlap=""
            className={cx("absolute h-[3px] rounded-full bg-accent", settle)}
            style={{ top: LINE - 1.5, left: xOf(overlap), width: end - xOf(overlap) }}
          />
        )}
        {!whole && (
          <div
            data-break=""
            className="absolute h-[13px] w-[7px] -translate-1/2 -skew-x-[22deg] border-x-2 border-fg-3 bg-surface"
            style={{ top: LINE, left: END + (gap + 7) / 2 }}
          />
        )}
        {points.map(({ key, name, detail, invalid }, i) => (
          <div
            key={key}
            data-point-name={key}
            className={cx(
              "absolute text-xs/[1.0625rem] whitespace-nowrap text-fg-2 tabular-nums",
              // The two ends' names start and end with the line.
              key === "created" ? "text-left" : key === "expires" ? "text-right" : "text-center",
              settle,
            )}
            style={{
              top: `calc(${String(LINE + 16)}px + ${String((places[i]?.row ?? 0) * NAME_ROW)}rem)`,
              left: places[i]?.left,
            }}
          >
            <span className={cx("block font-semibold", invalid ? "text-danger" : "text-fg")}>
              {name}
            </span>
            <span className="block">{detail}</span>
          </div>
        ))}
        {points.map(({ key, at, colour, inherited, locked, invalid }) => (
          <div
            key={key}
            data-point={key}
            data-shape={locked ? "lock" : inherited ? "hollow" : "filled"}
            className={cx(
              "absolute -translate-1/2 rounded-full",
              invalid ? "text-danger" : locked === "above" ? "text-fg-2" : colour,
              // In pixels, as its place on the line is, whatever the text size.
              locked
                ? "grid size-[18px] place-items-center bg-surface"
                : cx(
                    "size-[14px] ring-3 ring-surface",
                    inherited ? "border-[2.5px] border-current bg-surface" : "bg-current",
                  ),
              settle,
            )}
            style={{ top: LINE, left: at }}
          >
            {locked && <Lock size={16} strokeWidth={2.6} />}
          </div>
        ))}
      </div>
      {/* Kept in place while there's no number to say, so the row being typed in doesn't move. */}
      <p className="mt-3 text-sm text-fg-2" style={overlaps ? undefined : { visibility: "hidden" }}>
        Applications have <b className="font-semibold text-fg">{inDays(overlap ?? 0)}</b> to pick up
        the new client secret: from the rotation until the superseded one expires, both work.
      </p>
    </div>
  );
}
