import { useId, type ReactNode } from "react";

import { Input } from "./Field";

/** A setting's Lock. Without one, the setting has no Lock. */
export interface SettingLock {
  locked: boolean;
  label: string;
  onChange: (locked: boolean) => void;
}

/** What a setting's input needs to be labelled and described. */
export interface SettingInputProps {
  id: string;
  "aria-describedby": string;
  "aria-invalid": boolean;
}

/**
 * One setting of a settings form, such as the Organization defaults or a
 * Team's defaults: its label, its input, help, any errors and any warnings,
 * which don't block saving, and its Lock. Every Lock sits in one column at
 * the right of its card, so they line up whether or not a setting has one.
 */
export function Setting({
  label,
  help,
  errors = [],
  warnings = [],
  lock,
  input,
  children,
}: {
  label: string;
  help: ReactNode;
  errors?: string[];
  /** Each shown after "Warning:". */
  warnings?: string[];
  lock?: SettingLock;
  input: (props: SettingInputProps) => ReactNode;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_76px] gap-x-4 border-t border-border py-4 first:border-t-0 first:pt-0 last:pb-0">
      <div className="flex min-w-0 flex-col gap-1">
        <label htmlFor={id} className="text-xs font-medium text-fg-2">
          {label}
        </label>
        {input({
          id,
          "aria-describedby": `${id}-help ${id}-errors`,
          "aria-invalid": errors.length > 0,
        })}
        <p id={`${id}-help`} className="text-xs text-fg-3">
          {help}
        </p>
        {children}
        <div id={`${id}-errors`}>
          {errors.map((message) => (
            <p key={message} className="mt-1 text-xs text-danger">
              {message}
            </p>
          ))}
          {warnings.map((message) => (
            <p
              key={message}
              className="mt-1.5 rounded-sm bg-warning-soft px-2 py-1.5 text-xs text-warning-soft-fg"
            >
              Warning: {message}
            </p>
          ))}
        </div>
      </div>
      {/* Level with the input: under the label's 16px line and 4px gap. */}
      <div className="mt-5 flex h-[34px] items-center self-start">
        {lock && (
          <label className="flex cursor-pointer items-center gap-1.5 text-[13px] text-fg-2">
            <input
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={lock.locked}
              aria-label={lock.label}
              onChange={(e) => {
                lock.onChange(e.target.checked);
              }}
            />
            Locked
          </label>
        )}
      </div>
    </div>
  );
}

/** A Setting whose input is a number, or a list of them, typed as text. */
export function DaysSetting({
  value,
  onChange,
  inputMode = "numeric",
  placeholder,
  disabled,
  width,
  ...setting
}: {
  label: string;
  help: ReactNode;
  value: string;
  inputMode?: "numeric" | "text";
  placeholder?: string;
  disabled?: boolean;
  /** The input's widest, a Tailwind max-width class; by default it fits its inputMode. */
  width?: string;
  errors?: string[];
  warnings?: string[];
  onChange: (value: string) => void;
  lock?: SettingLock;
  /** Under the help, such as a note about the value. */
  children?: ReactNode;
}) {
  return (
    <Setting
      {...setting}
      input={(props) => (
        <Input
          {...props}
          type="text"
          inputMode={inputMode}
          value={value}
          placeholder={placeholder}
          disabled={disabled}
          onChange={(e) => {
            onChange(e.target.value);
          }}
          className={width ?? (inputMode === "numeric" ? "max-w-40" : "max-w-64")}
        />
      )}
    />
  );
}
