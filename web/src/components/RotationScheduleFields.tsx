import { Lock } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type SyntheticEvent } from "react";

import { plural, rotationValueName } from "../labels";
import { MIN_LIFETIME_DAYS } from "../rotationPolicy";
import { RotationSchedule, type SchedulePoint } from "./RotationSchedule";
import { Button, DaysSetting, cx, linkStyles, type SettingLock } from "./ui";

/** One value of the rotation schedule, as a form at any level sets it. */
export interface ScheduleRow {
  /** What's in its box. */
  value: string;
  /** The days in force, where its point goes: null while what's typed isn't a number. */
  days: number | null;
  /** What a Team's follows, such as "Organization default", if it isn't set here. */
  inherited?: string | false;
  /** Who Locks it, in sentences, when a level above does: it can't be typed here. */
  lockedAbove?: ReactNode;
  /** This level's own Lock. */
  lock?: Omit<SettingLock, "label">;
  /** Whether it differs from what's saved, in a settings form. */
  changed?: boolean;
  errors?: ReactNode[];
  warnings?: ReactNode[];
  /** What it's instead of, after its help. */
  source?: ReactNode;
  /** The link that uses the level above's value, or what a new Rotation binding does, while it has another. */
  follow?: { text: string; onPress: () => void } | false;
  placeholder?: string;
  /** The width of its box, a Tailwind max-width class, if it isn't a number's. */
  width?: string;
  onChange: (value: string) => void;
  /** Under its help, such as the Teams that set their own. */
  children?: ReactNode;
}

/** The Lifetime's row. */
export interface LifetimeRow extends ScheduleRow {
  /** The longest it can be, which its help and its quick picks stop at. */
  longest: number;
  /** Under its errors: the longest a Team or a Rotation binding may choose. */
  nested?: ReactNode;
}

/** A value that has a point to move, and what its days count from. */
type MovingKey = Exclude<keyof typeof names, "lifetime">;
const unitOf = (key: MovingKey) => (key === "gracePeriod" ? "after expiry" : "before expiry");

/** The Lifetimes offered beside the box, to press rather than type. */
const COMMON_LIFETIMES = [90, 180, 365, 730];

/** What every form calls each value, and says it does. */
const names = {
  lifetime: {
    label: rotationValueName("lifetimeDays"),
    help: "How long a new client secret stays valid, from the day it’s created",
  },
  headsUp: {
    label: rotationValueName("headsUpOffsetDays"),
    help: "Tells the Team that a rotation is coming.",
  },
  threshold: {
    label: rotationValueName("rotationThresholdDays"),
    help: "Lookout creates a new client secret and writes it to Key Vault.",
  },
  deletionWarning: {
    label: rotationValueName("deletionWarningOffsetDays"),
    help: "Says the superseded client secret is about to expire and be deleted.",
  },
  gracePeriod: {
    label: rotationValueName("gracePeriodDays"),
    help: "How long Lookout leaves the superseded client secret in Entra after it expires: 0 to 7 days. It no longer works, but anyone looking for it can see that it expired.",
  },
} as const;

/** A value in a sentence: "the Heads-up email", "the rotation". */
const inSentence = (key: keyof typeof names) =>
  key === "threshold" ? "the rotation" : `the ${names[key].label}`;

/** A row's point on the line. */
function pointOf(row: ScheduleRow): SchedulePoint {
  return {
    days: row.days,
    inherited: Boolean(row.inherited),
    locked:
      row.lockedAbove !== undefined ? "above" : row.lock?.locked === true ? "here" : undefined,
    invalid: (row.errors ?? []).length > 0,
  };
}

/** The point of a row whose value is days before or after expiry: one that moves, unless it's Locked above. */
function movingPointOf(key: MovingKey, row: ScheduleRow) {
  const point = pointOf(row);
  if (row.lockedAbove !== undefined || row.days === null) return point;
  const text = [
    `${plural(row.days, "day")} ${unitOf(key)}`,
    row.lock?.locked && "Locked",
    row.inherited,
  ];
  return {
    ...point,
    move: {
      label: names[key].label,
      text: text.filter(Boolean).join(", "),
      onMove: (days: number) => {
        row.onChange(String(days));
      },
    },
  };
}

/**
 * Whether a number is being typed: from the first key until focus leaves its
 * box. If a press takes the focus, until the press has clicked: finishing the
 * number refits the line, which can move everything under it, and what was
 * pressed has to stay under the pointer to get its click.
 */
function useTyping() {
  const [typing, setTyping] = useState(false);
  const pressed = useRef(false);
  const left = useRef(false);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const press = () => {
      clearTimeout(timer);
      pressed.current = true;
    };
    const released = () => {
      clearTimeout(timer);
      pressed.current = false;
      if (!left.current) return;
      left.current = false;
      setTyping(false);
    };
    const release = (e: MouseEvent) => {
      if (!pressed.current || e.buttons > 0) return;
      clearTimeout(timer);
      // The click comes right after the release, before any timer.
      timer = setTimeout(released);
    };
    const key = (e: KeyboardEvent) => {
      // Not one held down, or Shift and the like, which go with a press.
      if (!e.repeat && !["Shift", "Control", "Alt", "Meta"].includes(e.key)) released();
    };
    // Focus moves on the mousedown, for a pen and a tap too. A move with no
    // button down, or a key, ends a press whose release never came, such as
    // one that a select's popup took.
    window.addEventListener("mousedown", press, true);
    window.addEventListener("mouseup", release, true);
    window.addEventListener("mousemove", release, true);
    window.addEventListener("keydown", key, true);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("mousedown", press, true);
      window.removeEventListener("mouseup", release, true);
      window.removeEventListener("mousemove", release, true);
      window.removeEventListener("keydown", key, true);
    };
  }, []);
  return {
    typing,
    onInput: (e: SyntheticEvent) => {
      if (!(e.target instanceof HTMLInputElement) || e.target.type !== "text") return;
      left.current = false;
      setTyping(true);
    },
    onBlur: () => {
      if (pressed.current) left.current = true;
      else setTyping(false);
    },
  };
}

/**
 * The rotation schedule as a form sets it, for the Organization, a Team or a
 * Rotation binding: the line, then a row for each value in time order. The
 * line follows the rows, and moving a point does what typing its number does.
 * It keeps its scale while a number is typed, and fits it once focus leaves
 * the box, or the form saves (useTyping).
 */
export function RotationScheduleFields({
  lifetime,
  headsUp,
  threshold,
  deletionWarning,
  gracePeriod,
  saving,
  lockColumn = true,
  className,
}: {
  lifetime: LifetimeRow;
  headsUp: ScheduleRow;
  threshold: ScheduleRow;
  deletionWarning: ScheduleRow;
  gracePeriod: ScheduleRow;
  /** Whether the form is saving: a save from the keyboard finishes a number too. */
  saving: boolean;
  /** Whether the rows keep a column for a Lock: not on a Rotation binding, which has none. */
  lockColumn?: boolean;
  className?: string;
}) {
  const { typing, onInput, onBlur } = useTyping();
  /** What a row's Setting takes, whatever its input is. */
  const setting = (key: keyof typeof names, row: ScheduleRow, help: string = names[key].help) => ({
    label: names[key].label,
    help: row.lockedAbove ? (
      <span className="inline-flex items-start gap-1">
        <Lock aria-hidden size={12} className="mt-0.5 shrink-0" />
        <span>{row.lockedAbove}</span>
      </span>
    ) : (
      <>
        {help} {row.source}
      </>
    ),
    changed: row.changed,
    errors: row.errors,
    warnings: row.warnings,
    lock: row.lock && { ...row.lock, label: `Lock ${inSentence(key)}` },
    lockColumn,
    children: row.children,
  });
  /** The link that uses the other value. It goes once pressed, so focus goes to its box, or to what says it's Locked. */
  const follow = (key: keyof typeof names, row: ScheduleRow, id: string) =>
    row.follow && (
      <button
        type="button"
        className={cx("cursor-pointer text-left text-[13px]", linkStyles)}
        // Named for its row, as each row can have one.
        aria-label={`${row.follow.text} for the ${names[key].label}`}
        onClick={() => {
          if (row.follow) row.follow.onPress();
          const locked = row.lockedAbove !== undefined;
          const next = document.getElementById(locked ? `${id}-help` : id);
          if (locked && next) next.tabIndex = -1;
          next?.focus();
        }}
      >
        {row.follow.text}
      </button>
    );
  const commonLifetimes = COMMON_LIFETIMES.filter((d) => d <= lifetime.longest);
  /** What a row's box takes. */
  const box = (row: ScheduleRow) => ({
    value: row.value,
    disabled: row.lockedAbove !== undefined,
    placeholder: row.placeholder,
    width: row.width,
    onChange: row.onChange,
  });
  const days = (key: MovingKey, row: ScheduleRow) => (
    <DaysSetting
      {...setting(key, row)}
      {...box(row)}
      unit={`days ${unitOf(key)}`}
      beside={(id) => follow(key, row, id)}
    />
  );
  return (
    <div className={className} onInput={onInput} onBlur={onBlur}>
      <RotationSchedule
        lifetime={pointOf(lifetime)}
        headsUp={movingPointOf("headsUp", headsUp)}
        rotation={movingPointOf("threshold", threshold)}
        deletionWarning={movingPointOf("deletionWarning", deletionWarning)}
        gracePeriod={movingPointOf("gracePeriod", gracePeriod)}
        typing={typing && !saving}
      />
      <DaysSetting
        {...setting(
          "lifetime",
          lifetime,
          `${names.lifetime.help}: ${String(MIN_LIFETIME_DAYS)} to ${String(lifetime.longest)} days.`,
        )}
        {...box(lifetime)}
        unit="days"
        nested={lifetime.nested}
        beside={(id) => (
          <>
            {lifetime.lockedAbove === undefined && commonLifetimes.length > 0 && (
              <span role="group" aria-label="Common Lifetimes" className="inline-flex gap-1">
                {commonLifetimes.map((d) => (
                  <Button
                    key={d}
                    size="xs"
                    className="tabular-nums"
                    aria-label={plural(d, "day")}
                    onClick={() => {
                      lifetime.onChange(String(d));
                    }}
                  >
                    {d}
                  </Button>
                ))}
              </span>
            )}
            {follow("lifetime", lifetime, id)}
          </>
        )}
      />
      {days("headsUp", headsUp)}
      {days("threshold", threshold)}
      {days("deletionWarning", deletionWarning)}
      {days("gracePeriod", gracePeriod)}
    </div>
  );
}
