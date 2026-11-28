import { usePalette } from "../palette";
import { palettes } from "../palettes";
import { themeChoices, useTheme, type ThemeChoice } from "../theme";

const labels: Record<ThemeChoice, string> = { system: "System", light: "Light", dark: "Dark" };

/** A row of pressed-or-not buttons, one of them pressed: a segmented switch. */
function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: readonly { value: T; label: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div role="group" aria-label={label} className="inline-flex rounded-pill bg-surface-3 p-0.5">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          onClick={() => {
            onChange(o.value);
          }}
          className="rounded-pill px-2.5 py-0.5 text-xs font-medium whitespace-nowrap text-fg-2 transition-colors duration-[120ms] ease-out hover:text-fg aria-pressed:bg-surface aria-pressed:text-fg aria-pressed:shadow-sm"
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** A three-way switch between the System, Light and Dark themes. */
export function ThemeToggle() {
  const { choice, setChoice } = useTheme();
  return (
    <Segmented
      label="Theme"
      options={themeChoices.map((c) => ({ value: c, label: labels[c] }))}
      value={choice}
      onChange={setChoice}
    />
  );
}

/**
 * A switch between the colour schemes, for pages outside the shell, such as
 * the component gallery. The Account page has the picker, which shows each.
 */
export function PaletteToggle() {
  const { palette, setPalette } = usePalette();
  return (
    <Segmented
      label="Colour scheme"
      options={palettes.map((p) => ({ value: p.id, label: p.name }))}
      value={palette}
      onChange={setPalette}
    />
  );
}
