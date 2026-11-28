import { useId } from "react";

import { usePalette } from "../palette";
import { defaultPalette, palettes, type PaletteId } from "../palettes";
import { BrandMark } from "./BrandMark";
import { Pill, buttonStyles, cx } from "./ui";

// The preview's swatches, each a token of the palette it previews.
const swatches = ["bg-bg", "bg-surface-2", "bg-accent", "bg-accent-soft", "bg-success-soft-fg"];

/**
 * A palette's mark and a few of its colours, drawn from its own tokens in
 * the current theme: data-palette makes them its. It's decorative, as the row's name
 * and line say what it is.
 */
function PalettePreview({ id }: { id: PaletteId }) {
  return (
    <span
      aria-hidden
      data-palette={id}
      className="col-start-2 flex items-center gap-2 justify-self-start rounded-[8px] border border-border bg-bg px-2 py-[7px] @md:col-start-3 @md:row-start-1"
    >
      <BrandMark palette={id} size={32} radius={8} />
      <span className="flex flex-col gap-1.5">
        <span className="flex gap-1">
          {swatches.map((swatch) => (
            <span
              key={swatch}
              className={cx(
                "h-2.5 w-[22px] rounded-[3px] shadow-[inset_0_0_0_1px_var(--border-strong)]",
                swatch,
              )}
            />
          ))}
        </span>
        <span className="flex items-center gap-1.5">
          <span className={buttonStyles("primary", "xs")}>Claim</span>
          <Pill tone="success" dot>
            Active
          </Pill>
        </span>
      </span>
    </span>
  );
}

/**
 * The colour scheme for this browser: a radio row for each palette, with
 * its name, one line about it, and a preview of its mark in its own colours. A choice
 * takes effect, and is stored, when it's chosen: the page changing colour
 * says so. The arrow keys move through the rows and choose, as radios do.
 */
export function PalettePicker({ label = "Colour scheme" }: { label?: string }) {
  const { palette, setPalette } = usePalette();
  const id = useId();
  return (
    <div role="radiogroup" aria-label={label} className="@container flex flex-col gap-2">
      {palettes.map((p) => {
        const nameId = `${id}-${p.id}`;
        return (
          <label
            key={p.id}
            className="grid cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-2 rounded-md border border-border-strong bg-surface px-3 py-2.5 has-checked:border-accent has-checked:bg-accent-soft @md:grid-cols-[auto_minmax(0,1fr)_auto]"
          >
            <input
              type="radio"
              name={id}
              value={p.id}
              checked={palette === p.id}
              onChange={() => {
                setPalette(p.id);
              }}
              aria-labelledby={nameId}
              aria-describedby={`${nameId}-description`}
              className="size-4 cursor-pointer accent-accent"
            />
            <span className="min-w-0">
              <span id={nameId} className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13.5px] font-semibold text-fg">{p.name}</span>{" "}
                {p.id === defaultPalette && <Pill tone="outline">Default</Pill>}
              </span>
              <span id={`${nameId}-description`} className="mt-px block text-xs text-fg-2">
                {p.description}
              </span>
            </span>
            <PalettePreview id={p.id} />
          </label>
        );
      })}
    </div>
  );
}
