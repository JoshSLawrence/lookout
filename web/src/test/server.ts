import { setupServer } from "msw/node";

import { appShellDefaults } from "./handlers";

/**
 * Intercepts every request in tests. Add handlers per test with server.use;
 * they take precedence over appShellDefaults, which resetHandlers keeps.
 */
export const server = setupServer(...appShellDefaults);
