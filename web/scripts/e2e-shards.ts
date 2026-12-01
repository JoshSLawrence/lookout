// Splits the end-to-end tests into shards, and checks afterwards that the
// shards ran all of them. `mise run test:e2e --shard` and CI's e2e job use
// it (see `main`, below).
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

/** The part of a Playwright JSON report read here. */
export interface Report {
  suites: Suite[];
  errors?: { message?: string }[];
}

interface Suite {
  title: string;
  file: string;
  suites?: Suite[];
  specs: Spec[];
}

interface Spec {
  title: string;
  file: string;
  tests: { projectName: string; status: string; results?: { duration: number }[] }[];
}

/** How long a run took for a file, in seconds, and how many of its tests it ran. */
interface FileTime {
  seconds: number;
  tests: number;
}
type FileTimes = Map<string, FileTime>;

/**
 * How long each file's tests took, in seconds, from the JSON reports of
 * runs, newest first: in each run, every attempt of every test of the file,
 * in every shard it ran in.
 *
 * CI's runners differ: the same tests have taken 1.8 times as long on one
 * as on another, and a shard must finish within its timeout on the slow
 * one. So a file is timed at the larger of:
 *
 * - the most any run took for it with as many tests as the newest run that
 *   ran it had, or fewer, as more tests take at least as long: a file can
 *   vary more than its run, as components.spec.ts took 789 seconds in a run
 *   whose other files were 0.86 times as long as the newest's, and 1,380 in
 *   the newest;
 * - what the newest run that ran it took, brought to the newest's speed by
 *   that run's, then timed at the slowest run's speed, and never faster
 *   than the newest. That's what times a file whose tests changed, or
 *   that only an older run ran, by how slow a runner can be.
 *
 * A run's speed against the newest is the median, over at least
 * minSpeedFiles files both ran with the same number of tests, of how long
 * it took them over how long the newest did; a run with fewer, or whose
 * median isn't more than 0, has none.
 *
 * By runs, not by tests: a long test split into ten short ones is still
 * about as long. A file that lost tests on a fast newest run is still
 * exposed: its runs with as many tests or fewer are that one, and its time
 * rests on that run's other files, which can vary less than it does.
 *
 * Rounded, and at least 1, so a file that was timed never counts as
 * untimed.
 */
export function fileSeconds(runs: Report[][]): Record<string, number> {
  const perRun = runs.map((reports) => {
    const files = new Map<string, FileTime>();
    const visit = (suite: Suite) => {
      for (const spec of suite.specs) {
        for (const test of spec.tests) {
          const ms = (test.results ?? []).reduce((sum, r) => sum + r.duration, 0);
          const file = files.get(spec.file) ?? { seconds: 0, tests: 0 };
          files.set(spec.file, { seconds: file.seconds + ms / 1000, tests: file.tests + 1 });
        }
      }
      for (const s of suite.suites ?? []) visit(s);
    };
    for (const report of reports) for (const suite of report.suites) visit(suite);
    return files;
  });
  const newest = perRun[0] ?? new Map<string, FileTime>();
  const speeds = perRun.map((run, i) => (i === 0 ? 1 : runSpeed(run, newest)));
  const slowest = Math.max(1, ...speeds.filter((s) => s !== undefined));
  const names = [...new Set(perRun.flatMap((m) => [...m.keys()]))].toSorted();
  return Object.fromEntries(
    names.map((name) => {
      const i = perRun.findIndex((m) => m.has(name));
      const own = perRun[i]?.get(name) ?? { seconds: 0, tests: 0 };
      const scaled = (own.seconds / (speeds[i] ?? 1)) * slowest;
      const same = perRun.flatMap((m) => {
        const file = m.get(name);
        return file && file.tests <= own.tests ? [file.seconds] : [];
      });
      const seconds = Math.max(scaled, ...same);
      return [name, Math.max(1, Math.round(seconds))];
    }),
  );
}

/** The fewest files a run's speed may rest on. */
const minSpeedFiles = 5;

/**
 * How long a run took against the newest: the median, over the files both
 * ran with the same number of tests, of the run's time over the newest's.
 * Undefined when they ran fewer than minSpeedFiles the same, or the median
 * isn't more than 0.
 */
function runSpeed(run: FileTimes, newest: FileTimes): number | undefined {
  const ratios = [...run]
    .flatMap(([name, file]) => {
      const base = newest.get(name);
      return base && base.tests === file.tests && base.seconds > 0
        ? [file.seconds / base.seconds]
        : [];
    })
    .toSorted((a, b) => a - b);
  if (ratios.length < minSpeedFiles) return undefined;
  const middle = Math.floor(ratios.length / 2);
  const median =
    ratios.length % 2 === 1
      ? (ratios[middle] ?? 0)
      : ((ratios[middle - 1] ?? 0) + (ratios[middle] ?? 0)) / 2;
  return median > 0 ? median : undefined;
}

/** A test in a report: what identifies it, and how it ended if it ran. */
export interface Test {
  id: string;
  project: string;
  file: string;
  /** "expected" (it passed), "flaky" (on a retry), "unexpected" or "skipped". */
  status: string;
}

/** Every test in a Playwright JSON report, from a run or from --list. */
export function testsIn(report: Report): Test[] {
  const visit = (suite: Suite, titles: string[]): Test[] => [
    ...suite.specs.flatMap((spec) =>
      spec.tests.map((t) => ({
        id: [`[${t.projectName}]`, spec.file, ...titles, spec.title].join(" › "),
        project: t.projectName,
        file: spec.file,
        status: t.status,
      })),
    ),
    ...(suite.suites ?? []).flatMap((s) => visit(s, [...titles, s.title])),
  ];
  // The outermost suites are the files, which every ID already names.
  return report.suites.flatMap((file) => visit(file, []));
}

/** What a test not timed yet counts as, in seconds: about the average. */
const untimedTest = 6;

/**
 * The files each shard runs, balanced by how long each file's tests take, in
 * seconds: the longest file first, each to the shard with the least so far.
 * A file runs whole, so every file is in exactly one shard.
 */
export function planShards(
  tests: Pick<Test, "file">[],
  seconds: Record<string, number>,
  shards: number,
): { files: string[]; seconds: number }[] {
  const counts = new Map<string, number>();
  for (const { file } of tests) counts.set(file, (counts.get(file) ?? 0) + 1);
  const files = [...counts]
    .map(([file, count]) => ({ file, seconds: seconds[file] ?? count * untimedTest }))
    .sort((a, b) => b.seconds - a.seconds || (a.file < b.file ? -1 : 1));
  const plan = Array.from({ length: shards }, () => ({ files: [] as string[], seconds: 0 }));
  for (const f of files) {
    const least = plan.reduce((a, b) => (b.seconds < a.seconds ? b : a));
    least.files.push(f.file);
    least.seconds += f.seconds;
  }
  return plan;
}

/**
 * The arguments that make `playwright test` run the shard: its projects, and
 * a regular expression for each of its files.
 */
export function shardArguments(tests: Pick<Test, "file" | "project">[], files: string[]) {
  const projects = new Set(tests.filter((t) => files.includes(t.file)).map((t) => t.project));
  return [
    ...[...projects].map((p) => `--project=${p}`),
    ...files.toSorted().map((f) => `/${f.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`),
  ];
}

/** What one shard wrote: the tests of the whole suite, and the ones it ran. */
export interface ShardResults {
  name: string;
  listed: Test[];
  ran: Test[];
  errors: string[];
}

/**
 * What's wrong with a suite's shards taken together: a test that's listed
 * must have run in exactly one shard, and passed there. Empty when nothing
 * is.
 */
export function checkShards(shards: ShardResults[]): string[] {
  const [first] = shards;
  if (!first) return ["there are no shards to check"];
  const problems: string[] = [];
  const listed = first.listed.map((t) => t.id);
  if (listed.length === 0) problems.push(`${first.name} listed no tests`);
  if (new Set(listed).size !== listed.length) {
    problems.push(`${first.name} listed a test twice, so its results can't be told apart`);
  }
  const key = listed.toSorted().join("\n");
  for (const shard of shards) {
    const own = shard.listed.map((t) => t.id).toSorted();
    if (own.join("\n") !== key) {
      problems.push(`${shard.name} listed other tests than ${first.name} did`);
    }
    problems.push(...shard.errors.map((e) => `${shard.name}: ${e}`));
  }

  const ranIn = new Map<string, string[]>();
  for (const shard of shards) {
    for (const t of shard.ran) {
      ranIn.set(t.id, [...(ranIn.get(t.id) ?? []), shard.name]);
      if (t.status !== "expected" && t.status !== "flaky") {
        problems.push(`${t.status} in ${shard.name}: ${t.id}`);
      }
    }
  }
  for (const id of listed) if (!ranIn.has(id)) problems.push(`ran in no shard: ${id}`);
  const known = new Set(listed);
  for (const [id, names] of ranIn) {
    if (!known.has(id)) problems.push(`ran in ${names.join(", ")}, but isn't listed: ${id}`);
    if (names.length > 1) problems.push(`ran in ${names.join(" and ")}: ${id}`);
  }
  return problems;
}

function readReport(file: string): Report {
  return JSON.parse(readFileSync(file, "utf8")) as Report;
}

/** Reads what `mise run test:e2e --results DIR` or `test:emails` wrote into dir. */
function readResults(dir: string): ShardResults {
  const missing = ["list.json", "run.json"].filter((f) => !existsSync(join(dir, f)));
  if (missing.length > 0) {
    return { name: dir, listed: [], ran: [], errors: [`wrote no ${missing.join(" or ")}`] };
  }
  const run = readReport(join(dir, "run.json"));
  return {
    name: dir,
    listed: testsIn(readReport(join(dir, "list.json"))),
    ran: testsIn(run),
    errors: (run.errors ?? []).map((e) => e.message ?? "Playwright reported an error"),
  };
}

const usage = `Usage:
  node scripts/e2e-shards.ts plan K/N LIST   Print the 'playwright test' arguments that run shard K
                                             of N of the tests in LIST, a --list JSON report, one a line
  node scripts/e2e-shards.ts check DIR...    Check that the shards whose results are in DIR..., each with a
                                             list.json and a run.json, ran every test once and passed
  node scripts/e2e-shards.ts seconds RUN...  Print e2e/shard-seconds.json timed again from runs, newest first,
                                             each RUN a directory of a run's results, one subdirectory with a
                                             run.json a shard; files no run ran keep the seconds they had, and
                                             files that aren't in e2e/ are left out`;

const secondsFile = join(import.meta.dirname, "../e2e/shard-seconds.json");

function main(argv: string[]): number {
  const [command, ...args] = argv;
  if (command === "plan" && args.length === 2) {
    const [shard = "", list = ""] = args;
    const [, k = "", n = ""] = /^([1-9]\d*)\/([1-9]\d*)$/.exec(shard) ?? [];
    if (k === "" || Number(k) > Number(n)) {
      console.error(`'${shard}' isn't a shard. Give one as K/N, from 1/N to N/N, such as 2/4.`);
      return 2;
    }
    const tests = testsIn(readReport(list));
    const seconds = JSON.parse(readFileSync(secondsFile, "utf8")) as Record<string, number>;
    const plan = planShards(tests, seconds, Number(n));
    const own = plan[Number(k) - 1];
    if (!own || own.files.length === 0) {
      console.error(`Shard ${shard} has no tests: there are fewer spec files than shards.`);
      return 2;
    }
    for (const [i, s] of plan.entries()) {
      console.error(
        `shard ${String(i + 1)}/${n}: ${String(s.files.length)} files, about ${String(Math.round(s.seconds))} s of tests`,
      );
    }
    console.log(shardArguments(tests, own.files).join("\n"));
    return 0;
  }
  if (command === "check" && args.length > 0) {
    const shards = args.map(readResults);
    const problems = checkShards(shards);
    const ran = shards.flatMap((s) => s.ran);
    for (const t of ran) if (t.status === "flaky") console.log(`::warning::Flaky: ${t.id}`);
    console.log(
      `${String(shards[0]?.listed.length ?? 0)} tests listed; ${String(ran.length)} ran in ${String(shards.length)} shard(s): ` +
        shards.map((s) => `${s.name} ${String(s.ran.length)}`).join(", "),
    );
    for (const p of problems) console.log(`::error::${p}`);
    if (problems.length === 0) return 0;
    console.error(
      "The shards together didn't run every test once and pass it: see the problems above.",
    );
    return 1;
  }
  if (command === "seconds" && args.length > 0) {
    const runs = args.map((dir) =>
      readdirSync(dir)
        .filter((shard) => existsSync(join(dir, shard, "run.json")))
        .map((shard) => readReport(join(dir, shard, "run.json"))),
    );
    const empty = args.filter((_, i) => runs[i]?.length === 0);
    if (empty.length > 0) {
      console.error(
        `No shard's run.json in ${empty.join(", ")}: give each run's directory of results.`,
      );
      return 2;
    }
    const merged: Record<string, number> = {
      ...(JSON.parse(readFileSync(secondsFile, "utf8")) as Record<string, number>),
      ...fileSeconds(runs),
    };
    // Only the specs there are: a run of another branch may have had more.
    const e2e = join(import.meta.dirname, "../e2e");
    const sorted = Object.fromEntries(
      Object.keys(merged)
        .filter((f) => existsSync(join(e2e, f)))
        .toSorted()
        .map((f) => [f, merged[f]]),
    );
    console.log(JSON.stringify(sorted, null, 2));
    return 0;
  }
  console.error(usage);
  return 2;
}

if (import.meta.main) {
  process.exitCode = main(process.argv.slice(2));
}
