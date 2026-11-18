// Prints the third-party notices for the web app's production dependencies,
// the code the build bundles: each package's name, version, licence and
// homepage, then its licence and NOTICE files verbatim. The web image's
// build runs it, so the notices can't drift from the bundle; `mise run
// notices` runs it too.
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
  homepage?: string;
}

// The files that carry a licence or its notices, such as LICENSE,
// LICENSE.md, LICENCE-MIT, COPYING and NOTICE.
const noticeFile = /^(licen[cs]e|copying|notice)([-._].*)?$/i;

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
      homepage: pkg.homepage,
      path: pkg.paths[i] ?? pkg.paths[0] ?? "",
    })),
  )
  .sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));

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
    out.push(`The package ships no licence file. It is licensed under ${entry.license}.`, "");
  }
}

process.stdout.write(out.join("\n") + "\n");
if (missing.length > 0) {
  process.stderr.write(
    `Packages with no licence file, listed by name only: ${missing.join(", ")}\n`,
  );
}
