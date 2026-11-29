import { Check, ExternalLink, type LucideIcon } from "lucide-react";
import { DropdownMenu as RadixMenu } from "radix-ui";
import { useId, type ReactNode } from "react";

import { controlMotion, cx } from "./styles";

/**
 * A menu that opens from a button: the arrow keys move through its items,
 * typing jumps to one, Escape closes it and focus goes back to the button.
 * It isn't modal: the page stays in the accessibility tree, as nothing on
 * it is out of reach, and Tab or a click outside closes the menu.
 */
export function DropdownMenu({
  trigger,
  align = "start",
  label,
  className,
  onOpenChange,
  onCloseAutoFocus,
  children,
}: {
  /** The button that opens it. */
  trigger: ReactNode;
  align?: "start" | "center" | "end";
  /** The menu's accessible name, when its trigger's text isn't enough. */
  label?: string;
  /** Extra classes for the menu, such as its width. */
  className?: string;
  onOpenChange?: (open: boolean) => void;
  /**
   * As it closes, before focus goes back to its button. Prevent the event
   * for an item that moves focus somewhere else, such as to the part of a
   * page it opens.
   */
  onCloseAutoFocus?: (event: Event) => void;
  children: ReactNode;
}) {
  return (
    <RadixMenu.Root modal={false} onOpenChange={onOpenChange}>
      <RadixMenu.Trigger asChild>{trigger}</RadixMenu.Trigger>
      <RadixMenu.Portal>
        <RadixMenu.Content
          align={align}
          sideOffset={6}
          onCloseAutoFocus={onCloseAutoFocus}
          // Radix names the menu after its trigger; a label replaces that.
          {...(label === undefined ? {} : { "aria-label": label, "aria-labelledby": undefined })}
          className={cx(
            "z-50 min-w-48 rounded-md border border-border bg-surface p-1 text-[13.5px] text-fg shadow-md data-[state=open]:animate-fade-down",
            className,
          )}
        >
          {children}
        </RadixMenu.Content>
      </RadixMenu.Portal>
    </RadixMenu.Root>
  );
}

/** An item's box and highlight, with no cursor: not every item does something. */
const itemBoxStyles = cx(
  "flex gap-2.5 rounded-sm px-2.5 py-1.5 outline-none select-none data-disabled:cursor-not-allowed data-disabled:opacity-50 data-highlighted:bg-surface-2",
  controlMotion,
);

const itemBaseStyles = cx(itemBoxStyles, "cursor-pointer");

const itemStyles = cx(itemBaseStyles, "items-center");

/**
 * One item in a DropdownMenu. Danger is for an item that removes something.
 * With asChild, its one child is the item, such as a Link to a page; the
 * child then carries its own icon.
 */
export function DropdownMenuItem({
  icon: Icon,
  danger,
  disabled,
  asChild,
  onSelect,
  children,
}: {
  icon?: LucideIcon;
  danger?: boolean;
  disabled?: boolean;
  asChild?: boolean;
  onSelect?: () => void;
  children: ReactNode;
}) {
  return (
    <RadixMenu.Item
      disabled={disabled}
      asChild={asChild}
      onSelect={onSelect}
      className={cx(itemStyles, danger ? "text-danger" : "text-fg")}
    >
      {asChild ? (
        children
      ) : (
        <>
          {Icon && <Icon aria-hidden size={15} className={danger ? undefined : "text-fg-3"} />}
          {children}
        </>
      )}
    </RadixMenu.Item>
  );
}

/**
 * An item that opens a page on another site in a new tab, such as the
 * project's documentation. It sends no Referer, and the page it opens can't
 * reach back to Lookout. A description, if given, is a second, quieter line
 * that screen readers announce as the item's description.
 */
export function DropdownMenuExternalLink({
  href,
  icon: Icon,
  description,
  children,
}: {
  href: string;
  icon: LucideIcon;
  description?: string;
  children: ReactNode;
}) {
  const descriptionId = useId();
  return (
    <RadixMenu.Item asChild className={cx(itemBaseStyles, "items-start text-fg")}>
      <a
        href={href}
        target="_blank"
        rel="noreferrer noopener"
        aria-describedby={description === undefined ? undefined : descriptionId}
      >
        <Icon aria-hidden size={15} className="mt-0.5 shrink-0 text-fg-3" />
        <span className="min-w-0">
          {children} <span className="sr-only">(opens in a new tab)</span>
          {description !== undefined && (
            <span id={descriptionId} aria-hidden className="block text-xs text-fg-3">
              {description}
            </span>
          )}
        </span>
        <ExternalLink aria-hidden size={13} className="mt-[3px] ml-auto shrink-0 text-fg-3" />
      </a>
    </RadixMenu.Item>
  );
}

/**
 * A line of information in a menu, such as the running version: a label on
 * the left and its value on the right. It's an item that does nothing, so
 * the arrow keys reach it and a screen reader reads it, "Lookout version
 * 0.4.1"; choosing it leaves the menu open.
 */
export function DropdownMenuText({ label, children }: { label: string; children: ReactNode }) {
  return (
    <RadixMenu.Item
      onSelect={(e) => {
        e.preventDefault();
      }}
      className={cx(itemBoxStyles, "cursor-default items-center justify-between text-xs text-fg-3")}
    >
      {/* The space between them is only for the accessible name: flex
          items ignore it. */}
      <span>{label}</span> <span className="text-fg-2">{children}</span>
    </RadixMenu.Item>
  );
}

/**
 * A choice of one value, such as the theme. Its items are radios, and the
 * chosen one shows a check.
 */
export function DropdownMenuRadioGroup({
  label,
  value,
  onValueChange,
  children,
}: {
  /** The group's accessible name, such as Theme. */
  label: string;
  value: string;
  onValueChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <RadixMenu.RadioGroup aria-label={label} value={value} onValueChange={onValueChange}>
      {children}
    </RadixMenu.RadioGroup>
  );
}

/** One choice in a DropdownMenuRadioGroup. */
export function DropdownMenuRadioItem({
  value,
  icon: Icon,
  children,
}: {
  value: string;
  icon?: LucideIcon;
  children: ReactNode;
}) {
  return (
    <RadixMenu.RadioItem value={value} className={cx(itemStyles, "text-fg")}>
      {Icon && <Icon aria-hidden size={15} className="text-fg-3" />}
      {children}
      <RadixMenu.ItemIndicator className="ml-auto pl-3 text-fg-2">
        <Check aria-hidden size={15} />
      </RadixMenu.ItemIndicator>
    </RadixMenu.RadioItem>
  );
}

/**
 * What an item says at its end, after its name: a value, such as the colour
 * scheme in use ("Tidewater"), or a mark, such as the Default
 * Organization's "Default". Inside an asChild item, put it last.
 */
export function DropdownMenuItemEnd({ children }: { children: ReactNode }) {
  return (
    <span className="ml-auto flex shrink-0 items-center gap-1 pl-3 text-xs text-fg-3">
      {children}
    </span>
  );
}

/** A heading over a group of items, such as the signed-in Account's name. */
export function DropdownMenuLabel({ children }: { children: ReactNode }) {
  return (
    <RadixMenu.Label className="px-2.5 pt-1.5 pb-1 text-xs text-fg-3">{children}</RadixMenu.Label>
  );
}

/** A line between groups of items. */
export function DropdownMenuSeparator() {
  return <RadixMenu.Separator className="-mx-1 my-1 h-px bg-border" />;
}
