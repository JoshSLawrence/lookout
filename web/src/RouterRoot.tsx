import { Outlet } from "@tanstack/react-router";

import { useScrollMemory } from "./scrollMemory";

/** The root route's component: every page, and what returns the window to where it was. */
export function RouterRoot() {
  useScrollMemory();
  return <Outlet />;
}
