/**
 * The colour schemes, in the order the picker lists them. In the code a
 * colour scheme is a palette, as "theme" already means System, Light or
 * Dark. The first is the default, whose tokens are index.css's own; each
 * other has a file in palettes/ of the same id, imported by index.css.
 * direction.md §2.5 says how to add one.
 */
export const palettes = [
  {
    id: "tidewater",
    name: "Tidewater",
    description: "Fog greys and a cold-sea blue.",
  },
  {
    id: "evergreen",
    name: "Evergreen",
    description: "Fir green and fog. Success is lake teal.",
  },
] as const satisfies readonly {
  id: string;
  name: string;
  /** One line about it, for the picker. */
  description: string;
}[];

export type PaletteId = (typeof palettes)[number]["id"];

export type Palette = (typeof palettes)[number];

export const defaultPalette: PaletteId = "tidewater";
