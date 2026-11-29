import { cx } from "./styles";

/** The first letter of each of the first two words, such as AO for Avery Operator. */
function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((word) => word[0]?.toUpperCase() ?? "")
    .join("");
}

const sizes = {
  // The Account page's header.
  lg: "size-16 text-[22px]",
  // The sidebar's account block, and lists of people.
  md: "size-[30px] text-xs",
  sm: "size-[26px] text-[11px]",
} as const;

/**
 * A person's initials in a circle. It's decoration: their name is always
 * beside it, so a screen reader skips it. Their Entra profile photo (#341)
 * is to take the initials' place here, with the initials as its fallback.
 */
export function Avatar({
  name,
  size = "md",
  className,
}: {
  name: string;
  size?: keyof typeof sizes;
  className?: string;
}) {
  return (
    <span
      aria-hidden
      // The initials are drawn by CSS, so they aren't text that the name of
      // a link or button around it, such as the sidebar's account block,
      // must contain.
      data-initials={initials(name)}
      className={cx(
        "grid shrink-0 place-items-center rounded-full bg-info-soft font-semibold text-info-soft-fg before:content-[attr(data-initials)]",
        sizes[size],
        className,
      )}
    />
  );
}
