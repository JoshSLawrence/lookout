import { useId, type ReactNode } from "react";

import { ChangedMark, NotSavedText, notSaved } from "./ChangedMark";
import { Input } from "./Field";
import { cx, daysBox, numberRow } from "./styles";

/** A setting's Lock. Without one, the setting has no Lock. */
export interface SettingLock {
  locked: boolean;
  label: string;
  onChange: (locked: boolean) => void;
  /** Whether the Lock differs from what's saved: a dot before it, and "not saved". */
  changed?: boolean;
}

/** What a setting's input needs to be labelled and described. */
export interface SettingInputProps {
  id: string;
  "aria-describedby": string;
  "aria-invalid": boolean;
  /** For a group, such as a radiogroup, the ID of the label that names it. */
  "aria-labelledby"?: string;
}

/**
 * One setting of a settings form, such as the Organization defaults or a
 * Team's defaults: its label, its input, help, any errors and any warnings,
 * which don't block saving, and its Lock. Every Lock sits in one column at
 * the right of its card, so they line up whether or not a setting has one.
 * In a card whose body is a `@container/settings`, narrower than 420px, the
 * Lock goes under its setting instead, and a setting with none has the
 * whole width.
 */
export function Setting({
  label,
  help,
  errors = [],
  warnings = [],
  lock,
  lockColumn = true,
  group = false,
  changed,
  input,
  children,
  nested,
}: {
  label: string;
  /** What its label and input don't say, if anything. */
  help?: ReactNode;
  /**
   * Whether its value differs from what's saved, in a settings form: a dot
   * before its label, and "not saved" after it. Its Lock has its own.
   */
  changed?: boolean;
  /** Each a sentence: text, or text with a count that opens a list. */
  errors?: ReactNode[];
  /** Each shown after "Warning:". */
  warnings?: ReactNode[];
  lock?: SettingLock;
  /** Whether it keeps the column for a Lock: not in a form where no setting has one. */
  lockColumn?: boolean;
  /**
   * Whether the input is a group of controls, such as a radiogroup, which
   * the label names by aria-labelledby rather than for.
   */
  group?: boolean;
  input: (props: SettingInputProps) => ReactNode;
  /** Under the help, such as a note about the value. */
  children?: ReactNode;
  /** A setting that belongs to this one, under its errors. */
  nested?: ReactNode;
}) {
  const id = useId();
  const labelClass = "text-xs font-medium text-fg-2";
  return (
    <div
      className={cx(
        "grid gap-x-4 border-t border-border py-4 first:border-t-0 first:pt-0 last:pb-0",
        lockColumn
          ? "grid-cols-[minmax(0,1fr)_76px] @max-[420px]/settings:grid-cols-1"
          : "grid-cols-1",
      )}
    >
      <div className="flex min-w-0 flex-col gap-1">
        {group ? (
          <span id={`${id}-label`} className={labelClass}>
            <ChangedMark changed={changed} />
            {label}
            <NotSavedText changed={changed} />
          </span>
        ) : (
          <label htmlFor={id} className={labelClass}>
            <ChangedMark changed={changed} />
            {label}
            <NotSavedText changed={changed} />
          </label>
        )}
        {input({
          id,
          "aria-describedby": cx(help !== undefined && `${id}-help`, `${id}-errors`),
          "aria-invalid": errors.length > 0,
          ...(group ? { "aria-labelledby": `${id}-label` } : {}),
        })}
        {help !== undefined && (
          <p id={`${id}-help`} className="text-xs text-fg-3">
            {help}
          </p>
        )}
        {children}
        <div id={`${id}-errors`}>
          {errors.map((message, i) => (
            <p key={messageKey(message, i)} className="mt-1 text-xs text-danger">
              {message}
            </p>
          ))}
          {warnings.map((message, i) => (
            <p
              key={messageKey(message, i)}
              className="mt-1.5 rounded-sm bg-warning-soft px-2 py-1.5 text-xs text-warning-soft-fg"
            >
              Warning: {message}
            </p>
          ))}
        </div>
        {nested}
      </div>
      {/* Level with the input: under the label's 16px line and 4px gap. */}
      {lockColumn && (
        <div className="mt-5 flex h-[34px] items-center self-start @max-[420px]/settings:mt-2 @max-[420px]/settings:h-auto @max-[420px]/settings:empty:hidden">
          {lock && (
            <label className="flex cursor-pointer items-center gap-1.5 text-[13px] text-fg-2">
              {/* In the gap before the column, which has no room for it beside "Locked". */}
              <ChangedMark
                changed={lock.changed}
                className="-ml-3 mr-0 mb-0 @max-[420px]/settings:ml-0"
              />
              <input
                type="checkbox"
                className="size-4 cursor-pointer accent-accent"
                checked={lock.locked}
                aria-label={lock.changed === true ? `${lock.label}${notSaved}` : lock.label}
                onChange={(e) => {
                  lock.onChange(e.target.checked);
                }}
              />
              Locked
            </label>
          )}
        </div>
      )}
    </div>
  );
}

/** A message's key: its text, or where it is when it's more than text. */
function messageKey(message: ReactNode, i: number): string {
  return typeof message === "string" ? message : `#${String(i)}`;
}

/** A Setting whose input is a number, or a list of them, typed as text. */
export function DaysSetting({
  value,
  onChange,
  inputMode = "numeric",
  placeholder,
  disabled,
  width,
  unit,
  beside,
  ...setting
}: {
  label: string;
  help?: ReactNode;
  changed?: boolean;
  value: string;
  inputMode?: "numeric" | "text";
  placeholder?: string;
  disabled?: boolean;
  /** The input's widest, a Tailwind max-width class; by default it fits its inputMode. */
  width?: string;
  /** What the number counts, beside the input: "days before expiry". */
  unit?: string;
  /** After the unit, such as a link that sets the value, given the input's ID. */
  beside?: (id: string) => ReactNode;
  errors?: ReactNode[];
  warnings?: ReactNode[];
  onChange: (value: string) => void;
  lock?: SettingLock;
  lockColumn?: boolean;
  /** Under the help, such as a note about the value. */
  children?: ReactNode;
  /** A setting that belongs to this one, under its errors. */
  nested?: ReactNode;
}) {
  return (
    <Setting
      {...setting}
      input={(props) => {
        const unitId = `${props.id}-unit`;
        const input = (
          <Input
            {...props}
            aria-describedby={cx(unit !== undefined && unitId, props["aria-describedby"])}
            type="text"
            inputMode={inputMode}
            value={value}
            placeholder={placeholder}
            disabled={disabled}
            onChange={(e) => {
              onChange(e.target.value);
            }}
            className={
              width ??
              (unit !== undefined ? daysBox : inputMode === "numeric" ? "max-w-40" : "max-w-64")
            }
          />
        );
        if (unit === undefined) return input;
        return (
          <div className={numberRow}>
            {input}
            <span id={unitId} className="text-sm text-fg-2">
              {unit}
            </span>
            {beside?.(props.id)}
          </div>
        );
      }}
    />
  );
}
