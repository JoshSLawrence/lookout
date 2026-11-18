// Prints the third-party notices for the web app's production dependencies,
// the code the build bundles: each package's name, version, licence and
// homepage, then its licence and NOTICE files verbatim. A package that
// ships no licence file is listed with its author and any copyright lines
// its README carries. Fails if a package's licence is unknown. The web
// image's build runs it, so the notices can't drift from the bundle; `mise
// run notices` runs it too.
//
// Usage: node scripts/third-party-notices.ts > THIRD_PARTY_NOTICES

import { execFileSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

interface LicensedPackage {
  name: string;
  versions: string[];
  paths: string[];
  license: string;
  author?: string;
  homepage?: string;
}

// The files that carry a licence or its notices, such as LICENSE,
// LICENSE.md, LICENCE-MIT, COPYING and NOTICE.
const noticeFile = /^(licen[cs]e|copying|notice)([-._].*)?$/i;
const readmeFile = /^readme(\..*)?$/i;
const copyrightLine = /^\s*(copyright\b|\(c\)\s|©)/i;

const listed = JSON.parse(
  execFileSync("pnpm", ["licenses", "list", "--prod", "--json"], {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
  }),
) as Record<string, LicensedPackage[]>;

const entries = Object.values(listed)
  .flat()
  .flatMap((pkg) =>
    pkg.versions.map((version, i) => ({
      name: pkg.name,
      version,
      license: pkg.license,
      author: pkg.author,
      homepage: pkg.homepage,
      path: pkg.paths[i] ?? pkg.paths[0] ?? "",
    })),
  )
  .sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));

const unknown = entries
  .filter((e) => !e.license || /^unknown$/i.test(e.license))
  .map((e) => `${e.name}@${e.version}`);
if (unknown.length > 0) {
  process.stderr.write(
    `pnpm licenses can't identify the licence of: ${unknown.join(", ")}. Check each one's licence by hand, then declare it with pnpm's packageExtensions or replace the package.\n`,
  );
  process.exit(1);
}

// The copyright lines in a package's README, for a package that ships no
// licence file.
function readmeCopyright(path: string): string[] {
  const readme = readdirSync(path).find((f) => readmeFile.test(f));
  if (!readme) return [];
  return readFileSync(join(path, readme), "utf8")
    .split("\n")
    .filter((line) => copyrightLine.test(line))
    .map((line) => line.trim());
}

const missing: string[] = [];
const rule = "=".repeat(80);
const out: string[] = [
  "Third-party notices for the Lookout web app",
  "",
  "The web app bundles the following packages. Each is listed with its",
  "licence, followed by the licence and notice files it ships.",
  "",
];

for (const entry of entries) {
  const files = readdirSync(entry.path)
    .filter((f) => noticeFile.test(f))
    .sort();
  if (files.length === 0) missing.push(`${entry.name}@${entry.version}`);

  out.push(rule, `${entry.name} ${entry.version}`, `License: ${entry.license}`);
  if (entry.homepage) out.push(`Homepage: ${entry.homepage}`);
  out.push("");
  for (const file of files) {
    out.push(readFileSync(join(entry.path, file), "utf8").trimEnd(), "");
  }
  if (files.length === 0) {
    out.push(`The package ships no licence file. It is licensed under ${entry.license}.`);
    if (entry.author) out.push(`Author: ${entry.author}`);
    out.push(...readmeCopyright(entry.path), "");
  }
}

process.stdout.write(out.join("\n") + "\n");
if (missing.length > 0) {
  process.stderr.write(
    `Packages with no licence file, listed with their author: ${missing.join(", ")}\n`,
  );
}
