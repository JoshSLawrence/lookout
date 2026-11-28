import type { ReactNode } from "react";

import type { PaletteId } from "../../palettes";
import { EvergreenMark } from "./EvergreenMark";
import { TidewaterMark } from "./TidewaterMark";

/**
 * Each colour scheme's mark: what BrandMark draws inside its 32-unit tile,
 * coloured by the scheme's --mark-* tokens. A drawing is everything inside
 * the <svg>, so it's a piece of its own: one file here, and its favicon in
 * web/public, named in palettes.ts.
 */
export type MarkDrawing = (props: { id: string }) => ReactNode;

export const marks: Record<PaletteId, MarkDrawing> = {
  tidewater: TidewaterMark,
  evergreen: EvergreenMark,
};
