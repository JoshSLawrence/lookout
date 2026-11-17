import type { LucideIcon } from "lucide-react";
import { DropdownMenu as RadixMenu } from "radix-ui";
import type { ReactNode } from "react";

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
  children,
}: {
  /** The button that opens it. */
  trigger: ReactNode;
  align?: "start" | "center" | "end";
  /** The menu's accessible name, when its trigger's text isn't enough. */
  label?: string;
  children: ReactNode;
}) {
  return (
    <RadixMenu.Root modal={false}>
      <RadixMenu.Trigger asChild>{trigger}</RadixMenu.Trigger>
      <RadixMenu.Portal>
        <RadixMenu.Content
          align={align}
          sideOffset={6}
          aria-label={label}
          className="z-50 min-w-48 rounded-md border border-border bg-surface p-1 text-[13.5px] text-fg shadow-md data-[state=open]:animate-fade-down"
        >
          {children}
        </RadixMenu.Content>
      </RadixMenu.Portal>
    </RadixMenu.Root>
  );
}

const itemStyles = cx(
  "flex cursor-pointer items-center gap-2.5 rounded-sm px-2.5 py-1.5 outline-none select-none data-disabled:cursor-not-allowed data-disabled:opacity-50 data-highlighted:bg-surface-2",
  controlMotion,
);

/** One item in a DropdownMenu. Danger is for an item that removes something. */
export function DropdownMenuItem({
  icon: Icon,
  danger,
  disabled,
  onSelect,
  children,
}: {
  icon?: LucideIcon;
  danger?: boolean;
  disabled?: boolean;
  onSelect?: () => void;
  children: ReactNode;
}) {
  return (
    <RadixMenu.Item
      disabled={disabled}
      onSelect={onSelect}
      className={cx(itemStyles, danger ? "text-danger" : "text-fg")}
    >
      {Icon && <Icon aria-hidden size={15} className={danger ? undefined : "text-fg-3"} />}
      {children}
    </RadixMenu.Item>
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
