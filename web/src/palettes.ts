/**
 * The colour schemes, in the order the picker lists them. In the code a
 * colour scheme is a palette, as "theme" already means System, Light or
 * Dark. The first is the default, whose tokens are index.css's own; each
 * other has a file in palettes/ of the same id, imported by index.css.
 * Each gives the one mark (components/marks/) its own colours, through its
 * --mark-* tokens, and has its own favicon, the mark in its light colours,
 * which index.html names too, for the browser's tab. direction.md §2.5 says
 * how to add one.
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
    description: "Fir green and fog.",
    favicon: "/favicon-evergreen.svg",
  },
  {
    id: "dusk",
    name: "Dusk",
    description: "Violet and indigo, after the sun has gone.",
    favicon: "/favicon-dusk.svg",
  },
  {
    id: "sundown",
    name: "Sundown",
    description: "Warm stone and a low sun.",
    favicon: "/favicon-sundown.svg",
  },
  {
    id: "abyss",
    name: "Abyss",
    description: "Sea foam and fathomless black.",
    favicon: "/favicon-abyss.svg",
  },
] as const satisfies readonly {
  id: string;
  name: string;
  /** One line about it, for the picker. */
  description: string;
  /** The mark in its light colours, in web/public, for the browser's tab. */
  favicon: string;
}[];

export type PaletteId = (typeof palettes)[number]["id"];

export type Palette = (typeof palettes)[number];

export const defaultPalette: PaletteId = "tidewater";
