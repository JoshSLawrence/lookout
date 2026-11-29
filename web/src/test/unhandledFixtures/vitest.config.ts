import { fileURLToPath } from "node:url";

import { defineConfig } from "vitest/config";

import base from "../../../vite.config";

// Runs only the fixtures here, with the suite's own setup, for
// unhandledRequests.test.ts. They fail on purpose, so the suite's include
// leaves them out.
export default defineConfig({
  ...base,
  root: fileURLToPath(new URL("../../..", import.meta.url)),
  test: {
    ...base.test,
    include: ["src/test/unhandledFixtures/*.fixture.ts"],
  },
});
