// Links to the Lookout project on GitHub, for the Help menu and the sign-in
// page. This module imports nothing, so nothing about this deployment, its
// Organizations or the open page can find its way into them.

const repo = "https://github.com/JoshSLawrence/lookout-v3";

export const projectLinks = {
  docs: `${repo}/tree/main/docs`,
  source: repo,
  security: `${repo}/security/policy`,
} as const;

/** A plain version string, such as 0.4.1, 1.2.3-rc.1+build.5 or dev. */
const safeVersion = /^[0-9A-Za-z.+-]{1,40}$/;

/**
 * The link that opens a bug report draft on GitHub, from the issue form
 * .github/ISSUE_TEMPLATE/bug_report.yml. It carries the Lookout version and
 * nothing else: the issue is public, so nothing about this deployment, its
 * Organizations or the open page may reach it. A version that isn't a plain
 * version string is left out.
 */
export function bugReportURL(version: string | undefined): string {
  const url = new URL(`${repo}/issues/new`);
  url.searchParams.set("template", "bug_report.yml");
  if (version !== undefined && safeVersion.test(version)) {
    url.searchParams.set("version", version);
  }
  return url.toString();
}
