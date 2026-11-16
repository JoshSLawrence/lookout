import { setupServer } from "msw/node";

/** Intercepts every request in tests. Add handlers per test with server.use. */
export const server = setupServer();
