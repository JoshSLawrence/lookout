// Class strings the components share, and that a page can put on an
// element of its own, such as a TanStack Link that looks like a button.
// Colours come only from the design tokens (docs/design/direction.md).

/** Joins class names, skipping the falsy ones. */
export function cx(...classes: (string | false | null | undefined)[]): string {
  return classes.filter(Boolean).join(" ");
}

/** Colour changes at 120ms on the one easing curve. */
export const controlMotion =
  "transition-[color,background-color,border-color,box-shadow,transform,opacity] duration-[120ms] ease-out";

/** A text control's focus: a --ring border with a soft 3px ring. */
export const controlFocus =
  "focus-visible:border-ring focus-visible:shadow-[0_0_0_3px_color-mix(in_srgb,var(--ring)_25%,transparent)] focus-visible:outline-none";

/**
 * The button variants, from direction.md §3. One primary per view; danger
 * is a red ghost, and danger-solid is only for a dialog's confirm button.
 */
export const buttonVariants = {
  primary:
    "border-accent bg-accent text-accent-fg shadow-sm hover:border-accent-hover hover:bg-accent-hover",
  secondary: "border-border-strong bg-surface text-fg hover:bg-surface-2",
  ghost: "border-transparent bg-transparent text-fg-2 hover:bg-surface-2 hover:text-fg",
  danger:
    "border-transparent bg-transparent text-danger hover:bg-danger-soft hover:text-danger-soft-fg",
  "danger-solid": "border-danger bg-danger text-danger-fg hover:opacity-90",
} as const;

export type ButtonVariant = keyof typeof buttonVariants;

/** 34, 28 and 24px: headers, table rows, and inline in cards. */
export const buttonSizes = {
  md: "h-[34px] text-[13.5px]",
  sm: "h-7 text-[12.5px]",
  xs: "h-6 text-xs",
} as const;

export type ButtonSize = keyof typeof buttonSizes;

/** The side padding of a button with a label, at each size. */
const buttonPadding = { md: "px-3", sm: "px-2.5", xs: "px-2" } as const;

/**
 * The square of an icon-only button of each size, with no side padding.
 * The padding is left out rather than reset: px-0 can't override px-3,
 * which comes after it in the built CSS.
 */
const iconButtonSizes = { md: "w-[34px]", sm: "w-7", xs: "w-6" } as const;

/**
 * The classes of a button, for a link or a trigger that looks like one.
 * With iconOnly, it's a square icon button, as a Button with an icon and
 * no children is.
 */
export function buttonStyles(
  variant: ButtonVariant = "secondary",
  size: ButtonSize = "md",
  { iconOnly = false }: { iconOnly?: boolean } = {},
) {
  return cx(
    "inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-sm border font-medium whitespace-nowrap select-none active:translate-y-[0.5px] disabled:cursor-not-allowed disabled:opacity-50 disabled:active:translate-y-0",
    controlMotion,
    buttonVariants[variant],
    buttonSizes[size],
    iconOnly ? iconButtonSizes[size] : buttonPadding[size],
  );
}

/**
 * A text control without a fixed height, for an input, select or textarea
 * that isn't a Field's yet.
 */
export const inputStyles = cx(
  "rounded-sm border border-border-strong bg-surface px-2.5 py-1.5 text-[13.5px] text-fg placeholder:text-fg-3 disabled:cursor-not-allowed disabled:opacity-60",
  controlMotion,
  controlFocus,
);

/**
 * A link in a sentence, or an action written as text. It's underlined, not
 * only on hover, so it isn't told apart by colour alone (WCAG 1.4.1). Links
 * in navigation and buttons don't use it, and data links have their own.
 */
export const linkStyles = "text-link underline decoration-1 underline-offset-2 hover:decoration-2";

/**
 * A link that is data: an object's name, a Team in a column, a count. It
 * keeps the data's colour and is always underlined, so it's told from the
 * text beside it without colour or a pointer. On hover it turns --link.
 */
export const dataLinkStyles =
  "text-fg underline decoration-fg-3 decoration-1 underline-offset-[3px] transition-colors duration-[120ms] ease-out hover:text-link hover:decoration-link hover:decoration-2";

/**
 * A link around a Pill that opens the list behind it. The underline is on
 * the Pill, not the link, so it takes the Pill's own text colour.
 */
export const pillLinkStyles =
  "relative inline-flex rounded-pill *:underline *:decoration-1 *:underline-offset-2 hover:*:decoration-2";

/**
 * A short answer that shows more in a popover. Dotted, so it isn't taken
 * for a link: a solid underline opens a page, a dotted one shows more here.
 */
export const moreStyles = "underline decoration-dotted decoration-1 underline-offset-2";

/**
 * The column each page's content sits in, beside the sidebar: up to 1280px,
 * with the gutters of direction.md §2.3, 16px on a phone, 24px on a tablet
 * and 32px on a desktop.
 */
export const pageWidth = "w-full max-w-[1280px] px-4 min-[860px]:px-6 min-[1024px]:px-8";

/**
 * A table's actions column, kept in view at the right when the table
 * scrolls sideways: on its cells, and with stickyActionsHead on its
 * heading. It's opaque, so cells scrolling under it don't show through,
 * and on a hovered row it takes the colour the row's other cells do.
 */
export const stickyActions =
  "sticky right-0 bg-surface [tr:hover>&]:bg-[color-mix(in_srgb,var(--surface-2)_60%,var(--surface))]!";

/** The heading of a stickyActions column, above the sticky header row's cells. */
export const stickyActionsHead = "right-0 z-[2]";

/** One tab, routed or local. Active: --fg text with a 2px accent bar. */
export const tabStyles = cx(
  "relative shrink-0 cursor-pointer rounded-t-sm px-2 pt-2 pb-2.5 text-[13.5px] font-medium whitespace-nowrap text-fg-2 hover:bg-surface-2 hover:text-fg",
  controlMotion,
  "after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:rounded-full after:bg-accent after:opacity-0 after:transition-opacity after:duration-[180ms]",
  "[&.active]:text-fg [&.active]:after:opacity-100 aria-selected:text-fg aria-selected:after:opacity-100",
);

/** The tones a Pill or Callout can take. */
export const toneStyles = {
  neutral: "bg-neutral-soft text-neutral-soft-fg",
  accent: "bg-accent-soft text-accent-soft-fg",
  danger: "bg-danger-soft text-danger-soft-fg",
  warning: "bg-warning-soft text-warning-soft-fg",
  success: "bg-success-soft text-success-soft-fg",
  info: "bg-info-soft text-info-soft-fg",
} as const;

export type Tone = keyof typeof toneStyles;

/** A setting's number boxes, and what they count, in a row that wraps. */
export const numberRow = "flex flex-wrap items-center gap-x-2.5 gap-y-1";

/** A box for a number of days, in a numberRow. */
export const daysBox = "max-w-[76px] tabular-nums";
