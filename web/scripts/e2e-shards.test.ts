import { describe, expect, it } from "vitest";

import { checkShards, planShards, shardArguments, testsIn, type Report } from "./e2e-shards";

/** A test as a report has it, in the file a.spec.ts of the chromium project. */
function ran(title: string, status = "expected") {
  return {
    id: `[chromium] › a.spec.ts › ${title}`,
    project: "chromium",
    file: "a.spec.ts",
    status,
  };
}

/** A shard that listed the tests titled listed, and ran those in tests. */
function shard(name: string, listed: string[], tests: ReturnType<typeof ran>[]) {
  return { name, listed: listed.map((t) => ran(t, "skipped")), ran: tests, errors: [] as string[] };
}

describe("testsIn", () => {
  it("names each test by its project, file and titles", () => {
    const report: Report = {
      suites: [
        {
          title: "a.spec.ts",
          file: "a.spec.ts",
          specs: [
            {
              title: "one",
              file: "a.spec.ts",
              tests: [
                { projectName: "chromium", status: "expected" },
                { projectName: "visual", status: "skipped" },
              ],
            },
          ],
          suites: [
            {
              title: "in the dark theme",
              file: "a.spec.ts",
              specs: [
                {
                  title: "two",
                  file: "a.spec.ts",
                  tests: [{ projectName: "chromium", status: "flaky" }],
                },
              ],
            },
          ],
        },
      ],
    };
    expect(testsIn(report).map((t) => [t.id, t.status])).toEqual([
      ["[chromium] › a.spec.ts › one", "expected"],
      ["[visual] › a.spec.ts › one", "skipped"],
      ["[chromium] › a.spec.ts › in the dark theme › two", "flaky"],
    ]);
  });
});

describe("planShards", () => {
  const tests = ["a", "a", "b", "c", "d", "new", "new"].map((f) => ({ file: `${f}.spec.ts` }));
  const seconds = { "a.spec.ts": 50, "b.spec.ts": 30, "c.spec.ts": 20, "d.spec.ts": 5 };

  it("puts every file in exactly one shard, whatever the number of shards", () => {
    for (const n of [1, 2, 3, 4, 9]) {
      const files = planShards(tests, seconds, n).flatMap((s) => s.files);
      expect(files.toSorted()).toEqual([
        "a.spec.ts",
        "b.spec.ts",
        "c.spec.ts",
        "d.spec.ts",
        "new.spec.ts",
      ]);
    }
  });

  it("balances the shards by time, counting a file not timed yet by its tests", () => {
    expect(planShards(tests, seconds, 2)).toEqual([
      { files: ["a.spec.ts", "new.spec.ts"], seconds: 62 },
      { files: ["b.spec.ts", "c.spec.ts", "d.spec.ts"], seconds: 55 },
    ]);
  });
});

describe("shardArguments", () => {
  it("names the projects that have tests in the files, and matches just the files", () => {
    const args = shardArguments(
      [
        { file: "a.spec.ts", project: "chromium" },
        { file: "a.spec.ts", project: "visual" },
        { file: "b.spec.ts", project: "components" },
      ],
      ["a.spec.ts"],
    );
    expect(args).toEqual(["--project=chromium", "--project=visual", "/a\\.spec\\.ts$"]);
    const pattern = new RegExp(args.at(-1) ?? "");
    expect(pattern.test("/repo/web/e2e/a.spec.ts")).toBe(true);
    expect(pattern.test("/repo/web/e2e/extra-a.spec.ts")).toBe(false);
  });
});

describe("checkShards", () => {
  const all = ["one", "two", "three"];
  const good = () => [
    shard("1", all, [ran("one"), ran("two", "flaky")]),
    shard("2", all, [ran("three")]),
  ];

  it("passes when the shards ran every test once", () => {
    expect(checkShards(good())).toEqual([]);
  });

  it("fails when no shard, or no test, is there", () => {
    expect(checkShards([])).toEqual(["there are no shards to check"]);
    expect(checkShards([shard("1", [], [])])).toEqual(["1 listed no tests"]);
  });

  it("fails when a shard is missing", () => {
    expect(checkShards(good().slice(0, 1))).toEqual([
      "ran in no shard: [chromium] › a.spec.ts › three",
    ]);
  });

  it("fails when a test was skipped, failed or ran twice", () => {
    expect(checkShards([shard("1", ["one"], [ran("one", "skipped")])])).toEqual([
      "skipped in 1: [chromium] › a.spec.ts › one",
    ]);
    expect(checkShards([shard("1", ["one"], [ran("one", "unexpected")])])).toEqual([
      "unexpected in 1: [chromium] › a.spec.ts › one",
    ]);
    const twice = [shard("1", ["one"], [ran("one")]), shard("2", ["one"], [ran("one")])];
    expect(checkShards(twice)).toEqual(["ran in 1 and 2: [chromium] › a.spec.ts › one"]);
  });

  it("fails when the shards listed different tests, or one ran a test not listed", () => {
    const [first, second] = good();
    if (!first || !second) throw new Error("two shards");
    second.listed.pop();
    expect(checkShards([first, second])).toContain("2 listed other tests than 1 did");
    expect(checkShards([shard("1", ["one"], [ran("one"), ran("two")])])).toEqual([
      "ran in 1, but isn't listed: [chromium] › a.spec.ts › two",
    ]);
  });

  it("fails when a shard listed a test twice", () => {
    expect(checkShards([shard("1", ["one", "one"], [ran("one")])])).toEqual([
      "1 listed a test twice, so its results can't be told apart",
    ]);
  });

  it("fails on an error outside a test, or a report that's missing", () => {
    const [first, second] = good();
    if (!first || !second) throw new Error("two shards");
    expect(checkShards([first, { ...second, errors: ["wrote no run.json"] }])).toEqual([
      "2: wrote no run.json",
    ]);
  });
});
