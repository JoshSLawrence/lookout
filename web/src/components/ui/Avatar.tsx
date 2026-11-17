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
  md: "size-[30px] text-xs",
  sm: "size-[26px] text-[11px]",
} as const;

/**
 * A person's initials in a circle. It's decoration: their name is always
 * beside it, so a screen reader skips it.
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
      className={cx(
        "grid shrink-0 place-items-center rounded-full bg-info-soft font-semibold text-info-soft-fg",
        sizes[size],
        className,
      )}
    >
      {initials(name)}
    </span>
  );
}
