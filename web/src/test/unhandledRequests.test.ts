import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

import { HttpResponse, http } from "msw";
import { beforeAll, describe, expect, it } from "vitest";

import { server } from "./server";
import { describeUnhandledRequests, takeUnhandledRequests } from "./unhandledRequests";

describe("a request without an MSW handler", () => {
  it("fails, as a network error, rather than going to the network", async () => {
    await expect(fetch("https://lookout.example/api/v1/unanswered")).rejects.toThrow(TypeError);
    // Taken, so that this test's own afterEach passes.
    expect(takeUnhandledRequests()).toHaveLength(1);
  });

  it("isn't recorded once a handler answers it, even with an error", async () => {
    server.use(http.get("*/api/v1/answered", () => HttpResponse.error()));
    await expect(fetch("https://lookout.example/api/v1/answered")).rejects.toThrow(TypeError);
    expect(takeUnhandledRequests()).toEqual([]);
    expect(describeUnhandledRequests([])).toBeUndefined();
  });
});

type Report = {
  testResults: {
    name: string;
    message: string;
    assertionResults: { fullName: string; status: string; failureMessages: string[] }[];
  }[];
};

/** Runs the fixtures in unhandledFixtures in a Vitest of their own, with setup.ts. */
function runFixtures(): Report {
  const web = resolve(import.meta.dirname, "../..");
  const out = mkdtempSync(join(tmpdir(), "lookout-unhandled-"));
  try {
    // Not this run's: the child is a run of its own.
    const env = Object.fromEntries(
      Object.entries(process.env).filter(([key]) => !key.startsWith("VITEST")),
    );
    const run = spawnSync(
      process.execPath,
      [
        join(web, "node_modules/vitest/vitest.mjs"),
        "run",
        "--config",
        "src/test/unhandledFixtures/vitest.config.ts",
        "--reporter=json",
        `--outputFile=${join(out, "report.json")}`,
        "--maxWorkers=2",
        // Leaves the suite's own results, which order its next run, alone.
        "--no-cache",
      ],
      { cwd: web, env, encoding: "utf8", timeout: 60_000 },
    );
    const report = join(out, "report.json");
    if (!existsSync(report)) {
      const tail = (text: string | null) =>
        (text ?? "").trimEnd().split("\n").slice(-30).join("\n");
      throw new Error(
        [
          `The fixtures' Vitest run wrote no report: exit status ${String(run.status)}, ` +
            `signal ${String(run.signal)}${run.error ? `, ${run.error.message}` : ""}. ` +
            "Run it by hand to see why: pnpm vitest run --config src/test/unhandledFixtures/vitest.config.ts",
          `stderr:\n${tail(run.stderr)}`,
          `stdout:\n${tail(run.stdout)}`,
        ].join("\n\n"),
      );
    }
    return JSON.parse(readFileSync(report, "utf8")) as Report;
  } finally {
    rmSync(out, { recursive: true, force: true });
  }
}

// Each fixture breaks the rule once, so the run's failures are setup.ts's.
describe("setup.ts, on a run of tests that make requests without a handler", () => {
  let report: Report;
  beforeAll(() => {
    report = runFixtures();
    // Longer than the run's own timeout, so that its error is the one shown.
  }, 75_000);

  const file = (name: string) => {
    const found = report.testResults.find((f) => f.name.endsWith(`/${name}`));
    if (!found) throw new Error(`no results for ${name}`);
    return found;
  };
  const test = (fileName: string, fullName: string) => {
    const found = file(fileName).assertionResults.find((t) => t.fullName === fullName);
    if (!found) throw new Error(`no test ${fullName} in ${fileName}`);
    return found;
  };

  it("fails a test that leaves a request, naming the method, the URL and the test", () => {
    const failed = test("unanswered.fixture.ts", "unanswered leaves a request it doesn't wait for");
    expect(failed.status).toBe("failed");
    expect(failed.failureMessages.join("\n")).toContain(
      'A request had no MSW handler (#375):\n  • GET https://lookout.example/api/v1/unanswered?from=test, made by "unanswered > leaves a request it doesn\'t wait for"',
    );
    expect(test("unanswered.fixture.ts", "unanswered makes none").status).toBe("passed");
  });

  it("fails the file for a request a timer makes just after its last test", () => {
    const timer = file("lastTestTimer.fixture.ts");
    expect(
      test("lastTestTimer.fixture.ts", "leaves a timer that makes a request after it ends").status,
    ).toBe("passed");
    expect(timer.message).toContain(
      '• GET https://lookout.example/api/v1/from-a-timer, made after "leaves a timer that makes a request after it ends" ended',
    );
  });

  it("fails the file for a request its own afterAll makes", () => {
    expect(file("fileAfterAll.fixture.ts").message).toContain(
      '• GET https://lookout.example/api/v1/from-after-all, made after "makes no request itself" ended',
    );
  });
});
