import { cx } from "./styles";

/** What a screen reader hears after the name of a setting that isn't saved. */
export const notSaved = " not saved";

/**
 * The mark on a setting that differs from what's saved (direction.md §3,
 * Saving settings): a 6px dot in the text colour, before its label, and
 * "not saved" after the label for a screen reader. Put it inside the label,
 * so the setting's name ends "not saved". Nothing while it's saved.
 */
export function ChangedMark({
  changed,
  className,
}: {
  changed: boolean | undefined;
  className?: string;
}) {
  if (changed !== true) return null;
  return (
    <span
      aria-hidden
      data-changed=""
      className={cx(
        "mr-1.5 mb-px inline-block size-1.5 shrink-0 rounded-full bg-fg align-middle",
        className,
      )}
    />
  );
}

/** "not saved", for a screen reader only, at the end of a changed setting's label. */
export function NotSavedText({ changed }: { changed: boolean | undefined }) {
  if (changed !== true) return null;
  // The space outside the hidden text, so every browser and test library
  // names it "Lifetime not saved", with one space.
  return (
    <>
      {" "}
      <span className="sr-only">not saved</span>
    </>
  );
}
