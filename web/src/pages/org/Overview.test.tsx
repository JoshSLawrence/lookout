import { screen, waitFor, within } from "@testing-library/react";
import { delay } from "msw";
import { HttpResponse, http } from "msw/http";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ClaimRequest, MembershipRequest, MyOrganization, Team } from "../../api/client";
import { contoso, fabrikam, handlers, summary, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Your Teams' width, as useWidth measures it: jsdom lays nothing out, so 0,
// unmeasured, unless a test sets it.
const width = vi.hoisted(() => ({ px: 0 }));
vi.mock("../../useWidth", () => ({ useWidth: () => width.px }));
afterEach(() => {
  width.px = 0;
});

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const alex = { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" };

const payments: Team = {
  id: "7e7e7e7e-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 3,
  owners: [avery],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};
const billing: Team = {
  ...payments,
  id: "7e7e7e7e-0000-4000-8000-000000000002",
  name: "Billing",
  owners: [alex],
  myRole: "member",
  canManage: false,
};
const payroll: Team = {
  ...billing,
  id: "7e7e7e7e-0000-4000-8000-000000000003",
  name: "Payroll",
  myRole: null,
};

const claimRequest: ClaimRequest = {
  id: "5e5e5e5e-0000-4000-8000-000000000001",
  appRegistration: {
    id: "c1c1c1c1-0000-4000-8000-000000000001",
    displayName: "Data Export",
    appId: "e1e1e1e1-0000-4000-8000-000000000001",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  },
  team: billing,
  requestedBy: avery,
  justification: "Billing runs the nightly export.",
  status: "pending",
  createdAt: "2026-11-15T12:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: false,
  canCancel: true,
};

const membershipRequest: MembershipRequest = {
  id: "6f6f6f6f-0000-4000-8000-000000000001",
  team: payments,
  requestedBy: alex,
  message: "I run the payments batch.",
  status: "pending",
  createdAt: "2026-11-15T13:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
};

type Summary = ReturnType<typeof summary>;

/** The Organization's counts: a bit of everything, as in the design's mockup. */
const orgSummary = summary({
  clientSecrets: {
    total: 1012,
    expiredUnmanaged: 312,
    expiringUnmanaged: 9,
    active: 700,
    unmanagedActive: 655,
    orphaned: 4,
  },
  appRegistrations: {
    total: 412,
    unmanaged: 148,
    partiallyManaged: 107,
    withUnmanagedActive: 240,
    withExpiredUnmanaged: 97,
    withExpiringUnmanaged: 7,
    withOrphaned: 3,
    withBindingAttention: 0,
  },
  rotationBindings: { total: 86 },
  entraTenants: { total: 3 },
});

/** What each Team's counts are, by Team ID. */
const teamSummaries: Record<string, Summary> = {
  [payments.id]: summary({
    clientSecrets: {
      total: 73,
      expiredUnmanaged: 14,
      expiringUnmanaged: 2,
      active: 59,
      unmanagedActive: 9,
    },
    appRegistrations: { total: 12, withExpiredUnmanaged: 5, withExpiringUnmanaged: 1 },
  }),
  [billing.id]: summary({ clientSecrets: { total: 44 }, appRegistrations: { total: 4 } }),
};

/**
 * Serves the summary: per Team from teamSummaries, and the Organization's
 * otherwise. It records each request's search, and fails those that fail
 * says to. The master list isn't served: the Overview counts nothing there.
 */
function serveSummaries(
  org: Summary,
  asked: URLSearchParams[] = [],
  fail?: (q: URLSearchParams) => boolean,
) {
  server.use(
    http.get("*/api/v1/orgs/:orgSlug/app-registration-summary", ({ request }) => {
      const q = new URL(request.url).searchParams;
      asked.push(q);
      if (fail?.(q)) {
        // A 400, which isn't retried.
        return HttpResponse.json(
          { code: "bad_request", message: "Counting failed. Check the Team and try again." },
          { status: 400 },
        );
      }
      const teamId = q.get("teamId");
      return HttpResponse.json(teamId ? (teamSummaries[teamId] ?? summary()) : org);
    }),
  );
}

function serve({
  org,
  teams,
  claims = [],
  memberships = [],
  teamsAsked = [],
  summariesAsked = [],
  counts = orgSummary,
  fail,
}: {
  org: MyOrganization;
  teams: Team[];
  claims?: ClaimRequest[];
  memberships?: MembershipRequest[];
  teamsAsked?: URLSearchParams[];
  summariesAsked?: URLSearchParams[];
  /** The Organization's counts. */
  counts?: Summary;
  fail?: (q: URLSearchParams) => boolean;
}) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.teams({ teams }, (r) => teamsAsked.push(new URL(r.url).searchParams)),
    ...handlers.requests({ claims, memberships }),
    // The top bar's sync status.
    handlers.entraTenants({ entraTenants: [] }),
  );
  serveSummaries(counts, summariesAsked, fail);
}

/** The page's section headings, in order. */
function sections() {
  return within(screen.getByRole("main"))
    .getAllByRole("heading", { level: 2 })
    .map((h) => h.textContent);
}

/** A section of the page, by its heading. */
function section(title: string): HTMLElement {
  const s = within(screen.getByRole("main"))
    .getByRole("heading", { level: 2, name: title })
    .closest("section");
  if (!s) throw new Error(`no ${title} section`);
  return s;
}

/** A card, once its count has loaded, by its label. */
async function card(label: string): Promise<HTMLElement> {
  // Cards are the only links whose names start with a label and a colon.
  const link = await screen.findByRole("link", { name: new RegExp(`^${label}:`) });
  await waitFor(() => {
    expect(link).not.toHaveAccessibleName(/: loading/);
  });
  return link;
}

/** The cards' labels in a section, in order. */
function cardLabels(title: string) {
  return within(section(title))
    .getAllByRole("listitem")
    .map((li) => li.querySelector("a > span > span")?.firstChild?.textContent);
}

/** What an element shows on screen, leaving out what only screen readers get. */
function visibleText(el: HTMLElement): string {
  const copy = el.cloneNode(true) as HTMLElement;
  for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
  return copy.textContent.replace(/\s+/g, " ").trim();
}

/** The severity a card is coloured with, from its Pill's tone, or none. */
function tone(card: HTMLElement) {
  if (card.querySelector(".bg-danger-soft")) return "danger";
  if (card.querySelector(".bg-warning-soft")) return "warning";
  if (card.querySelector(".bg-success-soft")) return "success";
  return "none";
}

/** A card's severity icon, if it has one: its arrow says it's a link, whatever its severity. */
function severityIcon(card: HTMLElement) {
  return card.querySelector("svg:not(.lucide-arrow-right)");
}

/** Your Teams' table, once its rows have loaded in place of its skeleton. */
async function yourTeamsTable() {
  return waitFor(() => {
    const table = screen.getByRole("table");
    // The skeleton's rows are hidden.
    expect(within(table).getAllByRole("row").length).toBeGreaterThan(1);
    return table;
  });
}

/** The table's row for the named Team. */
function row(table: HTMLElement, team: string): HTMLElement {
  const tr = within(table).getByRole("link", { name: team }).closest("tr");
  if (!tr) throw new Error(`${team} has no row`);
  return tr;
}

/** The Requests card, once it knows which count it shows. */
async function requestsCard(name: RegExp) {
  return within(screen.getByRole("main")).findByRole("link", { name });
}

describe("the Overview", () => {
  it("shows a member their Teams first, each in numbers, then what needs attention", async () => {
    const teamsAsked: URLSearchParams[] = [];
    const summariesAsked: URLSearchParams[] = [];
    serve({
      org: fabrikam,
      teams: [billing, payroll],
      claims: [claimRequest],
      teamsAsked,
      summariesAsked,
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(sections()).toEqual(["Your Teams", "Needs attention", "Organization"]);
    expect(teamsAsked.map(String)).toContain("mine=true&limit=10");

    // Only the Teams it's on, with no To decide: it's a Team owner of none.
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((c) => c.textContent),
    ).toEqual([
      "Team",
      "App registrations",
      "Expired, unmanaged",
      "Expiring in 30 days, unmanaged",
      "Unmanaged client secrets",
    ]);
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    await waitFor(() => {
      expect(row(table, "Billing")).toHaveTextContent(/^BillingTeam member4000$/);
    });
    // Its role is words under its name, in the Team's own cell, not a Pill.
    const [teamCell] = within(row(table, "Billing")).getAllByRole("cell");
    expect(teamCell).toHaveTextContent(/^BillingTeam member$/);
    expect(within(row(table, "Billing")).getByText("Team member")).not.toHaveClass("rounded-pill");
    expect(within(table).getByRole("link", { name: "Billing" })).toHaveAttribute(
      "href",
      `/o/fabrikam/teams/${billing.id}`,
    );

    // One count for the Organization and one for the Team, where there
    // were three for each.
    await card("Expired, unmanaged");
    expect(summariesAsked.map(String).sort()).toEqual([
      "expiringWithinDays=30",
      `teamId=${billing.id}&expiringWithinDays=30`,
    ]);

    // A member who decides nothing sees its own pending requests.
    const requests = await requestsCard(/^Your pending requests/);
    expect(requests).toHaveAccessibleName("Your pending requests: 1, Waiting for a decision");
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests?tab=yours");
  });

  it("shows an Organization admin what needs attention first, then the Organization", async () => {
    serve({
      org: contoso,
      teams: [billing],
      claims: [{ ...claimRequest, canDecide: true, canCancel: false }],
      memberships: [membershipRequest],
    });
    renderApp("/o/contoso");

    expect(await yourTeamsTable()).toBeInTheDocument();
    expect(sections()).toEqual(["Needs attention", "Organization", "Your Teams"]);
    expect(cardLabels("Needs attention")).toEqual([
      "Expired, unmanaged",
      "Expiring in 30 days, unmanaged",
      "Bindings needing attention",
      "Orphaned client secrets",
    ]);
    expect(cardLabels("Organization")).toEqual([
      "App registrations",
      "Unmanaged app registrations",
      "Unmanaged client secrets",
      "Requests to decide",
    ]);

    const requests = await requestsCard(/^Requests to decide/);
    await waitFor(() => {
      expect(requests).toHaveAccessibleName("Requests to decide: 2, Waiting for your decision");
    });
    expect(requests).toHaveAttribute("href", "/o/contoso/requests");
  });

  it("colours each Needs attention card by its share, and links it to what it counts", async () => {
    serve({ org: contoso, teams: [] });
    renderApp("/o/contoso");

    // 312 of 1,012 is 31%: Many.
    const expired = await card("Expired, unmanaged");
    expect(expired).toHaveAccessibleName(
      "Expired, unmanaged: 312, Many, 31%, of 1,012 client secrets, on 97 app registrations",
    );
    // On screen, the Pill's word and share, and the icon's shape.
    expect(visibleText(expired)).toContain("Many · 31%");
    expect(severityIcon(expired)).not.toBeNull();
    expect(tone(expired)).toBe("danger");
    expect(expired).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true",
    );

    // 9 of the 700 active is 1%: Some.
    const expiring = await card("Expiring in 30 days, unmanaged");
    expect(expiring).toHaveAccessibleName(
      "Expiring in 30 days, unmanaged: 9, Some, 1%, of 700 active client secrets, on 7 app registrations",
    );
    expect(tone(expiring)).toBe("warning");
    expect(expiring).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?unmanagedExpiringWithinDays=30&sort=nextExpiry",
    );

    // None of 86: green, whatever the total.
    const bindings = await card("Bindings needing attention");
    expect(bindings).toHaveAccessibleName(
      "Bindings needing attention: 0, All active, of 86 Rotation bindings",
    );
    expect(tone(bindings)).toBe("success");
    expect(bindings).toHaveAttribute("href", "/o/contoso/app-registrations?bindingState=attention");

    const orphaned = await card("Orphaned client secrets");
    expect(orphaned).toHaveAccessibleName(
      "Orphaned client secrets: 4, Some, on 3 app registrations",
    );
    // A share of no total, so there's no bar.
    expect(orphaned.querySelector("[style]")).toBeNull();
    expect(expired.querySelector("[style]")).not.toBeNull();
    expect(tone(orphaned)).toBe("warning");
    expect(orphaned).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?hasOrphanedAttentionClientSecrets=true",
    );
  });

  it("shows the Organization's coverage as plain counts, with no colour", async () => {
    serve({ org: contoso, teams: [] });
    renderApp("/o/contoso");

    const all = await card("App registrations");
    expect(all).toHaveAccessibleName("App registrations: 412, In 3 Entra tenants");
    expect(all).toHaveAttribute("href", "/o/contoso/app-registrations");
    const unmanagedApps = await card("Unmanaged app registrations");
    expect(unmanagedApps).toHaveAccessibleName(
      "Unmanaged app registrations: 148, of 412. 264 claimed by a Team or run by Lookout, 107 of them Partially managed",
    );
    expect(unmanagedApps).toHaveAttribute("href", "/o/contoso/app-registrations?managed=false");
    const unmanagedSecrets = await card("Unmanaged client secrets");
    expect(unmanagedSecrets).toHaveAccessibleName(
      "Unmanaged client secrets: 655, of 700 active client secrets, on 240 app registrations. 45 have a Rotation binding",
    );
    expect(unmanagedSecrets).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?hasUnmanagedClientSecrets=true",
    );
    for (const c of [all, unmanagedApps, unmanagedSecrets]) {
      expect(tone(c)).toBe("none");
      expect(severityIcon(c)).toBeNull();
    }
  });

  it("counts unmanaged client secrets of the active ones, however many have expired", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 4825, expiredUnmanaged: 4349, active: 476, unmanagedActive: 475 },
        appRegistrations: { withUnmanagedActive: 320 },
      }),
    });
    renderApp("/o/contoso");

    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: 475, of 476 active client secrets, on 320 app registrations. 1 has a Rotation binding",
    );
  });

  it("formats large counts, and says how many are managed", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 474, active: 474, unmanagedActive: 470 },
        appRegistrations: { total: 5138, unmanaged: 5134, withUnmanagedActive: 300 },
      }),
    });
    renderApp("/o/contoso");

    const apps = await card("Unmanaged app registrations");
    expect(apps).toHaveAccessibleName(
      "Unmanaged app registrations: 5,134, of 5,138. 4 claimed by a Team or run by Lookout",
    );
    expect(apps).toHaveAttribute("href", "/o/contoso/app-registrations?managed=false");
    const secrets = await card("Unmanaged client secrets");
    expect(secrets).toHaveAccessibleName(
      "Unmanaged client secrets: 470, of 474 active client secrets, on 300 app registrations. 4 have a Rotation binding",
    );
    expect(secrets).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?hasUnmanagedClientSecrets=true",
    );
  });

  it("says how many client secrets are exempt, apart from those with a Rotation binding", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 700, active: 700, unmanagedActive: 643, exemptActive: 12 },
        appRegistrations: { total: 412, unmanaged: 264, withUnmanagedActive: 230 },
      }),
    });
    renderApp("/o/contoso");
    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: 643, of 700 active client secrets, on 230 app registrations. 45 have a Rotation binding, 12 are exempt",
    );
  });

  it("handles one of each", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 1, active: 1, unmanagedActive: 1 },
        appRegistrations: { total: 1, unmanaged: 1, withUnmanagedActive: 1 },
      }),
    });
    renderApp("/o/contoso");

    expect(await card("Unmanaged app registrations")).toHaveAccessibleName(
      "Unmanaged app registrations: 1, of 1. 0 claimed by a Team or run by Lookout",
    );
    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: 1, of 1 active client secret, on 1 app registration. 0 have a Rotation binding",
    );
  });

  it("shows 0 when every one is managed", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 2, active: 1, unmanagedActive: 0 },
        appRegistrations: { total: 1, unmanaged: 0 },
      }),
    });
    renderApp("/o/contoso");

    expect(await card("Unmanaged app registrations")).toHaveAccessibleName(
      "Unmanaged app registrations: 0, of 1. 1 claimed by a Team or run by Lookout",
    );
    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: 0, of 1 active client secret. 1 has a Rotation binding",
    );
  });

  it("keeps a small total yellow, and turns red at 10% of a total from 3", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 2, expiredUnmanaged: 1, orphaned: 2 },
        appRegistrations: { withExpiredUnmanaged: 1, withOrphaned: 1 },
      }),
    });
    renderApp("/o/contoso");

    // 1 of 2 is 50%, but fewer than 3.
    const expired = await card("Expired, unmanaged");
    expect(expired).toHaveAccessibleName(
      "Expired, unmanaged: 1, Some, 50%, of 2 client secrets, on 1 app registration",
    );
    expect(tone(expired)).toBe("warning");
    // Orphans are worth a look, never red.
    const orphaned = await card("Orphaned client secrets");
    expect(visibleText(orphaned)).toBe("Orphaned client secrets 2 Some on 1 app registration");
    expect(tone(orphaned)).toBe("warning");
  });

  it("turns expiring red at 10% of the active client secrets, however many have expired", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        clientSecrets: { total: 4825, expiringUnmanaged: 48, active: 476, orphaned: 0 },
        appRegistrations: { withExpiringUnmanaged: 40 },
      }),
    });
    renderApp("/o/contoso");

    const expiring = await card("Expiring in 30 days, unmanaged");
    expect(expiring).toHaveAccessibleName(
      "Expiring in 30 days, unmanaged: 48, Many, 10%, of 476 active client secrets, on 40 app registrations",
    );
    expect(tone(expiring)).toBe("danger");
    // No orphaned client secrets is green, though they have no share.
    const orphaned = await card("Orphaned client secrets");
    expect(orphaned).toHaveAccessibleName("Orphaned client secrets: 0, None, None left in Entra");
    expect(tone(orphaned)).toBe("success");
  });

  it("turns the bindings card red for any Broken or failing binding, and yellow for paused", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        rotationBindings: { total: 500, broken: 1, failing: 1, paused: 3 },
        appRegistrations: { withBindingAttention: 4 },
      }),
    });
    renderApp("/o/contoso");

    const bindings = await card("Bindings needing attention");
    expect(bindings).toHaveAccessibleName(
      "Bindings needing attention: 5, 1 Broken, 1 failing, 3 paused, of 500 Rotation bindings, on 4 app registrations",
    );
    expect(tone(bindings)).toBe("danger");
  });

  it("colours paused bindings alone yellow", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        rotationBindings: { total: 4, paused: 4 },
        appRegistrations: { withBindingAttention: 2 },
      }),
    });
    renderApp("/o/contoso");

    const bindings = await card("Bindings needing attention");
    expect(bindings).toHaveTextContent("4 paused");
    expect(tone(bindings)).toBe("warning");
  });

  it("doesn't colour a count with no total", async () => {
    serve({ org: contoso, teams: [], counts: summary() });
    renderApp("/o/contoso");

    const expired = await card("Expired, unmanaged");
    expect(expired).toHaveAccessibleName("Expired, unmanaged: 0, No client secrets yet");
    expect(tone(expired)).toBe("none");
    expect(severityIcon(expired)).toBeNull();
    expect(await card("Bindings needing attention")).toHaveAccessibleName(
      "Bindings needing attention: 0, No Rotation bindings yet",
    );
    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: 0, No active client secrets",
    );
    expect(await card("Unmanaged app registrations")).toHaveAccessibleName(
      "Unmanaged app registrations: 0, No app registrations yet",
    );
    const expiring = await card("Expiring in 30 days, unmanaged");
    expect(expiring).toHaveAccessibleName(
      "Expiring in 30 days, unmanaged: 0, No active client secrets",
    );
    expect(tone(expiring)).toBe("none");
    const orphaned = await card("Orphaned client secrets");
    expect(orphaned).toHaveAccessibleName("Orphaned client secrets: 0, No client secrets yet");
    expect(tone(orphaned)).toBe("none");
    expect(await card("App registrations")).toHaveAccessibleName(
      "App registrations: 0, No Entra tenants yet",
    );
  });

  it("shows a dash in every card it couldn't count, and says why once", async () => {
    serve({ org: contoso, teams: [], fail: (q) => !q.has("teamId") });
    renderApp("/o/contoso");

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Counting failed. Check the Team and try again.",
    );
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    const counted = [
      "Expired, unmanaged",
      "Expiring in 30 days, unmanaged",
      "Bindings needing attention",
      "Orphaned client secrets",
      "App registrations",
      "Unmanaged app registrations",
      "Unmanaged client secrets",
    ];
    for (const label of counted) {
      const c = await card(label);
      expect(c).toHaveAccessibleName(new RegExp(`^${label}: couldn’t count them`));
      expect(c).toHaveTextContent("–");
      expect(tone(c)).toBe("none");
    }
    // The coverage cards still say what they count.
    expect(await card("Unmanaged app registrations")).toHaveAccessibleName(
      "Unmanaged app registrations: couldn’t count them, Not claimed by a Team or run by Lookout",
    );
    expect(await card("Unmanaged client secrets")).toHaveAccessibleName(
      "Unmanaged client secrets: couldn’t count them, No Rotation binding",
    );
    // The Requests card counts something else, and still shows.
    expect(await requestsCard(/^Requests to decide/)).toHaveAccessibleName(
      "Requests to decide: 0, Waiting for your decision",
    );
  });

  it("shows each Team's expired client secrets coloured by their share of its own", async () => {
    serve({ org: fabrikam, teams: [billing, payments] });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    const paymentsRow = row(table, "Payments");
    // 14 of Payments' 73 is 19%: Many.
    const expired = await within(paymentsRow).findByRole("link", {
      name: /^14 expired unmanaged client secrets in Payments/,
    });
    expect(expired).toHaveAccessibleName(
      "14 expired unmanaged client secrets in Payments, 19% of 73, many, on 5 app registrations",
    );
    expect(visibleText(expired)).toBe("14 · 19%");
    expect(expired.querySelector(".bg-danger-soft")).not.toBeNull();
    expect(expired).toHaveAttribute(
      "href",
      `/o/fabrikam/app-registrations?teamId=${payments.id}&hasExpiredUnmanagedClientSecrets=true`,
    );
    expect(
      within(paymentsRow).getByRole("link", {
        name: "2 unmanaged client secrets expiring within 30 days in Payments, 3% of 59 active, some, on 1 app registration",
      }),
    ).toHaveAttribute(
      "href",
      `/o/fabrikam/app-registrations?teamId=${payments.id}&unmanagedExpiringWithinDays=30&sort=nextExpiry`,
    );
    // Billing has none: a plain 0, and nothing to open.
    expect(within(row(table, "Billing")).queryAllByRole("link")).toHaveLength(1);
  });

  it("shows a Team owner how many people are asking to join each Team they own", async () => {
    serve({
      org: fabrikam,
      teams: [billing, payments],
      memberships: [
        membershipRequest,
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000002" },
      ],
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(within(table).getByRole("columnheader", { name: "To decide" })).toBeInTheDocument();
    const billingRow = row(table, "Billing");
    const paymentsRow = row(table, "Payments");
    // Payments' numbers, as its At a glance counts them, then the two asking to join.
    await waitFor(() => {
      expect(visibleText(paymentsRow)).toBe("PaymentsTeam owner1214 · 19%2 · 3%9 · 15%2");
    });
    const toDecide = within(paymentsRow).getByRole("link", { name: "2 to decide for Payments" });
    expect(toDecide).toHaveAttribute(
      "href",
      `/o/fabrikam/requests?kind=membership&teamId=${payments.id}`,
    );
    // Billing's are for its own Team owners to decide.
    expect(billingRow).toHaveTextContent(/—$/);

    const requests = await requestsCard(/^Requests to decide/);
    expect(requests).toHaveAccessibleName("Requests to decide: 2, Waiting for your decision");
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests");
  });

  it("shows each Team as a block, its counts under their labels, where the table is under 800px wide", async () => {
    width.px = 358;
    serve({
      org: fabrikam,
      teams: [billing, payments],
      memberships: [
        membershipRequest,
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000002" },
      ],
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    // One column, so it never scrolls sideways.
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((c) => c.textContent),
    ).toEqual(["Team"]);
    const paymentsRow = row(table, "Payments");
    expect(within(paymentsRow).getAllByRole("cell")).toHaveLength(1);
    // The name, then your role and its app registrations, then each count
    // under its label, To decide last.
    await waitFor(() => {
      expect(visibleText(paymentsRow)).toBe(
        "PaymentsTeam owner · 12 app registrations" +
          "Expired, unmanaged14 · 19%" +
          "Expiring in 30 days, unmanaged2 · 3%" +
          "Unmanaged client secrets9 · 15%" +
          "To decide2",
      );
    });
    expect(
      within(paymentsRow)
        .getAllByRole("term")
        .map((t) => t.textContent),
    ).toEqual([
      "Expired, unmanaged",
      "Expiring in 30 days, unmanaged",
      "Unmanaged client secrets",
      "To decide",
    ]);
    expect(
      within(paymentsRow).getByRole("link", { name: "2 to decide for Payments" }),
    ).toHaveAttribute("href", `/o/fabrikam/requests?kind=membership&teamId=${payments.id}`);
    // A member decides nothing for Billing, so its block has no To decide.
    const billingRow = row(table, "Billing");
    await waitFor(() => {
      expect(visibleText(billingRow)).toMatch(/^BillingTeam member · 4 app registrations/);
    });
    expect(within(billingRow).queryByText("To decide")).not.toBeInTheDocument();
  });

  // The full table needs about 752px with To decide and five-digit counts,
  // so it's blocks under 800px of its width, not 640px as elsewhere.
  it("is blocks up to 800px of the table's width, and the full table from there", async () => {
    serve({ org: fabrikam, teams: [billing, payments] });
    for (const [px, columns] of [
      [799, 1],
      [800, 6],
    ] as const) {
      width.px = px;
      const { unmount } = renderApp("/o/fabrikam");
      const table = await yourTeamsTable();
      expect(within(table).getAllByRole("columnheader"), `at ${String(px)}px`).toHaveLength(
        columns,
      );
      unmount();
    }
  });

  it("says a block's app registrations in words while they load, and when they couldn't be counted", async () => {
    width.px = 358;
    serve({
      org: fabrikam,
      teams: [billing, payments],
      fail: (q) => q.get("teamId") === billing.id,
    });
    // Payments' count never arrives.
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/app-registration-summary", async ({ request }) => {
        if (new URL(request.url).searchParams.get("teamId") !== payments.id) return undefined;
        await delay("infinite");
      }),
    );
    renderApp("/o/fabrikam");
    const table = await yourTeamsTable();
    /** The line under the Team's name, as a screen reader hears it and as it shows. */
    const line = (team: string) => {
      const name = within(row(table, team)).getByRole("link", { name: team });
      const el = name.closest("[data-name]")?.nextElementSibling as HTMLElement;
      const spoken = el.cloneNode(true) as HTMLElement;
      for (const hidden of spoken.querySelectorAll("[aria-hidden]")) hidden.remove();
      return { spoken: spoken.textContent.replace(/\s+/g, " ").trim(), shown: visibleText(el) };
    };
    await waitFor(() => {
      expect(line("Billing")).toEqual({
        spoken: "Team member · Couldn’t count its app registrations",
        shown: "Team member · – app registrations",
      });
    });
    expect(line("Payments")).toEqual({
      spoken: "Team owner · Counting app registrations",
      shown: "Team owner · app registrations",
    });
  });

  it("tells a member on no Team how to find one, and still links Requests", async () => {
    const summariesAsked: URLSearchParams[] = [];
    serve({ org: fabrikam, teams: [payroll], summariesAsked });
    renderApp("/o/fabrikam");

    expect(await screen.findByText("You’re not on a Team yet")).toBeInTheDocument();
    expect(sections()).toEqual(["Your Teams", "Needs attention", "Organization"]);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Browse Teams" })).toHaveAttribute(
      "href",
      "/o/fabrikam/teams?mine=false",
    );

    const requests = await requestsCard(/^Your pending requests/);
    await waitFor(() => {
      expect(requests).toHaveAccessibleName(
        "Your pending requests: 0, None waiting for a decision",
      );
    });
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests?tab=yours");
    expect(summariesAsked.some((q) => q.has("teamId"))).toBe(false);
  });

  it("says a Team's counts it couldn't get in their own cells, and shows the rest", async () => {
    serve({
      org: fabrikam,
      teams: [billing, payments],
      fail: (q) => q.get("teamId") === payments.id,
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    const billingRow = row(table, "Billing");
    const cells = within(row(table, "Payments")).getAllByRole("cell");
    await waitFor(() => {
      expect(cells[1]).toHaveTextContent("Couldn’t count them");
    });
    for (const cell of cells.slice(1, 5)) {
      expect(cell).toHaveTextContent("–Couldn’t count them");
    }
    expect(billingRow).toHaveTextContent(/^BillingTeam member4000/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("counts everyone asking to join, past the 100 a list once stopped at", async () => {
    // 140 asking to join Payments, and 60 Billing's own Team owners decide.
    const memberships = Array.from({ length: 200 }, (_, i) => ({
      ...membershipRequest,
      id: `6f6f6f6f-0000-4000-8000-000000000${String(i).padStart(3, "0")}`,
      ...(i < 140 ? {} : { team: billing, canDecide: false }),
    }));
    serve({ org: fabrikam, teams: [billing, payments], memberships });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(
      await within(row(table, "Payments")).findByRole("link", {
        name: "140 to decide for Payments",
      }),
    ).toHaveTextContent(/^140$/);
  });

  it("wraps a long Team name to two lines, then cuts it, as a link to the Team's page", async () => {
    // The Names rule (docs/design/direction.md §3): two lines, then an
    // ellipsis, with the whole name a click away on the Team's page.
    const name = "Payments Platform Reliability and Settlement Engineering";
    serve({ org: fabrikam, teams: [{ ...billing, name }] });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    const link = within(table).getByRole("link", { name });
    expect(link).toHaveAttribute("href", `/o/fabrikam/teams/${billing.id}`);
    // The box around it cuts it, the link, at two lines, so its focus ring
    // isn't clipped.
    expect(link.parentElement).toHaveClass("*:line-clamp-2");
    expect(link.closest("td")).not.toHaveClass("whitespace-nowrap");
  });

  it("lists ten Teams, and links the rest", async () => {
    const many = Array.from({ length: 12 }, (_, i) => ({
      ...billing,
      id: `7e7e7e7e-0000-4000-8000-0000000001${String(i).padStart(2, "0")}`,
      name: `Team ${String(i + 10)}`,
    }));
    serve({ org: fabrikam, teams: many });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(within(table).getAllByRole("row")).toHaveLength(11);
    expect(screen.getByRole("link", { name: "See all your Teams" })).toHaveAttribute(
      "href",
      "/o/fabrikam/teams?mine=true",
    );
  });
});

describe("the Overview's connection callout", () => {
  /** The callout about the connections, if there is one. */
  function callout() {
    return within(screen.getByRole("main"))
      .queryAllByRole("alert")
      .find((a) => a.textContent.includes("connection"));
  }

  /** The callout, once it shows. */
  async function shownCallout(): Promise<HTMLElement> {
    return waitFor(() => {
      const c = callout();
      if (!c) throw new Error("no connection callout");
      return c;
    });
  }

  const at = "2026-11-18T09:00:00Z";
  const contosoDev = {
    connection: "entra",
    name: "Contoso Dev",
    tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
    problem: "sync_failed",
    at,
  } as const;
  const fabrikamTenant = {
    connection: "entra",
    name: "Fabrikam",
    tenantId: "aaaaaaaa-2222-4222-8222-222222222222",
    problem: "write_insufficient",
    at,
  } as const;
  const mail = { connection: "mail", name: "", problem: "client_secret_unreadable", at } as const;
  const vaultWriter = {
    connection: "key_vault",
    name: "Vault writer",
    keyVaultConnectionId: "bbbbbbbb-0000-4000-8000-000000000001",
    problem: "self_rotation_failing",
    at,
  } as const;
  const anotherWriter = {
    connection: "key_vault",
    name: "Another writer",
    keyVaultConnectionId: "bbbbbbbb-0000-4000-8000-000000000002",
    problem: "client_secret_expired",
    at,
  } as const;
  /** A Registered vault whose checks fail. */
  function vault(n: number, name: string) {
    return {
      connection: "vault",
      name,
      registeredVaultId: `cccccccc-0000-4000-8000-00000000000${String(n)}`,
      problem: "check_failing",
      checkProblem: "unreachable",
      at,
    } as const;
  }

  /** The callout's links, as text and where each goes. */
  function linksOf(c: HTMLElement): [string, string | null][] {
    return within(c)
      .getAllByRole("link")
      .map((l) => [l.textContent, l.getAttribute("href")]);
  }

  it("tells an Organization admin which connection has a problem, and where to act", async () => {
    const summariesAsked: URLSearchParams[] = [];
    serve({
      org: contoso,
      teams: [billing],
      summariesAsked,
      counts: {
        ...orgSummary,
        connections: {
          total: 3,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: contosoDev,
          objects: [contosoDev],
        },
      },
    });
    renderApp("/o/contoso");

    const c = await shownCallout();
    expect(visibleText(c)).toBe(
      "1 of 3 connections and vaults has a problemThe Entra connection of Contoso Dev can’t sync, so its numbers below may be out of date.Open Contoso Dev",
    );
    // The Entra tenant's page, which is its Entra connection's.
    expect(within(c).getByRole("link", { name: "Open Contoso Dev" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${contosoDev.tenantId}`,
    );
    expect(within(c).queryByRole("link", { name: "Open the Mail connection" })).toBeNull();
    // Above the cards.
    expect(
      c.compareDocumentPosition(section("Needs attention")) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    // Asked for with the Organization's counts, and not each Team's.
    await yourTeamsTable();
    await waitFor(() => {
      expect(summariesAsked.map(String).sort()).toEqual([
        "expiringWithinDays=30&includeConnections=true",
        `teamId=${billing.id}&expiringWithinDays=30`,
      ]);
    });
  });

  it("links to the Mail connection when only it has a problem", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 2,
          withProblems: 1,
          mailHasProblems: true,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: { ...mail, problem: "client_secret_expired" },
          objects: [{ ...mail, problem: "client_secret_expired" }],
        },
      }),
    });
    renderApp("/o/contoso");

    const c = await shownCallout();
    expect(c).toHaveTextContent(
      "The client secret of the Mail connection has expired, so it doesn’t work.",
    );
    expect(linksOf(c)).toEqual([["Open the Mail connection", "/o/contoso/email"]]);
    expect(
      within(c)
        .getAllByRole("link")
        .map((l) => l.getAttribute("href")),
    ).toEqual(["/o/contoso/email"]);
  });

  it("names the first problem, counts the rest, and links to each one's page", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 4,
          withProblems: 3,
          mailHasProblems: true,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: mail,
          objects: [mail, contosoDev, fabrikamTenant],
        },
      }),
    });
    renderApp("/o/contoso");

    const c = await shownCallout();
    expect(c).toHaveTextContent("3 of 4 connections and vaults have problems");
    expect(c).toHaveTextContent(
      "Lookout can’t read the client secret of the Mail connection, so it doesn’t work. 2 more connections have problems too.",
    );
    // In the API's order, the first problem's first: one link each.
    expect(linksOf(c)).toEqual([
      ["Open the Mail connection", "/o/contoso/email"],
      ["Open Contoso Dev", `/o/contoso/entra-tenants/${contosoDev.tenantId}`],
      ["Open Fabrikam", `/o/contoso/entra-tenants/${fabrikamTenant.tenantId}`],
    ]);
  });

  it("names a Key Vault connection by its own name, and links to its page", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 5,
          withProblems: 2,
          mailHasProblems: false,
          keyVaultWithProblems: 2,
          vaultsWithProblems: 0,
          first: vaultWriter,
          objects: [vaultWriter, anotherWriter],
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(c).toHaveTextContent(
      "Self-rotation of the Key Vault connection Vault writer is failing. 1 more connection has a problem too.",
    );
    expect(linksOf(c)).toEqual([
      [
        "Open Vault writer",
        `/o/contoso/key-vaults/connections/${vaultWriter.keyVaultConnectionId}`,
      ],
      [
        "Open Another writer",
        `/o/contoso/key-vaults/connections/${anotherWriter.keyVaultConnectionId}`,
      ],
    ]);
  });

  it("links to three, and to the list of each kind of the rest", async () => {
    const [payments, billingVault, hr] = [
      vault(1, "Payments prod"),
      vault(2, "Billing prod"),
      vault(3, "HR prod"),
    ];
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 12,
          withProblems: 7,
          mailHasProblems: true,
          keyVaultWithProblems: 1,
          vaultsWithProblems: 3,
          first: vaultWriter,
          objects: [vaultWriter, payments, contosoDev, billingVault, mail, fabrikamTenant, hr],
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(c).toHaveTextContent("3 more connections and 3 more vaults have problems too.");
    expect(linksOf(c)).toEqual([
      [
        "Open Vault writer",
        `/o/contoso/key-vaults/connections/${vaultWriter.keyVaultConnectionId}`,
      ],
      ["Open Payments prod", `/o/contoso/key-vaults/${payments.registeredVaultId}`],
      ["Open Contoso Dev", `/o/contoso/entra-tenants/${contosoDev.tenantId}`],
      // The rest: the Mail connection's own page, and each list once.
      ["Open Key Vaults", "/o/contoso/key-vaults"],
      ["Open the Mail connection", "/o/contoso/email"],
      ["Open Entra tenants", "/o/contoso/entra-tenants"],
    ]);
  });

  it("links to the list of the Key Vault connections when more than three have problems", async () => {
    const writers = [1, 2, 3, 4].map((n) => ({
      ...vaultWriter,
      name: `Writer ${String(n)}`,
      keyVaultConnectionId: `bbbbbbbb-0000-4000-8000-00000000001${String(n)}`,
    }));
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 4,
          withProblems: 4,
          mailHasProblems: false,
          keyVaultWithProblems: 4,
          vaultsWithProblems: 0,
          first: writers[0],
          objects: writers,
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(linksOf(c)).toEqual([
      ...writers
        .slice(0, 3)
        .map((w) => [
          `Open ${w.name}`,
          `/o/contoso/key-vaults/connections/${w.keyVaultConnectionId}`,
        ]),
      ["Open the Key Vault connections", "/o/contoso/key-vaults/connections"],
    ]);
  });

  it.each([
    [
      "write_insufficient",
      "The Entra connection of Contoso Dev hasn’t been granted Application.Read.All or Application.ReadWrite.All (Write mode Insufficient), so Lookout can’t sync it.",
    ],
    ["self_rotation_failing", "Self-rotation of the Entra connection of Contoso Dev is failing."],
  ] as const)("says what %s means", async (problem, sentence) => {
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 1,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: { ...contosoDev, problem },
          objects: [{ ...contosoDev, problem }],
        },
      }),
    });
    renderApp("/o/contoso");

    expect(await shownCallout()).toHaveTextContent(
      `1 of 1 connections and vaults has a problem${sentence}Open Contoso Dev`,
    );
  });

  it.each([
    [
      "unreachable",
      "Lookout can’t reach the Registered vault Payments prod: check DNS and the private endpoint, or the vault was deleted.",
    ],
    ["firewall", "The firewall of the Registered vault Payments prod blocks Lookout."],
    [
      "forbidden",
      "The connection Lookout reaches the Registered vault Payments prod with lacks permissions on it.",
    ],
    ["wrong_tenant", "The Registered vault Payments prod isn’t in its connection’s Entra tenant."],
    [
      "connection",
      "The connection Lookout reaches the Registered vault Payments prod with gets no Key Vault token.",
    ],
    ["failed", "Lookout’s checks of the Registered vault Payments prod are failing."],
  ])("says why a Registered vault's checks fail, and opens it: %s", async (checkProblem, says) => {
    const registeredVaultId = "cccccccc-0000-4000-8000-000000000001";
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 9,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 1,
          first: {
            connection: "vault",
            name: "Payments prod",
            registeredVaultId,
            problem: "check_failing",
            checkProblem,
            at,
          },
          objects: [
            {
              connection: "vault",
              name: "Payments prod",
              registeredVaultId,
              problem: "check_failing",
              checkProblem,
              at,
            },
          ],
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(visibleText(c)).toBe(
      `1 of 9 connections and vaults has a problem${says}Open Payments prod`,
    );
    expect(within(c).getByRole("link")).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${registeredVaultId}`,
    );
  });

  it.each([
    [
      "invalid_secret",
      2,
      "The client secret of the Key Vault connection kv-rotator is refused by Entra, so its 2 vaults are out of reach.",
    ],
    [
      "secret_expired",
      1,
      "The client secret of the Key Vault connection kv-rotator has expired, so its vault is out of reach.",
    ],
    [
      "consent_missing",
      undefined,
      "Entra gives the Key Vault connection kv-rotator no Key Vault token.",
    ],
    [
      "secret_propagating",
      2,
      "Entra may need a few minutes to accept the new client secret of the Key Vault connection kv-rotator everywhere. Lookout keeps trying, with the previous one as well.",
    ],
    ["unreachable", undefined, "The Key Vault connection kv-rotator gets no Key Vault token."],
  ])(
    "says why a Key Vault connection's checks fail: %s",
    async (checkProblem, vaultCount, says) => {
      const rotator = {
        connection: "key_vault",
        name: "kv-rotator",
        keyVaultConnectionId: "bbbbbbbb-0000-4000-8000-000000000001",
        problem: "check_failing",
        checkProblem,
        vaultCount,
        at,
      } as const;
      serve({
        org: contoso,
        teams: [],
        counts: summary({
          connections: {
            total: 9,
            withProblems: 4,
            mailHasProblems: false,
            keyVaultWithProblems: 1,
            vaultsWithProblems: 2,
            first: rotator,
            objects: [rotator, contosoDev, vault(1, "Payments prod"), vault(2, "Billing prod")],
          },
        }),
      });
      renderApp("/o/contoso");
      const c = await shownCallout();
      expect(visibleText(c)).toBe(
        `4 of 9 connections and vaults have problems${says} 1 more connection and 2 more vaults have problems too.Open kv-rotatorOpen Contoso DevOpen Payments prodOpen Key Vaults`,
      );
    },
  );

  it.each([
    [
      "consent_missing",
      2,
      "Entra gives the Entra connection of Contoso no Key Vault token, though it syncs, so its 2 vaults are out of reach.",
    ],
    [
      "unreachable",
      1,
      "The Entra connection of Contoso gets no Key Vault token, though it syncs, so its vault is out of reach.",
    ],
    ["failed", 0, "The Entra connection of Contoso gets no Key Vault token, though it syncs."],
  ])(
    "says why an Entra connection gets no Key Vault token: %s",
    async (checkProblem, vaultCount, says) => {
      serve({
        org: contoso,
        teams: [],
        counts: summary({
          connections: {
            total: 9,
            withProblems: 1,
            mailHasProblems: false,
            keyVaultWithProblems: 0,
            vaultsWithProblems: 0,
            first: {
              ...contosoDev,
              name: "Contoso",
              problem: "check_failing",
              checkProblem,
              vaultCount,
            },
            objects: [
              {
                ...contosoDev,
                name: "Contoso",
                problem: "check_failing",
                checkProblem,
                vaultCount,
              },
            ],
          },
        }),
      });
      renderApp("/o/contoso");
      const c = await shownCallout();
      // The Entra tenant's page doesn't show its Key Vault token: the Key
      // Vaults page shows the vaults it leaves out of reach.
      expect(visibleText(c)).toBe(
        `1 of 9 connections and vaults has a problem${says}Open Key Vaults`,
      );
      expect(linksOf(c)).toEqual([["Open Key Vaults", "/o/contoso/key-vaults"]]);
    },
  );

  it("links to the Key Vaults page once, for an Entra connection's Key Vault token and the vaults it leaves out", async () => {
    const token = {
      ...fabrikamTenant,
      problem: "check_failing",
      checkProblem: "consent_missing",
    } as const;
    const vaults = [1, 2, 3].map((n) => vault(n, `Vault ${String(n)}`));
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 9,
          withProblems: 5,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 3,
          first: contosoDev,
          objects: [contosoDev, token, ...vaults],
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(linksOf(c)).toEqual([
      ["Open Contoso Dev", `/o/contoso/entra-tenants/${contosoDev.tenantId}`],
      ["Open Key Vaults", "/o/contoso/key-vaults"],
      ["Open Vault 1", `/o/contoso/key-vaults/${vaults[0]?.registeredVaultId ?? ""}`],
    ]);
  });

  it("says which is which of two with the same name", async () => {
    const connection = { ...vaultWriter, name: "Payments" };
    const payments = vault(1, "Payments");
    const tenant = { ...contosoDev, name: "Payments" };
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 9,
          withProblems: 4,
          mailHasProblems: false,
          keyVaultWithProblems: 1,
          vaultsWithProblems: 2,
          first: connection,
          objects: [connection, payments, tenant, vault(2, "Billing")],
        },
      }),
    });
    renderApp("/o/contoso");
    const c = await shownCallout();
    expect(linksOf(c)).toEqual([
      [
        "Open the Key Vault connection Payments",
        `/o/contoso/key-vaults/connections/${connection.keyVaultConnectionId}`,
      ],
      ["Open the Registered vault Payments", `/o/contoso/key-vaults/${payments.registeredVaultId}`],
      ["Open the Entra tenant Payments", `/o/contoso/entra-tenants/${tenant.tenantId}`],
      ["Open Key Vaults", "/o/contoso/key-vaults"],
    ]);
  });

  it("names an Entra connection by its tenant ID when its tenant has no display name", async () => {
    const tenantId = "aaaaaaaa-1111-4111-8111-111111111111";
    serve({
      org: contoso,
      teams: [],
      counts: summary({
        connections: {
          total: 1,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: { connection: "entra", name: "", tenantId, problem: "sync_failed", at },
          objects: [{ connection: "entra", name: "", tenantId, problem: "sync_failed", at }],
        },
      }),
    });
    renderApp("/o/contoso");

    const c = await shownCallout();
    expect(c).toHaveTextContent(
      `The Entra connection of ${tenantId} can’t sync, so its numbers below may be out of date.`,
    );
    expect(c).not.toHaveTextContent("connection of can’t");
    expect(linksOf(c)).toEqual([[`Open ${tenantId}`, `/o/contoso/entra-tenants/${tenantId}`]]);
  });

  it("shows nothing when no connection has a problem", async () => {
    serve({
      org: contoso,
      teams: [],
      counts: {
        ...orgSummary,
        connections: {
          total: 3,
          withProblems: 0,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
        },
      },
    });
    renderApp("/o/contoso");

    await card("Expired, unmanaged");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/connections and vaults (has|have)/)).not.toBeInTheDocument();
  });

  it("never asks for it for a member, nor shows it if it came", async () => {
    const summariesAsked: URLSearchParams[] = [];
    serve({
      org: fabrikam,
      teams: [],
      summariesAsked,
      counts: summary({
        connections: {
          total: 1,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: { connection: "entra", name: "Contoso Dev", problem: "sync_failed", at },
        },
      }),
    });
    renderApp("/o/fabrikam");

    await card("Expired, unmanaged");
    expect(summariesAsked.length).toBeGreaterThan(0);
    expect(summariesAsked.some((q) => q.has("includeConnections"))).toBe(false);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/Contoso Dev/)).not.toBeInTheDocument();
  });
});
