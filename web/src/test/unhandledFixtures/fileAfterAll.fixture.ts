import { afterAll, it } from "vitest";

afterAll(async () => {
  await fetch("https://lookout.example/api/v1/from-after-all").catch(() => undefined);
});

it("makes no request itself", () => undefined);
