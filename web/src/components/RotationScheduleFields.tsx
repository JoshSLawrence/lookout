import { Lock } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type SyntheticEvent } from "react";

import { plural } from "../labels";
import { RotationSchedule, type SchedulePoint } from "./RotationSchedule";
import { DaysSetting, Select, Setting, cx, linkStyles, numberRow, type SettingLock } from "./ui";

/** One value of the rotation schedule, as a form at any level sets it. */
export interface ScheduleRow {
  /** What's in its box, or chosen in its select. */
  value: string;
  /** The days in force, where its point goes: null while what's typed isn't a number. */
  days: number | null;
  /** What it follows, such as "Organization default", if it isn't set here. */
  inherited?: string | false;
  /** Who Locks it, a sentence, when a level above does: it can't be changed here. */
  lockedAbove?: ReactNode;
  /** This level's own Lock. */
  lock?: Omit<SettingLock, "label">;
  /** Whether it differs from what's saved, in a settings form. */
  changed?: boolean;
  errors?: ReactNode[];
  warnings?: ReactNode[];
  /** Whether its point is red, if that isn't whenever it has errors. */
  invalid?: boolean;
  /** Where its value comes from, after its help. */
  source?: ReactNode;
  /** The link that goes back to the level above's value, while it has its own. */
  follow?: { text: string; onPress: () => void } | false;
  placeholder?: string;
  /** The width of its box, a Tailwind max-width class, if it isn't a number's. */
  width?: string;
  onChange: (value: string) => void;
  /** Under its help, such as the Teams that set their own. */
  children?: ReactNode;
}

/** The Lifetime's row, whose value is one of its options. */
export interface LifetimeRow extends ScheduleRow {
  days: number;
  options: { value: string; label: string }[];
}

/** What every form calls each value, and says it does. */
const names = {
  lifetime: {
    label: "Lifetime",
    inSentence: "the Lifetime",
    help: "How long a new client secret stays valid, from the day it’s created.",
  },
  headsUp: {
    label: "Heads-up email",
    inSentence: "the Heads-up email",
    help: "Tells the Team that a rotation is coming.",
  },
  threshold: {
    label: "Rotation",
    inSentence: "the rotation",
    help: "Lookout creates a new client secret and writes it to Key Vault. The one it replaces is now superseded, and keeps working until it expires.",
  },
  deletionWarning: {
    label: "Deletion warning email",
    inSentence: "the Deletion warning email",
    help: "Says the superseded client secret is about to expire and be deleted.",
  },
} as const;

/** A row's point on the line. */
function pointOf(row: ScheduleRow): SchedulePoint {
  return {
    days: row.days,
    inherited: Boolean(row.inherited),
    locked:
      row.lockedAbove !== undefined ? "above" : row.lock?.locked === true ? "here" : undefined,
    invalid: row.invalid ?? (row.errors ?? []).length > 0,
  };
}

/** The point of a row whose value is days before expiry: one that moves, unless it's Locked above. */
function movingPointOf(key: "headsUp" | "threshold" | "deletionWarning", row: ScheduleRow) {
  const point = pointOf(row);
  if (row.lockedAbove !== undefined || row.days === null) return point;
  const text = [
    `${plural(row.days, "day")} before expiry`,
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
  saving,
  lockColumn = true,
  className,
}: {
  lifetime: LifetimeRow;
  headsUp: ScheduleRow;
  threshold: ScheduleRow;
  deletionWarning: ScheduleRow;
  /** Whether the form is saving: a save from the keyboard finishes a number too. */
  saving: boolean;
  /** Whether the rows keep a column for a Lock: not on a Rotation binding, which has none. */
  lockColumn?: boolean;
  className?: string;
}) {
  const { typing, onInput, onBlur } = useTyping();
  /** What a row's Setting takes, whatever its input is. */
  const setting = (key: keyof typeof names, row: ScheduleRow) => ({
    label: names[key].label,
    help: row.lockedAbove ? (
      <span className="inline-flex items-start gap-1">
        <Lock aria-hidden size={12} className="mt-0.5 shrink-0" />
        <span>{row.lockedAbove}</span>
      </span>
    ) : (
      <>
        {names[key].help} {row.source}
      </>
    ),
    changed: row.changed,
    errors: row.errors,
    warnings: row.warnings,
    lock: row.lock && { ...row.lock, label: `Lock ${names[key].inSentence}` },
    lockColumn,
    children: row.children,
  });
  /** The link back to the level above's value. It goes once pressed, so focus goes to its box. */
  const follow = (key: keyof typeof names, row: ScheduleRow, id: string) =>
    row.follow && (
      <button
        type="button"
        className={cx("cursor-pointer text-left text-[13px]", linkStyles)}
        // Named for its row, as each row can have one.
        aria-label={`${row.follow.text} for ${names[key].inSentence}`}
        onClick={() => {
          if (row.follow) row.follow.onPress();
          document.getElementById(id)?.focus();
        }}
      >
        {row.follow.text}
      </button>
    );
  const days = (key: "headsUp" | "threshold" | "deletionWarning", row: ScheduleRow) => (
    <DaysSetting
      {...setting(key, row)}
      unit="days before expiry"
      value={row.value}
      disabled={row.lockedAbove !== undefined}
      placeholder={row.placeholder}
      width={row.width}
      onChange={row.onChange}
      beside={(id) => follow(key, row, id)}
    />
  );
  return (
    <div className={className} onInput={onInput} onBlur={onBlur}>
      <RotationSchedule
        lifetime={{ ...pointOf(lifetime), days: lifetime.days }}
        headsUp={movingPointOf("headsUp", headsUp)}
        rotation={movingPointOf("threshold", threshold)}
        deletionWarning={movingPointOf("deletionWarning", deletionWarning)}
        typing={typing && !saving}
      />
      <Setting
        {...setting("lifetime", lifetime)}
        input={(props) => (
          <div className={numberRow}>
            <Select
              {...props}
              className={lifetime.width ?? "max-w-40"}
              disabled={lifetime.lockedAbove !== undefined}
              value={lifetime.value}
              onChange={(e) => {
                lifetime.onChange(e.target.value);
              }}
            >
              {lifetime.options.map(({ value, label }) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </Select>
            {follow("lifetime", lifetime, props.id)}
          </div>
        )}
      />
      {days("headsUp", headsUp)}
      {days("threshold", threshold)}
      {days("deletionWarning", deletionWarning)}
    </div>
  );
}
