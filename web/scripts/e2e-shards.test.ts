import { describe, expect, it } from "vitest";

import {
  checkShards,
  fileSeconds,
  planShards,
  shardArguments,
  testsIn,
  type Report,
} from "./e2e-shards";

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

  it("with four shards planned from the tests, passes when each ran its own, and names a missing shard's tests", () => {
    // Eight files of one to three tests, timed unevenly, in CI's four shards.
    const files = { a: 3, b: 1, c: 2, d: 1, e: 2, f: 1, g: 3, h: 1 };
    const tests = Object.entries(files).flatMap(([f, n]) =>
      Array.from({ length: n }, (_, i) => ({
        id: `[chromium] › ${f}.spec.ts › ${String(i)}`,
        project: "chromium",
        file: `${f}.spec.ts`,
        status: "expected",
      })),
    );
    const seconds = { "a.spec.ts": 90, "b.spec.ts": 40, "c.spec.ts": 35, "g.spec.ts": 30 };
    const plan = planShards(tests, seconds, 4);
    expect(plan).toHaveLength(4);
    const listed = tests.map((t) => ({ ...t, status: "skipped" }));
    const shards = plan.map((p, i) => ({
      name: `e2e-results-${String(i + 1)}`,
      listed,
      ran: tests.filter((t) => p.files.includes(t.file)),
      errors: [] as string[],
    }));
    expect(shards.every((sh) => sh.ran.length > 0)).toBe(true);
    expect(checkShards(shards)).toEqual([]);
    for (const [i, missing] of shards.entries()) {
      const rest = shards.filter((_, j) => j !== i);
      expect(checkShards(rest).toSorted()).toEqual(
        missing.ran.map((t) => `ran in no shard: ${t.id}`).toSorted(),
      );
    }
    const [first, second] = shards;
    if (!first || !second) throw new Error("four shards");
    const again = { ...second, ran: [...second.ran, ...first.ran] };
    expect(checkShards([first, again, ...shards.slice(2)])).toEqual(
      first.ran.map((t) => `ran in e2e-results-1 and e2e-results-2: ${t.id}`),
    );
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

/** A report of one shard: each file's tests, with how long each attempt took, in ms. */
function timed(files: Record<string, number[][]>): Report {
  return {
    suites: Object.entries(files).map(([file, tests]) => ({
      title: file,
      file,
      specs: tests.map((attempts, i) => ({
        title: `test ${String(i)}`,
        file,
        tests: [
          {
            projectName: "chromium",
            status: "expected",
            results: attempts.map((duration) => ({ duration })),
          },
        ],
      })),
    })),
  };
}

describe("fileSeconds", () => {
  it("adds up each file's tests, and every attempt of a test that was retried", () => {
    const run = [timed({ "a.spec.ts": [[2000], [3000, 1000]], "b.spec.ts": [[500]] })];
    expect(fileSeconds([run])).toEqual({ "a.spec.ts": 6, "b.spec.ts": 1 });
  });

  it("adds up a file over the shards of a run", () => {
    const run = [timed({ "a.spec.ts": [[2000]] }), timed({ "a.spec.ts": [[4000]] })];
    expect(fileSeconds([run])).toEqual({ "a.spec.ts": 6 });
  });

  it("times each file as the newest run, at the slowest run's speed", () => {
    // Newest first. The second run took twice as long on a.spec.ts, the
    // only file both ran, so b.spec.ts, which only the newest ran, is timed
    // at twice its 3s too. The third took 1.2 times as long.
    const one = [timed({ "a.spec.ts": [[10_000]], "b.spec.ts": [[3000]] })];
    const two = [timed({ "a.spec.ts": [[20_000]] })];
    const three = [timed({ "a.spec.ts": [[12_000]] })];
    expect(fileSeconds([one, two, three])).toEqual({ "a.spec.ts": 20, "b.spec.ts": 6 });
  });

  it("never times a file under the newest run's time, when it's the slowest", () => {
    const newest = [timed({ "a.spec.ts": [[20_000]], "b.spec.ts": [[4000]] })];
    const fast = [timed({ "a.spec.ts": [[10_000]], "b.spec.ts": [[2000]] })];
    expect(fileSeconds([newest, fast])).toEqual({ "a.spec.ts": 20, "b.spec.ts": 4 });
  });

  it("times a long test split into ten short ones at about the newest's, not ten times the old one", () => {
    // key-vaults.spec.ts's one test of 126s becomes ten of 13s. b.spec.ts,
    // the same in both, says how fast each runner was.
    const split = { "k.spec.ts": Array.from({ length: 10 }, () => [13_000]) };
    const before = [timed({ "k.spec.ts": [[126_000]], "b.spec.ts": [[10_000]] })];
    const sameSpeed = [timed({ ...split, "b.spec.ts": [[10_000]] })];
    expect(fileSeconds([sameSpeed, before])).toEqual({ "k.spec.ts": 130, "b.spec.ts": 10 });
    // And the run before was 1.8 times as slow: 234s, still not 1,260.
    const fast = [timed({ ...split, "b.spec.ts": [[5000]] })];
    const slow = [timed({ "k.spec.ts": [[126_000]], "b.spec.ts": [[9000]] })];
    expect(fileSeconds([fast, slow])).toEqual({ "k.spec.ts": 234, "b.spec.ts": 9 });
  });

  it("times a file that gained tests on a fast newest run by a slow older run's speed", () => {
    // As components.spec.ts: only the newest run has its 158 tests, on a
    // fast runner, 790s; an older one had 154, on a runner 1.8 times as
    // slow by the files both ran the same: b, c and d.spec.ts.
    const same = (b: number, c: number, d: number) => ({
      "b.spec.ts": [[b]],
      "c.spec.ts": [[c]],
      "d.spec.ts": [[d]],
    });
    const newest = [
      timed({
        "a.spec.ts": Array.from({ length: 158 }, () => [5000]),
        ...same(10_000, 20_000, 40_000),
      }),
    ];
    const older = [
      timed({
        "a.spec.ts": Array.from({ length: 154 }, () => [9000]),
        ...same(18_000, 36_000, 72_000),
      }),
    ];
    expect(fileSeconds([newest, older])).toMatchObject({ "a.spec.ts": 1422, "b.spec.ts": 18 });
  });

  it("takes a run's speed as the median of its files', so one odd file doesn't set it", () => {
    // The older run took 1.5, 2 and 6 times as long: its speed is 2.
    const newest = [
      timed({ "a.spec.ts": [[10_000]], "b.spec.ts": [[10_000]], "c.spec.ts": [[10_000]] }),
    ];
    const older = [
      timed({ "a.spec.ts": [[15_000]], "b.spec.ts": [[20_000]], "c.spec.ts": [[60_000]] }),
    ];
    expect(fileSeconds([newest, older])).toEqual({
      "a.spec.ts": 20,
      "b.spec.ts": 20,
      "c.spec.ts": 20,
    });
  });

  it("times a file the newest run didn't run from the newest that did, at that run's speed", () => {
    // The second run, twice as slow by a.spec.ts, is the newest with
    // z.spec.ts, at 40s: 20s at the newest's speed, and 40s at the slowest.
    // The third run's z.spec.ts, older, doesn't count.
    const newest = [timed({ "a.spec.ts": [[10_000]] })];
    const second = [timed({ "a.spec.ts": [[20_000]], "z.spec.ts": [[40_000]] })];
    const third = [timed({ "a.spec.ts": [[10_000]], "z.spec.ts": [[90_000]] })];
    expect(fileSeconds([newest, second, third])).toEqual({ "a.spec.ts": 20, "z.spec.ts": 40 });
  });

  it("leaves out of the speed a run that ran no file the same as the newest", () => {
    const newest = [timed({ "a.spec.ts": [[10_000], [10_000]] })];
    const other = [timed({ "a.spec.ts": [[90_000]] })];
    expect(fileSeconds([newest, other])).toEqual({ "a.spec.ts": 20 });
  });

  it("counts every attempt of a retried test", () => {
    // The older run's one test took two attempts, 30s in all, against the
    // newest's 10s: it was three times as slow.
    const newest = [timed({ "a.spec.ts": [[10_000]], "b.spec.ts": [[2000]] })];
    const older = [timed({ "a.spec.ts": [[20_000, 10_000]], "b.spec.ts": [[6000]] })];
    expect(fileSeconds([newest, older])).toEqual({ "a.spec.ts": 30, "b.spec.ts": 6 });
  });

  it("counts a file that took no time at all as 1, so it's timed", () => {
    expect(fileSeconds([[timed({ "a.spec.ts": [[100]] })]])).toEqual({ "a.spec.ts": 1 });
  });

  it("finds tests in nested suites", () => {
    const [inner] = timed({ "a.spec.ts": [[7000]] }).suites;
    if (!inner) throw new Error("no suite");
    const report: Report = {
      suites: [
        {
          title: "a.spec.ts",
          file: "a.spec.ts",
          specs: [],
          suites: [{ ...inner, title: "a group" }],
        },
      ],
    };
    expect(fileSeconds([[report]])).toEqual({ "a.spec.ts": 7 });
  });
});
