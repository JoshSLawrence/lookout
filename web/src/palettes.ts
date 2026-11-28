/**
 * The colour schemes, in the order the picker lists them. In the code a
 * colour scheme is a palette, as "theme" already means System, Light or
 * Dark. The first is the default, whose tokens are index.css's own; each
 * other has a file in palettes/ of the same id, imported by index.css.
 * Each has its own mark: components/marks/ draws it in the page, and its
 * favicon, which index.html names too, in the browser's tab. direction.md
 * §2.5 says how to add one.
 */
export const palettes = [
  {
    id: "tidewater",
    name: "Tidewater",
    description: "Fog greys and a cold-sea blue.",
    favicon: "/favicon.svg",
  },
  {
    id: "evergreen",
    name: "Evergreen",
    description: "Fir green and fog. Success is lake teal.",
    favicon: "/favicon-evergreen.svg",
  },
] as const satisfies readonly {
  id: string;
  name: string;
  /** One line about it, for the picker. */
  description: string;
  /** Its mark, in web/public, for the browser's tab; marks/ has it for the page. */
  favicon: string;
}[];

export type PaletteId = (typeof palettes)[number]["id"];

export type Palette = (typeof palettes)[number];

export const defaultPalette: PaletteId = "tidewater";
