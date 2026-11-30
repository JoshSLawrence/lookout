import { ChevronDown } from "lucide-react";
import { createContext, use, useId, type ComponentProps, type ReactNode } from "react";

import { ChangedMark, NotSavedText } from "./ChangedMark";
import { cx, inputStyles } from "./styles";

interface FieldControl {
  id: string;
  describedBy: string | undefined;
  invalid: boolean;
}

const FieldContext = createContext<FieldControl | null>(null);

/**
 * The id, description and validity a control in a Field takes. The Field's
 * id wins over the control's own, so the label always points at it.
 */
function useFieldControl(props: {
  id?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: ComponentProps<"input">["aria-invalid"];
}) {
  const field = use(FieldContext);
  return {
    id: field?.id ?? props.id,
    "aria-describedby": props["aria-describedby"] ?? field?.describedBy,
    "aria-invalid": props["aria-invalid"] ?? (field?.invalid === true ? true : undefined),
  };
}

/**
 * A label, one control, and optional help and error text. The Input,
 * Select or Textarea inside takes the label, and the help and error as its
 * description, so a screen reader reads them with it.
 */
export function Field({
  label,
  help,
  error,
  changed,
  describedBy: more,
  className,
  children,
}: {
  label: ReactNode;
  help?: ReactNode;
  /** Why the value isn't valid. It marks the control invalid. */
  error?: ReactNode;
  /** Whether it differs from what's saved, in a settings form: a dot, and "not saved". */
  changed?: boolean;
  /** The ids of more that describes the control, after its help and error, such as an alert about it. */
  describedBy?: string;
  className?: string;
  children: ReactNode;
}) {
  const id = useId();
  const helpId = `${id}-help`;
  const errorId = `${id}-error`;
  const hasError = error !== undefined && error !== null && error !== false;
  const describedBy =
    [help === undefined ? null : helpId, hasError ? errorId : null, more ?? null]
      .filter(Boolean)
      .join(" ") || undefined;
  return (
    <div className={cx("flex min-w-0 flex-col gap-1", className)}>
      <label htmlFor={id} className="text-xs font-medium text-fg-2">
        <ChangedMark changed={changed} />
        {label}
        <NotSavedText changed={changed} />
      </label>
      <FieldContext value={{ id, describedBy, invalid: hasError }}>{children}</FieldContext>
      {help !== undefined && (
        <p id={helpId} className="text-xs text-fg-3">
          {help}
        </p>
      )}
      {hasError && (
        <p id={errorId} className="text-xs text-danger">
          {error}
        </p>
      )}
    </div>
  );
}

const invalidStyles = "aria-invalid:border-danger";

/** A 34px text input. */
export function Input({ className, ...props }: ComponentProps<"input">) {
  const control = useFieldControl(props);
  return (
    <input
      className={cx(inputStyles, "h-[34px] w-full py-0", invalidStyles, className)}
      {...props}
      {...control}
    />
  );
}

/** A multi-line text input that grows downwards. */
export function Textarea({ className, ...props }: ComponentProps<"textarea">) {
  const control = useFieldControl(props);
  return (
    <textarea
      className={cx(inputStyles, "min-h-[84px] w-full resize-y py-2", invalidStyles, className)}
      {...props}
      {...control}
    />
  );
}

/**
 * A native select, styled, with a chevron. className applies to its
 * wrapper, which is full width unless it says otherwise.
 */
export function Select({
  className,
  selectClassName,
  ...props
}: ComponentProps<"select"> & { selectClassName?: string }) {
  const control = useFieldControl(props);
  return (
    <span className={cx("relative inline-flex w-full min-w-0", className)}>
      <select
        className={cx(
          inputStyles,
          "h-[34px] w-full min-w-0 cursor-pointer appearance-none py-0 pr-8",
          invalidStyles,
          selectClassName,
        )}
        {...props}
        {...control}
      />
      <ChevronDown
        aria-hidden
        size={15}
        className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-fg-3"
      />
    </span>
  );
}

type ChoiceProps = Omit<ComponentProps<"input">, "type"> & {
  label: ReactNode;
  help?: ReactNode;
  /**
   * Beside the label and help where the row has room (28rem), and under
   * them where it hasn't, such as a preview of the choice. Not part of the
   * label: a picture there should be aria-hidden, with the label saying it.
   * With an aside, the row is a container around the grid, and className
   * goes on it; a press anywhere on it, the aside and help included, makes
   * the choice.
   */
  aside?: ReactNode;
};

/** A checkbox with its label beside it, and optional help under the label. */
export function Checkbox(props: ChoiceProps) {
  return <Choice type="checkbox" {...props} />;
}

/**
 * A radio button with its label beside it, and optional help under the
 * label. Give each of a group the same name, inside a fieldset whose legend
 * names the choice.
 */
export function Radio(props: ChoiceProps) {
  return <Choice type="radio" {...props} />;
}

function Choice({
  type,
  label,
  help,
  aside,
  className,
  ...props
}: ChoiceProps & { type: "checkbox" | "radio" }) {
  const id = useId();
  const helpId = `${id}-help`;
  const hasAside = aside !== undefined && aside !== null && aside !== false;
  const row = (
    <div
      className={cx(
        "grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 text-[13.5px] text-fg",
        // With an aside, the row is the container it measures, below.
        hasAside
          ? // A third row takes the aside's extra height, so the help stays under the label.
            "@md:grid-cols-[auto_minmax(0,1fr)_auto] @md:grid-rows-[auto_auto_1fr]"
          : cx("has-disabled:opacity-60", className),
      )}
    >
      <input
        type={type}
        className="peer mt-0.5 size-4 cursor-pointer accent-accent disabled:cursor-not-allowed"
        aria-describedby={help === undefined ? undefined : helpId}
        {...props}
        id={id}
      />
      <label htmlFor={id} className="cursor-pointer peer-disabled:cursor-not-allowed">
        {label}
      </label>
      {help !== undefined && (
        <p id={helpId} className="col-start-2 text-xs text-fg-3">
          {help}
        </p>
      )}
      {hasAside && (
        <div className="col-start-2 mt-2 justify-self-start @md:col-start-3 @md:row-span-3 @md:row-start-1 @md:mt-0 @md:ml-3 @md:self-center">
          {aside}
        </div>
      )}
    </div>
  );
  if (!hasAside) return row;
  return (
    <div
      className={cx(
        "@container cursor-pointer has-disabled:cursor-not-allowed has-disabled:opacity-60",
        className,
      )}
      // The whole row is one target, as it looks: a press on its help or
      // aside makes the choice, as one on its label does. The keyboard has
      // the input itself.
      onClick={(ev) => {
        if (ev.defaultPrevented || !(ev.target instanceof Element)) return;
        // The input and its label act by themselves, and a control in the
        // aside, such as a button or a link, is a press of its own.
        const hit = ev.target.closest(
          "input, label, a, button, select, textarea, summary, [tabindex]",
        );
        if (hit && ev.currentTarget.contains(hit)) return;
        const input = ev.currentTarget.querySelector("input");
        if (!input || input.disabled) return;
        // Focused, as a press on its label leaves it, so the arrow keys
        // then move through the group.
        input.focus();
        input.click();
      }}
    >
      {row}
    </div>
  );
}
