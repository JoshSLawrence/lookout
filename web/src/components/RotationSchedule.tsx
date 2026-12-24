import { Lock } from "lucide-react";
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";

import { MAX_GRACE_PERIOD_DAYS, MAX_LIFETIME_DAYS, inLifetimeRange } from "../rotationPolicy";
import {
  limitsOf,
  placeNames,
  scaleFor,
  type ScheduleDates,
  type ScheduleDays,
} from "../rotationSchedule";
import { useWidth } from "../useWidth";
import { Time, cx, notASetting } from "./ui";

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
  /** How its point is moved, if it can be: it's then a slider. */
  move?: {
    /** Its row's name: "Heads-up email". */
    label: string;
    /** Its value in words: "40 days before expiry, Organization default". */
    text: string;
    onMove: (days: number) => void;
  };
}

type PointKey = keyof ScheduleDates["on"];

/** A point as it's drawn: its place on the line, and its name and days under it. */
interface DrawnPoint extends SchedulePoint {
  key: PointKey;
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
/** A day after expiry, in pixels, and on a narrow line: at the scale of the days before it, 7 would be a sliver. */
const DAY_AFTER = 14;
const NARROW_DAY_AFTER = 9;
/** How far to each side of its middle a point that moves can be pressed, in pixels. */
const REACH = 22;

/** A point held by a pointer. */
interface Grab {
  key: PointKey;
  pointerId: number;
  /** From the point's middle to the pointer, in pixels. */
  offset: number;
  /** The days it was last held over. */
  days: number;
}

/**
 * How many days a key adds to one that's before expiry. Left and Right move
 * the point the way they point, and Home and End to the ends.
 */
const KEYS: Partial<Record<string, number>> = {
  ArrowLeft: 1,
  ArrowUp: 1,
  ArrowRight: -1,
  ArrowDown: -1,
  PageUp: 7,
  PageDown: -7,
  Home: Infinity,
  End: -Infinity,
};
/** And to the Grace period, whose days are after expiry, so that right is more of them. */
const KEYS_AFTER: typeof KEYS = {
  ...KEYS,
  ArrowLeft: -1,
  ArrowRight: 1,
  Home: -Infinity,
  End: Infinity,
};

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
 * With a Grace period, the last point is Deleted, right of a small dot that
 * stays at expiry (§4). The days between are dotted, at a scale of their
 * own, and while they can be changed there's room for the most there can be.
 *
 * A point with a `move` is a slider, dragged by itself or moved with keys, a
 * day short of its neighbours at most. The values are set, or listed, under
 * the line too, so everything else on it is hidden from screen readers.
 *
 * With dates, it's one client secret's own life: each point has its date in
 * place of its days, which screen readers read too, as nothing under the
 * line says them all, and a mark says where today is.
 */
export function RotationSchedule({
  lifetime,
  headsUp,
  rotation,
  deletionWarning,
  gracePeriod,
  typing = false,
  dates,
}: {
  /** The Lifetime: the first point, always at the line's left end. */
  lifetime: SchedulePoint;
  /** Each of these is days before expiry. */
  headsUp: SchedulePoint;
  rotation: SchedulePoint;
  deletionWarning: SchedulePoint;
  /** Days after expiry: the last point. */
  gracePeriod: SchedulePoint;
  /** Whether a number is still being typed: the line keeps its scale, and the Lifetime it's drawn for, until it's finished. */
  typing?: boolean;
  /** The dates of the client secret it's for, whose lifetime is then the first point's days. */
  dates?: ScheduleDates;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const width = useWidth(ref);
  const narrow = width < NARROW;

  const [grab, setGrab] = useState<Grab | null>(null);

  // One that isn't a Lifetime can't be drawn: the line stays as it was for
  // the last that is. A client secret's own can be any length.
  const valid =
    lifetime.days !== null && (dates || inLifetimeRange(lifetime.days)) ? lifetime.days : null;
  const [kept, setKept] = useState<{ scale: number; life: number } | null>(null);
  const fit = (life: number) => ({
    scale: scaleFor(
      [headsUp, rotation, deletionWarning].flatMap(({ days }) => (days === null ? [] : [days])),
      life,
    ),
    life,
  });
  // Nor does it change under a point that's held.
  const keeps = typing || grab !== null;
  const { scale, life } = keeps && kept ? kept : fit(valid ?? kept?.life ?? MAX_LIFETIME_DAYS);
  if (kept?.scale !== scale || kept.life !== life) setKept({ scale, life });

  const whole = scale === life;
  const gap = narrow ? 28 : 44;
  const start = whole ? END : END + gap;
  const dayAfter = narrow ? NARROW_DAY_AFTER : DAY_AFTER;
  /** The days after expiry, as drawn: one that isn't a Grace period stays on the line. */
  const after = Math.max(0, Math.min(MAX_GRACE_PERIOD_DAYS, gracePeriod.days ?? 0));
  // With no number typed, it's still one that can be changed.
  const editable = gracePeriod.move !== undefined || gracePeriod.days === null;
  const room = (editable ? MAX_GRACE_PERIOD_DAYS : after) * dayAfter;
  /** Where it expires, which is the line's right end if there's no room after it. */
  const end = Math.max(start, width - END - room);
  /** Where a point is, that many days before expiry; at the scale's start if it's before that. */
  const xOf = (days: number) => start + (1 - Math.min(days, scale) / scale) * (end - start);

  const points: DrawnPoint[] = [
    {
      ...lifetime,
      key: "created",
      at: END,
      name: "Created",
      detail: lifetime.days === null ? "" : `${narrow ? "" : "lasts "}${inDays(lifetime.days)}`,
      colour: "text-fg",
    },
  ];
  const add = (key: keyof ScheduleDays, name: string, colour: string, point: SchedulePoint) => {
    const { days } = point;
    if (days === null) return;
    points.push({ ...point, key, name, colour, at: xOf(days), detail: inDays(days) });
  };
  add("headsUp", narrow ? "Heads-up" : "Heads-up email", "text-fg-3", headsUp);
  add("rotation", "Rotates", "text-accent", rotation);
  add("deletionWarning", "Deletion warning", "text-fg-3", deletionWarning);
  if (after > 0 || gracePeriod.days === null) {
    points.push({
      key: "expires",
      days: 0,
      at: end,
      name: "Expires",
      detail: "stops working",
      colour: "text-fg",
    });
  }
  // Expiry never moves. With no days after it, the last point is the expiry.
  if (gracePeriod.days !== null) {
    points.push({
      ...gracePeriod,
      key: "gracePeriod",
      at: end + after * dayAfter,
      name: after > 0 ? "Deleted" : "Expires",
      detail: after > 0 ? `${inDays(after)} later` : "deleted that day",
      colour: "text-fg",
    });
  }

  // How wide each name is, which says where it fits: measured before it's
  // painted, and again if the font loads after it.
  const words = points
    .map(({ key, name, detail }) => `${key} ${name} ${dates?.on[key] ?? detail}`)
    .join("\n");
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
  const settle = drawn.settle && !grab && "transition-[left,width] duration-[180ms] ease-out";

  /** What makes a point that moves a slider, which takes a drag only on itself. */
  const slider = ({ key, at, days, invalid, move }: DrawnPoint) => {
    if (!move || days === null || key === "created" || key === "expires") {
      return { "aria-hidden": true };
    }
    const isAfter = key === "gracePeriod";
    // Nothing ties the Grace period to the other values.
    const [least, most] = isAfter
      ? [0, MAX_GRACE_PERIOD_DAYS]
      : limitsOf(
          key,
          { headsUp: headsUp.days, rotation: rotation.days, deletionWarning: deletionWarning.days },
          valid ?? life,
        );
    const within = (to: number) => Math.max(least, Math.min(most, to));
    const set = (to: number) => {
      if (within(to) !== days) move.onMove(within(to));
    };
    /** How far right of x the pointer is, x being from the line's left. */
    const offsetFrom = (e: PointerEvent, x: number) =>
      e.clientX - (ref.current?.getBoundingClientRect().left ?? 0) - x;
    return {
      role: "slider",
      tabIndex: 0,
      "aria-label": move.label,
      "aria-valuemin": least,
      "aria-valuemax": most,
      "aria-valuenow": days,
      "aria-valuetext": move.text,
      "aria-invalid": invalid,
      onPointerDown: (e: PointerEvent<HTMLElement>) => {
        if (grab || e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        setGrab({
          key,
          pointerId: e.pointerId,
          offset: offsetFrom(e, at),
          days: isAfter ? after : Math.min(days, scale),
        });
        // Leaves a box being typed in, which a touch wouldn't.
        e.currentTarget.focus({ preventScroll: true });
      },
      onPointerMove: (e: PointerEvent) => {
        if (grab?.key !== key || grab.pointerId !== e.pointerId) return;
        const x = offsetFrom(e, start) - grab.offset;
        const to = isAfter
          ? within(Math.round((x - (end - start)) / dayAfter))
          : Math.min(scale, Math.round((1 - x / (end - start)) * scale));
        if (to === grab.days) return;
        setGrab({ ...grab, days: to });
        set(to);
      },
      onKeyDown: (e: KeyboardEvent) => {
        const by = (isAfter ? KEYS_AFTER : KEYS)[e.key];
        // With one of these it's the browser's, such as Alt and Left, for Back.
        if (by === undefined || e.altKey || e.ctrlKey || e.metaKey) return;
        e.preventDefault();
        set(days + by);
      },
    };
  };
  const release = (e: PointerEvent) => {
    if (grab?.pointerId === e.pointerId) setGrab(null);
  };
  // Where each can be pressed: no further than halfway to the next one that
  // moves, so that where two overlap, a press goes to the nearer.
  const movable = points.filter(({ move }) => move).sort((a, b) => a.at - b.at);
  const targetOf = (point: DrawnPoint) => {
    const i = movable.indexOf(point);
    const reach = (next?: DrawnPoint) =>
      Math.min(REACH, next ? Math.abs(next.at - point.at) / 2 : REACH);
    const before = reach(movable[i - 1]);
    return { marginLeft: -before, width: before + reach(movable[i + 1]) };
  };

  const overlap = rotation.days;
  const overlaps = overlap !== null && overlap >= 1 && overlap < life;
  // Past a rotation that hasn't happened, they no longer have that long.
  const late = dates !== undefined && overlap !== null && dates.daysLeft <= overlap;

  /** The middle of the break, which stands for the days left out. */
  const breakAt = END + (gap + 7) / 2;
  const inBreak = dates !== undefined && !whole && dates.daysLeft > scale;
  const today = dates && (inBreak ? breakAt : xOf(dates.daysLeft));

  return (
    <div className="pt-1 pb-4">
      <div
        ref={ref}
        // Its row's box is the setting: Save names that, and gives it focus.
        {...notASetting}
        className={cx("relative select-none", dates && "mt-4.5")}
        style={{ height: `calc(${String(LINE + 10)}px + ${String(rows * NAME_ROW)}rem)` }}
      >
        <div
          className="absolute h-[3px] rounded-full bg-border-strong"
          style={{ top: LINE - 1.5, left: END, width: end - END }}
        />
        {/* The days it can still be moved over, after those it's kept for: the
            two never overlap, as their dots wouldn't line up. */}
        {editable && (
          <div
            data-tail=""
            className={cx("absolute border-t-3 border-dotted border-border-strong", settle)}
            style={{
              top: LINE - 1.5,
              left: end + after * dayAfter,
              width: room - after * dayAfter,
            }}
          />
        )}
        {after > 0 && (
          <div
            data-grace=""
            className={cx("absolute border-t-3 border-dotted border-fg-3", settle)}
            style={{ top: LINE - 1.5, left: end, width: after * dayAfter }}
          />
        )}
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
            style={{ top: LINE, left: breakAt }}
          />
        )}
        {today !== undefined && (
          <div data-today="" aria-hidden className="absolute top-0" style={{ left: today }}>
            {/* The break is a mark already. */}
            {!inBreak && (
              <div className="absolute w-px -translate-x-1/2 bg-fg" style={{ height: LINE + 8 }} />
            )}
            <span className="absolute bottom-0 -translate-x-1/2 text-xs/[1.0625rem] font-semibold text-fg">
              Today
            </span>
          </div>
        )}
        {points.map(({ key, at, name, detail, invalid }, i) => (
          <div
            key={key}
            data-point-name={key}
            aria-hidden={dates ? undefined : true}
            className={cx(
              "absolute text-xs/[1.0625rem] whitespace-nowrap text-fg-2 tabular-nums",
              // The two ends' names start and end with the line.
              key === "created" ? "text-left" : at >= width - END ? "text-right" : "text-center",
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
            <span className="block">
              {dates ? <Time at={dates.on[key]} dateOnly /> : detail}
              {dates && key === "gracePeriod" && after === 0 && ", deleted"}
            </span>
          </div>
        ))}
        {points.map((point) => {
          const { key, at, colour, inherited, locked, invalid, move } = point;
          return (
            <div
              key={key}
              {...slider(point)}
              // On every point, as one that's held may stop being a slider.
              // Both, as a press right after a release can take the capture
              // before it's said to be lost.
              onPointerUp={release}
              onLostPointerCapture={release}
              data-point={key}
              data-shape={locked ? "lock" : inherited ? "hollow" : "filled"}
              className={cx(
                // Its target, inside it, takes the presses.
                "pointer-events-none absolute -translate-1/2 rounded-full",
                invalid ? "text-danger" : locked === "above" ? "text-fg-2" : colour,
                // In pixels, as its place on the line is, whatever the text size.
                locked
                  ? "grid size-[18px] place-items-center bg-surface"
                  : cx(
                      key === "expires" ? "size-2" : "size-[14px]",
                      "ring-3 ring-surface",
                      inherited ? "border-[2.5px] border-current bg-surface" : "bg-current",
                    ),
                move &&
                  "cursor-grab touch-none hover:shadow-[0_0_0_6px_var(--accent-soft)] active:cursor-grabbing",
                grab?.key === key && "shadow-[0_0_0_6px_var(--accent-soft)]",
                settle,
              )}
              style={{ top: LINE, left: at }}
            >
              {move && (
                <span
                  className="pointer-events-auto absolute top-1/2 left-1/2 h-11 -translate-y-1/2"
                  style={targetOf(point)}
                />
              )}
              {locked && <Lock size={16} strokeWidth={2.6} />}
            </div>
          );
        })}
      </div>
      {/* Kept in place while there's no number to say, so the row being typed in doesn't move. */}
      {!late && (
        <p
          className="mt-3 text-sm text-fg-2"
          style={overlaps ? undefined : { visibility: "hidden" }}
        >
          Applications have <b className="font-semibold text-fg">{inDays(overlap ?? 0)}</b> to pick
          up the new client secret: from the rotation until the superseded one expires, both work.
        </p>
      )}
    </div>
  );
}
