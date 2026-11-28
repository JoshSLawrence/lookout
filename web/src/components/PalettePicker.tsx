import { useId } from "react";

import { usePalette } from "../palette";
import { defaultPalette, palettes, type PaletteId } from "../palettes";
import { BrandMark } from "./BrandMark";
import { Pill, Radio, buttonStyles, cx } from "./ui";

// The preview's swatches, each a token of the palette it previews.
const swatches = ["bg-bg", "bg-surface-2", "bg-accent", "bg-accent-soft", "bg-success-soft-fg"];

/**
 * A palette's mark and a few of its colours, drawn from its own tokens in
 * the current theme: data-palette makes them its. It's decorative, as the
 * row's name and line say what it is.
 */
function PalettePreview({ id }: { id: PaletteId }) {
  return (
    <span
      aria-hidden
      data-palette={id}
      className="flex items-center gap-2 rounded-[8px] border border-border bg-bg px-2 py-[7px]"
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
 * The colour scheme for this browser: a Radio row for each palette, as the
 * binding dialogs' VaultPicker has, with its name, one line about it, and a
 * preview of its mark in its own colours. A choice takes effect, and is
 * stored, when it's chosen: the page changing colour says so. The arrow
 * keys move through the rows and choose, as radios do.
 */
export function PalettePicker({ label = "Colour scheme" }: { label?: string }) {
  const { palette, setPalette } = usePalette();
  const id = useId();
  return (
    <div role="radiogroup" aria-label={label} className="flex flex-col gap-2">
      {palettes.map((p) => (
        <Radio
          key={p.id}
          // --fg-3 has too little contrast on the chosen row's --accent-soft.
          className="rounded-md border border-border-strong bg-surface px-3 py-2.5 has-checked:border-accent has-checked:bg-accent-soft has-checked:[&_p]:text-fg-2"
          name={id}
          value={p.id}
          label={
            <span className="flex flex-wrap items-center gap-1.5">
              <span className="font-semibold">{p.name}</span>{" "}
              {p.id === defaultPalette && <Pill tone="outline">Default</Pill>}
            </span>
          }
          help={p.description}
          aside={<PalettePreview id={p.id} />}
          checked={palette === p.id}
          onChange={() => {
            setPalette(p.id);
          }}
        />
      ))}
    </div>
  );
}
