import { it } from "vitest";

it("leaves a timer that makes a request after it ends", () => {
  // Inside the 20ms afterAll waits.
  setTimeout(() => {
    void fetch("https://lookout.example/api/v1/from-a-timer").catch(() => undefined);
  }, 12);
});
