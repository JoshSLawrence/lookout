import { createContext } from "react";

/**
 * Why what every page here belongs to couldn't be reloaded, such as the
 * Organization, while the page keeps what had loaded: each PageHeader says
 * it under itself, as what's said of the whole page goes under its header
 * (direction.md §3, Page header).
 */
export const PageErrorContext = createContext<Error | null>(null);
