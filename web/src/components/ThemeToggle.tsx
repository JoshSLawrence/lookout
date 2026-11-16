import { themeChoices, useTheme, type ThemeChoice } from "../theme";

const labels: Record<ThemeChoice, string> = { system: "System", light: "Light", dark: "Dark" };

/** A three-way switch between the System, Light and Dark themes. */
export function ThemeToggle() {
  const { choice, setChoice } = useTheme();
  return (
    <div role="group" aria-label="Theme" className="inline-flex rounded-pill bg-surface-3 p-0.5">
      {themeChoices.map((c) => (
        <button
          key={c}
          type="button"
          aria-pressed={choice === c}
          onClick={() => {
            setChoice(c);
          }}
          className="rounded-pill px-2.5 py-0.5 text-xs font-medium whitespace-nowrap text-fg-2 transition-colors duration-[120ms] ease-out hover:text-fg aria-pressed:bg-surface aria-pressed:text-fg aria-pressed:shadow-sm"
        >
          {labels[c]}
        </button>
      ))}
    </div>
  );
}
