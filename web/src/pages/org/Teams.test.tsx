import { focusManager } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { AccountSummary, Member, OwnershipTransfer, Team, TeamMember } from "../../api/client";
import { memberQuery } from "../../api/queries";
import { contoso, fabrikam, handlers, summary, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const dana = { id: "d0d0d0d0-0000-4000-8000-000000000001", displayName: "Dana Invitee" };
const blake = { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" };

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 2,
  owners: [avery],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

function teamMember(a: { id: string; displayName: string }, role: TeamMember["role"]): TeamMember {
  return {
    account: { ...a, email: null, username: null },
    role,
    addedAt: "2026-11-15T12:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

function orgMember(a: { id: string; displayName: string }, role: Member["role"]): Member {
  return {
    account: { ...a, email: null, username: null },
    role,
    joinedAt: "2026-11-01T09:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

/** An Account as member search returns it. */
function account(a: { id: string; displayName: string }): AccountSummary {
  return { ...a, email: null, username: null };
}

/** What member search finds: everyone, as these tests search. */
const everyone = { accounts: [account(avery), account(blake), account(dana)] };

/** The Team digest the Team page's rail shows. */
const paymentsDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  timeZone: "Europe/London",
  nextDigestAt: "2026-11-23T08:00:00Z",
  canManage: true,
  canSendToSelf: true,
  recipients: 3,
  members: 3,
  membersReceiving: 3,
  extraAddresses: 0,
  sendsToRecipientsLeft: 3,
} as const;

/** What the Team page loads besides the Team and its members: its rail and tab counts. */
function teamPageExtras() {
  return [
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    handlers.appRegistrationSummary(summary()),
    handlers.teamDigest(paymentsDigest),
  ];
}

/** The toasts, once one says something. */
async function toasts() {
  const region = await screen.findByRole("region", { name: "Notifications" });
  await waitFor(() => {
    expect(region).not.toBeEmptyDOMElement();
  });
  return region;
}

/** Long enough for a request that was sent to have arrived. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 200));

/** Answers one operation with a 409, once refuse is called, and records each request to it. */
function refusedLater(method: "post" | "delete", path: string) {
  const attempts: string[] = [];
  let refuse: () => void = () => undefined;
  const refused = new Promise<void>((resolve) => {
    refuse = resolve;
  });
  server.use(
    http[method](path, async ({ request }) => {
      attempts.push(request.url);
      await refused;
      return HttpResponse.json(
        { code: "conflict", message: "Something changed meanwhile. Reload and try again." },
        { status: 409 },
      );
    }),
  );
  return {
    attempts,
    refuse: () => {
      refuse();
    },
  };
}

describe("The Teams list", () => {
  const billing: Team = {
    ...payments,
    id: "a0a0a0a0-0000-4000-8000-000000000011",
    name: "Billing",
    owners: [blake],
    myRole: null,
    canManage: false,
  };
  const payroll: Team = {
    ...billing,
    id: "a0a0a0a0-0000-4000-8000-000000000012",
    name: "Payroll",
  };

  function useTeams(teams: Team[], asked: URLSearchParams[] = []) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)),
    );
  }

  const toggle = (name: RegExp) =>
    within(screen.getByRole("group", { name: "Which Teams" })).getByRole("button", { name });

  it("shows All Teams by default, though the Account is on a Team (#349)", async () => {
    const asked: URLSearchParams[] = [];
    useTeams([billing, payments, payroll], asked);
    renderApp("/o/contoso/teams");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^3 Teams · All Teams$/);
    });
    expect(screen.getByRole("link", { name: "Billing" })).toBeInTheDocument();
    expect(toggle(/^All Teams/)).toHaveAttribute("aria-pressed", "true");
    expect(toggle(/^Your Teams/)).toHaveAttribute("aria-pressed", "false");
    // Each side counts its Teams.
    await waitFor(() => {
      expect(toggle(/^Your Teams/)).toHaveAccessibleName(/^Your Teams, ?1$/);
    });
    expect(toggle(/^All Teams/)).toHaveAccessibleName(/^All Teams, ?3$/);
    // The list never waited on whether the Account is on a Team: Your
    // Teams was only counted.
    expect(asked.some((p) => p.get("mine") === "true" && p.get("countOnly") !== "true")).toBe(
      false,
    );
    expect(asked.some((p) => p.get("mine") === "true" && p.get("countOnly") === "true")).toBe(true);
    expect(new URLSearchParams(window.location.search).has("mine")).toBe(false);

    // Your Teams is one press away, and the choice goes in the URL.
    await userEvent.click(toggle(/^Your Teams/));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 Team · Your Teams$/);
    });
    expect(screen.queryByRole("link", { name: "Billing" })).toBeNull();
    expect(new URLSearchParams(window.location.search).get("mine")).toBe("true");
  });

  it("opens on Your Teams when the URL says mine=true", async () => {
    useTeams([billing, payments, payroll]);
    renderApp("/o/contoso/teams?mine=true");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 Team · Your Teams$/);
    });
    expect(screen.getByRole("link", { name: "Payments" })).toBeInTheDocument();
    expect(toggle(/^Your Teams/)).toHaveAttribute("aria-pressed", "true");
  });

  it("links to it from the sidebar with no choice, so it opens on All Teams", async () => {
    useTeams([billing, payments, payroll]);
    // The Overview it opens, and the Teams' counts, with nothing in them.
    server.use(handlers.emptySummary());
    renderApp("/o/contoso");
    const nav = await screen.findByRole("navigation", { name: "Organization" });
    const teams = within(nav).getByRole("link", { name: "Teams" });
    expect(teams).toHaveAttribute("href", "/o/contoso/teams");
    await userEvent.click(teams);
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^3 Teams · All Teams$/);
    });
  });

  it("shows All Teams by default for an Account on no Team", async () => {
    useTeams([billing, payroll]);
    renderApp("/o/contoso/teams");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 Teams · All Teams$/);
    });
    expect(screen.getByRole("link", { name: "Billing" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Payroll" })).toBeInTheDocument();
    expect(toggle(/^All Teams/)).toHaveAttribute("aria-pressed", "true");
    await waitFor(() => {
      expect(toggle(/^Your Teams/)).toHaveAccessibleName(/^Your Teams, ?0$/);
    });

    await userEvent.click(toggle(/^Your Teams/));
    expect(await screen.findByText("You aren’t on a Team")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show all Teams" }));
    expect(await screen.findByRole("link", { name: "Billing" })).toBeInTheDocument();
  });

  it("restores the search and toggle from the URL, and asks the API for them", async () => {
    const asked: URLSearchParams[] = [];
    useTeams([billing, payments, payroll], asked);
    renderApp("/o/contoso/teams?mine=false&q=pay");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 of 3 Teams · All Teams · “pay”$/);
    });
    expect(screen.getByRole("searchbox", { name: "Search Teams" })).toHaveValue("pay");
    expect(toggle(/^All Teams/)).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("link", { name: "Payroll" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Billing" })).toBeNull();
    expect(
      asked.some(
        (p) => p.get("q") === "pay" && p.get("mine") === "false" && p.get("limit") === "25",
      ),
    ).toBe(true);
  });

  it("puts the search in the URL, and offers Clear search when nothing matches", async () => {
    const asked: URLSearchParams[] = [];
    useTeams([billing, payments, payroll], asked);
    renderApp("/o/contoso/teams?mine=true");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 Team · Your Teams$/);
    });

    await userEvent.type(screen.getByRole("searchbox", { name: "Search Teams" }), "roll");
    expect(await screen.findByText("No Team matches “roll”")).toBeInTheDocument();
    expect(screen.getByText("The search looks at the names of your Teams.")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/^0 of 1 Team · Your Teams · “roll”$/);
    expect(new URLSearchParams(window.location.search).get("q")).toBe("roll");
    expect(asked.at(-1)?.get("q")).toBe("roll");

    // Clear search, under the message, as the ✕ in the box does, clears the
    // search, and keeps the toggle on Your Teams.
    await userEvent.click(screen.getByText("Clear search", { selector: "button" }));
    // Its button goes with the message, so focus goes back to the box.
    expect(screen.getByRole("searchbox", { name: "Search Teams" })).toHaveFocus();
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 Team · Your Teams$/);
    });
    expect(screen.getByRole("link", { name: "Payments" })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search Teams" })).toHaveValue("");
    expect(new URLSearchParams(window.location.search).get("mine")).toBe("true");
    expect(new URLSearchParams(window.location.search).has("q")).toBe(false);
  });

  it("offers to search all Teams when none of Your Teams matches, keeping the search", async () => {
    const asked: URLSearchParams[] = [];
    useTeams([billing, payments, payroll], asked);
    renderApp("/o/contoso/teams?mine=true&q=roll");
    expect(await screen.findByText("No Team matches “roll”")).toBeInTheDocument();
    // Once All Teams is counted with the search, and has one.
    await userEvent.click(await screen.findByRole("button", { name: "Search all Teams" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 of 3 Teams · All Teams · “roll”$/);
    });
    expect(screen.getByRole("link", { name: "Payroll" })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search Teams" })).toHaveValue("roll");
    expect(new URLSearchParams(window.location.search).get("q")).toBe("roll");
    expect(new URLSearchParams(window.location.search).get("mine")).toBe("false");
    // Focus goes to the toggle it set, as its button is gone.
    expect(toggle(/^All Teams/)).toHaveFocus();
    expect(toggle(/^All Teams/)).toHaveAttribute("aria-pressed", "true");
  });

  it("offers only Clear search when nothing in All Teams matches", async () => {
    useTeams([billing, payments, payroll]);
    renderApp("/o/contoso/teams?q=zebra");
    expect(await screen.findByText("No Team matches “zebra”")).toBeInTheDocument();
    expect(screen.getByText("The search looks at Team names.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Search all Teams" })).toBeNull();
  });

  it("doesn't offer to search all Teams when none of them matches, and it's too short to be close", async () => {
    useTeams([billing, payments, payroll]);
    renderApp("/o/contoso/teams?mine=true&q=zeb");
    expect(await screen.findByText("No Team matches “zeb”")).toBeInTheDocument();
    // Once All Teams is counted, with the search: none.
    await waitFor(() => {
      expect(toggle(/^All Teams/)).toHaveAccessibleName(/^All Teams, ?0$/);
    });
    expect(screen.queryByRole("button", { name: "Search all Teams" })).toBeNull();
    expect(screen.getByText("Clear search", { selector: "button" })).toBeInTheDocument();
  });

  it("offers to search all Teams for a typo of a Team you aren't on, which it finds as close", async () => {
    // Avery is on Payments only; Billing is the close match for the typo.
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [billing, payments, payroll], close: () => [billing] }),
    );
    renderApp("/o/contoso/teams?mine=true&q=bilingg");
    expect(await screen.findByText("No Team matches “bilingg”")).toBeInTheDocument();
    // All Teams counts none exactly: close matches aren't counted.
    await waitFor(() => {
      expect(toggle(/^All Teams/)).toHaveAccessibleName(/^All Teams, ?0$/);
    });
    await userEvent.click(screen.getByRole("button", { name: "Search all Teams" }));
    expect(
      await screen.findByText("Nothing matches “bilingg” exactly. These are close."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Billing" })).toBeInTheDocument();
    expect(toggle(/^All Teams/)).toHaveAttribute("aria-pressed", "true");
  });

  it("offers to search all Teams when they couldn't be counted", async () => {
    useTeams([billing, payments, payroll]);
    server.use(
      // All Teams' count, as Your Teams is open, fails.
      http.get("*/api/v1/orgs/:orgSlug/teams", ({ request }) => {
        const p = new URL(request.url).searchParams;
        if (p.get("countOnly") === "true" && p.get("mine") === "false") {
          return HttpResponse.json(
            { code: "internal", message: "Something went wrong." },
            { status: 500 },
          );
        }
      }),
    );
    renderApp("/o/contoso/teams?mine=true&q=zeb");
    expect(await screen.findByText("No Team matches “zeb”")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Search all Teams" })).toBeInTheDocument();
  });

  it("shows the empty state's actions together, once All Teams is counted", async () => {
    let count: () => void = () => undefined;
    const counted = new Promise<void>((resolve) => {
      count = resolve;
    });
    useTeams([billing, payments, payroll]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams", async ({ request }) => {
        const p = new URL(request.url).searchParams;
        if (p.get("countOnly") === "true" && p.get("mine") === "false") await counted;
      }),
    );
    renderApp("/o/contoso/teams?mine=true&q=rol");
    expect(await screen.findByText("No Team matches “rol”")).toBeInTheDocument();
    // Not Clear search alone, which Search all Teams would then move.
    expect(screen.queryByText("Clear search", { selector: "button" })).toBeNull();
    count();
    expect(await screen.findByRole("button", { name: "Search all Teams" })).toBeInTheDocument();
    expect(screen.getByText("Clear search", { selector: "button" })).toBeInTheDocument();
  });

  /** Teams 01 to n, each with Blake as its Team owner. */
  const numbered = (n: number) =>
    Array.from({ length: n }, (_, i) => ({
      ...billing,
      id: `a0a0a0a0-0000-4000-8000-${String(i).padStart(12, "0")}`,
      name: `Team ${String(i + 1).padStart(2, "0")}`,
    }));

  it("shows 25 Teams, and Show more the rest, with focus on the first new one", async () => {
    const asked: URLSearchParams[] = [];
    useTeams(numbered(30), asked);
    renderApp("/o/contoso/teams");
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^30 Teams · All Teams$/);
    });
    const table = screen.getByRole("table", { name: "Teams" });
    expect(within(table).getAllByRole("link")).toHaveLength(25);
    // The line that said the list was cut short is gone: the foot says it.
    expect(screen.queryByText(/Search by name to narrow the list/)).toBeNull();
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 30");
    expect(asked[0]?.get("limit")).toBe("25");

    await userEvent.click(screen.getByRole("button", { name: "Show 5 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("link")).toHaveLength(30);
    });
    expect(screen.getByRole("link", { name: "Team 26" })).toHaveFocus();
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing all 30");
    expect(screen.getByText("5 more Teams shown. Showing 30 of 30.")).toBeInTheDocument();
    expect(asked.some((p) => p.get("cursor") === "at25")).toBe(true);
    expect(screen.queryByRole("button", { name: /^Show \d+ more$/ })).toBeNull();
  });

  it("marks what was searched for in each name, best match first", async () => {
    const mobilePay = {
      ...billing,
      id: "a0a0a0a0-0000-4000-8000-000000000013",
      name: "Mobile Pay",
    };
    const prepay = { ...billing, id: "a0a0a0a0-0000-4000-8000-000000000014", name: "Prepay" };
    useTeams([billing, mobilePay, payments, payroll, prepay]);
    renderApp("/o/contoso/teams?q=pay");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^4 of 5 Teams · All Teams · “pay”$/);
    });
    const names = within(screen.getByRole("table", { name: "Teams" }))
      .getAllByRole("link")
      .map((a) => a.textContent);
    expect(names).toEqual(["Payments", "Payroll", "Mobile Pay", "Prepay"]);
    const marks = within(screen.getByRole("link", { name: "Prepay" })).getAllByText("pay");
    expect(marks.map((m) => m.tagName)).toEqual(["MARK"]);
    expect(within(screen.getByRole("link", { name: "Mobile Pay" })).getByText("Pay").tagName).toBe(
      "MARK",
    );
  });

  it("shows the closest Teams when nothing matches, said to be close and not marked", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [billing, payments, payroll], close: () => [payments] }),
    );
    // "pay" is in a close match's name, and still isn't marked: the row
    // isn't what was typed.
    renderApp(`/o/contoso/teams?q=${encodeURIComponent("pay qzx")}`);
    expect(
      await screen.findByText("Nothing matches “pay qzx” exactly. These are close."),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(
      /^0 of 3 Teams · All Teams · “pay qzx” · showing the closest$/,
    );
    const link = screen.getByRole("link", { name: "Payments" });
    expect(link.querySelector("mark")).toBeNull();
    expect(screen.queryByText(/^Showing/)).toBeNull();
  });

  it("narrows the Teams on screen at once while the server searches", async () => {
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/teams", async ({ request }) => {
        if (new URL(request.url).searchParams.has("q")) await answered;
      }),
      handlers.teams({ teams: [billing, payments, payroll] }),
    );
    renderApp("/o/contoso/teams");
    await screen.findByRole("link", { name: "Billing" });

    await userEvent.type(screen.getByRole("searchbox", { name: "Search Teams" }), "pay");
    expect(screen.getByRole("status")).toHaveTextContent(/^Searching 3 Teams…$/);
    expect(screen.queryByRole("link", { name: "Billing" })).toBeNull();
    expect(screen.getByRole("link", { name: "Payments" })).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Searching" })).toBeInTheDocument();
    // Marked as typed.
    expect(within(screen.getByRole("link", { name: "Payroll" })).getByText("Pay").tagName).toBe(
      "MARK",
    );

    answer();
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 of 3 Teams · All Teams · “pay”$/);
    });
    expect(screen.queryByRole("img", { name: "Searching" })).toBeNull();
  });

  it("names two Team owners, and shows the rest from +N", async () => {
    const owners = ["Ana Schmidt", "Anders Jansen", "Bo Li", "Chen Wei"].map((displayName, i) => ({
      id: `c0c0c0c0-0000-4000-8000-00000000000${String(i)}`,
      displayName,
    }));
    useTeams([{ ...billing, owners }, payroll]);
    renderApp("/o/contoso/teams");
    const more = await screen.findByRole("button", { name: "2 more Team owners of Billing" });
    expect(more).toHaveTextContent("+2");
    const row = screen.getByRole("row", { name: /^Select Billing / });
    expect(row).toHaveTextContent("Ana Schmidt, Anders Jansen +2");
    expect(within(row).queryByText(/Bo Li/)).toBeNull();
    // One owner, no +N.
    expect(screen.getByRole("row", { name: /^Select Payroll / })).toHaveTextContent("Blake Member");

    await userEvent.click(more);
    const popover = await screen.findByRole("dialog", { name: "2 more Team owners of Billing" });
    expect(popover).toHaveTextContent("Bo LiChen Wei");
  });

  it("puts a Team's owners, members and your role under its name, under 640px", async () => {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private readonly callback: ResizeObserverCallback) {}
        observe() {
          this.callback(
            [{ contentRect: { width: 358 } } as ResizeObserverEntry],
            this as unknown as ResizeObserver,
          );
        }
        disconnect() {
          // Nothing to stop.
        }
      },
    );
    try {
      const owners = [blake, avery, dana];
      useTeams([
        { ...payments, owners, memberCount: 502 },
        { ...billing, memberCount: 1 },
      ]);
      renderApp("/o/contoso/teams");
      const table = await screen.findByRole("table", { name: "Teams" });
      await waitFor(() => {
        expect(within(table).queryByRole("columnheader", { name: "Team owners" })).toBeNull();
      });
      expect(within(table).queryByRole("columnheader", { name: "Members" })).toBeNull();
      expect(screen.getByRole("row", { name: /^Select Payments / })).toHaveTextContent(
        "Payments3 Team owners · 502 members · Team owner",
      );
      expect(screen.getByRole("row", { name: /^Select Billing / })).toHaveTextContent(
        "BillingBlake Member · 1 member",
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("Teams", () => {
  it("lists Teams and creates one", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [{ ...payments, myRole: null }] }),
      handlers.createTeam(
        { ...payments, id: "a0a0a0a0-0000-4000-8000-000000000002", name: "Billing" },
        (r) => {
          void r.json().then((b: unknown) => sent.push(b));
        },
      ),
      handlers.team({ ...payments, id: "a0a0a0a0-0000-4000-8000-000000000002", name: "Billing" }),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      ...teamPageExtras(),
    );
    renderApp("/o/contoso/teams");
    const row = (await screen.findByRole("link", { name: "Payments" })).closest("tr");
    if (!row) throw new Error("no row for Payments");
    expect(within(row).getByText("Avery Operator")).toBeInTheDocument();
    expect(within(row).getByText("—")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Create a Team" }));
    const dialog = screen.getByRole("dialog", { name: "Create a Team" });
    await userEvent.type(within(dialog).getByRole("textbox", { name: "Team name" }), "Billing");
    await userEvent.click(within(dialog).getByRole("button", { name: "Create Team" }));
    expect(await screen.findByRole("heading", { name: "Billing" })).toBeInTheDocument();
    expect(sent).toEqual([{ name: "Billing" }]);
    expect(window.location.pathname).toBe("/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000002");
  });

  it("asks for a replacement before demoting the last Team owner", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.searchMembers({ accounts: [account(avery), account(dana)] }),
      handlers.setTeamMemberRole(teamMember(avery, "member"), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    expect(await screen.findByRole("heading", { name: "Payments" })).toBeInTheDocument();
    // Members show their last sign-in.
    const danaRow = await screen.findByRole("row", { name: /Dana Invitee/ });
    expect(within(danaRow).getByRole("time")).toHaveAttribute("datetime", "2026-11-14T08:30:00Z");

    await userEvent.click(screen.getByRole("button", { name: "Make Team member: Avery Operator" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Make yourself a Team member of Payments?",
    });
    const form = within(dialog).getByRole("form", { name: "Replacement Team owner" });
    expect(sent).toEqual([]);
    const confirm = within(dialog).getByRole("button", {
      name: "Make yourself a Team member",
    });
    expect(confirm).toBeDisabled();
    const replacement = within(form).getByRole("combobox", { name: "Replacement Team owner" });
    // The replacement is found by searching, not from a list of everyone.
    expect(within(form).queryByRole("option")).toBeNull();
    await userEvent.type(replacement, "a");
    expect(within(form).queryByRole("option")).toBeNull();
    await userEvent.type(replacement, "v");
    const results = await within(form).findByRole("listbox", { name: "Replacement Team owner" });
    const option = await within(results).findByRole("option", { name: "Dana Invitee" });
    // Avery can't replace herself.
    expect(within(results).queryByRole("option", { name: "Avery Operator" })).toBeNull();
    expect(confirm).toBeDisabled();
    await userEvent.click(option);
    expect(option).toHaveAttribute("aria-selected", "true");
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(sent).toEqual([{ role: "member", replacementOwnerId: dana.id }]);
    });
    // A role change says it's done.
    const toast = await toasts();
    expect(toast).toHaveTextContent("You’re now a Team member of the Payments Team.");
    expect(toast).toHaveTextContent("Dana Invitee is a Team owner now.");
  });

  // Each dialog has someone picked, and another name half typed over them.
  it.each([
    ["demoting the last Team owner", "Make Team member: Avery Operator", "Replacement Team owner"],
    ["adding a member", "Add a member", "Organization member"],
  ])("sends nothing on Enter in the search when %s", async (_, trigger, label) => {
    const sent: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.searchMembers({ accounts: [account(avery), account(blake)] }),
      handlers.setTeamMemberRole(teamMember(avery, "member"), (r) => sent.push(r.url)),
      handlers.addTeamMember(teamMember(blake, "member"), (r) => sent.push(r.url)),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: trigger }));
    const dialog = await screen.findByRole("dialog");
    const search = within(dialog).getByRole("combobox", { name: label });
    await userEvent.type(search, "bl");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Blake Member" }));
    await userEvent.clear(search);
    await userEvent.type(search, "dan{Enter}");
    // Long enough for a request it sent to have arrived.
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(sent).toEqual([]);
    expect(dialog).toBeInTheDocument();
    expect(search).toHaveValue("dan");
  });

  it("asks for a replacement in the same dialog when the last Team owner leaves, from the header (#391)", async () => {
    const removed: { accountId: string | undefined; search: string }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.searchMembers({ accounts: [account(blake)] }),
      handlers.removeTeamMember((r, p) => {
        removed.push({ accountId: p.accountId, search: new URL(r.url).search });
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    // Your own row is marked, and has no way to leave: that's in the header.
    const own = await screen.findByRole("row", { name: /Avery Operator/ });
    expect(within(own).getByText("You")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "More actions for Avery Operator" }),
    ).not.toBeInTheDocument();
    expect(within(own).queryByRole("button", { name: /Leave/ })).not.toBeInTheDocument();
    const leave = screen.getByRole("button", { name: "Leave Team…" });
    await userEvent.click(leave);

    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    // Avery is an Organization admin.
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stop being a Team owner of the Payments Team, and stop getting its email. As an Organization admin, you can still manage it, and add yourself back.",
    );
    expect(
      within(dialog).getByText(/ Or delete the Team instead, with Delete Team…\.$/),
    ).toBeInTheDocument();
    const confirm = within(dialog).getByRole("button", { name: "Leave Team" });
    expect(confirm).toHaveClass("bg-danger");
    expect(confirm).toBeDisabled();
    await userEvent.type(
      within(dialog).getByRole("combobox", { name: "Replacement Team owner" }),
      "bl",
    );
    await userEvent.click(await within(dialog).findByRole("option", { name: "Blake Member" }));
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(removed).toEqual([{ accountId: avery.id, search: `?replacementOwnerId=${blake.id}` }]);
    });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    const toast = await toasts();
    expect(toast).toHaveTextContent("You left the Payments Team.");
    expect(toast).toHaveTextContent("Blake Member is a Team owner now.");
    // As the Team still says Avery is on it, Leave Team… is there to go back to.
    expect(leave).toHaveFocus();
  });

  it("puts Leave Team… after the primary for a Team owner, and leaves nothing on a non-member admin's header (#391)", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team({ ...payments, owners: [avery, dana] }),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "owner")] }),
      ...teamPageExtras(),
    );
    const { unmount } = renderApp(`/o/contoso/teams/${payments.id}`);
    await screen.findByRole("button", { name: "Leave Team…" });
    const header = headerActions();
    expect(header).toEqual(["Add a member", "Leave Team…", "Subscribe", "Delete Team…"]);
    unmount();

    // An Organization admin who isn't on the Team manages it, and has no Leave Team….
    server.use(
      handlers.team({ ...payments, owners: [dana], myRole: null, canManage: true }),
      handlers.teamMembers({ members: [teamMember(dana, "owner")] }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await screen.findByRole("button", { name: "Delete Team…" });
    expect(headerActions()).toEqual(["Add a member", "Subscribe", "Delete Team…"]);
  });

  /** The page header's buttons and links, in order, by what they show. */
  function headerActions(): string[] {
    const header = screen.getByRole("heading", { level: 1 }).closest("header");
    if (!header) throw new Error("no page header");
    return [...header.querySelectorAll("button, a[href]")].map((el) => el.textContent.trim());
  }

  it("says how many Team owners remain as one of several leaves, and Stay on the Team sends nothing (#391)", async () => {
    const removed: (string | undefined)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization({ ...contoso, role: "member" }),
      handlers.team({ ...payments, owners: [avery, dana, blake] }),
      handlers.teamMembers({
        members: [
          teamMember(avery, "owner"),
          teamMember(blake, "owner"),
          teamMember(dana, "owner"),
        ],
      }),
      handlers.removeTeamMember((_, p) => {
        removed.push(p.accountId);
      }),
      ...teamPageExtras(),
    );
    const { unmount } = renderApp(`/o/contoso/teams/${payments.id}`);
    const leave = await screen.findByRole("button", { name: "Leave Team…" });
    await userEvent.click(leave);
    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stop being a Team owner of the Payments Team, and stop getting its email. 2 Team owners remain. To come back, send a Membership request.",
    );
    expect(within(dialog).queryByRole("combobox")).not.toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Stay on the Team" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(leave).toHaveFocus();
    await settle();
    expect(removed).toEqual([]);

    unmount();

    // With one other, it says so in the singular.
    server.use(handlers.team({ ...payments, owners: [avery, dana] }));
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Leave Team…" }));
    expect(
      await screen.findByRole("dialog", { name: "Leave the Team Payments" }),
    ).toHaveAccessibleDescription(/ 1 Team owner remains\. /);
  });

  it("removes a Team member after confirming, with no replacement needed", async () => {
    const removed: (string | undefined)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.removeTeamMember((_, p) => {
        removed.push(p.accountId);
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Dana Invitee" }),
    );
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove Dana Invitee?" });
    expect(dialog).toHaveAccessibleDescription(
      "Dana Invitee leaves the Payments Team. You can add them back.",
    );
    expect(within(dialog).queryByRole("combobox")).not.toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Dana Invitee" }));
    await waitFor(() => {
      expect(removed).toEqual([dana.id]);
    });
  });

  it("keeps the remove dialog open while removing, and shows why it failed", async () => {
    const removed: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      http.delete("*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId", async ({ params }) => {
        removed.push(String(params.accountId));
        await new Promise((resolve) => setTimeout(resolve, 50));
        return HttpResponse.json(
          { code: "conflict", message: "Dana Invitee left the Organization. Reload the page." },
          { status: 409 },
        );
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Dana Invitee" }),
    );
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove Dana Invitee?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Dana Invitee" }));
    // Escape while it's being sent leaves the dialog, to say how it ends.
    await userEvent.keyboard("{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Dana Invitee left the Organization. Reload the page.",
    );
    expect(removed).toEqual([dana.id]);
  });

  it("lets a Team member who can't manage the Team leave it, from the header's last action (#391)", async () => {
    const removed: (string | undefined)[] = [];
    const member = { ...payments, owners: [dana], myRole: "member" as const, canManage: false };
    server.use(
      handlers.getMe(testMeWithOrgs),
      // An Organization admin could manage it.
      handlers.getOrganization({ ...contoso, role: "member" }),
      handlers.team(member),
      handlers.teamMembers({ members: [teamMember(dana, "owner"), teamMember(avery, "member")] }),
      handlers.removeTeamMember((_, p) => {
        removed.push(p.accountId);
        // Avery is off the Team now.
        server.use(handlers.team({ ...member, memberCount: 1, myRole: null }));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    expect(await screen.findByText("Dana Invitee")).toBeInTheDocument();
    // No row has an action, nor a column for them, and nothing changes Team roles.
    expect(screen.queryByRole("button", { name: /^Make / })).not.toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Actions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a member" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
    // Leaving is the last action, as the one that removes something of yours.
    expect(headerActions()).toEqual(["Subscribe", "Leave Team…"]);
    await userEvent.click(screen.getByRole("button", { name: "Leave Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stop getting the Payments Team’s email, and can’t manage its app registrations. To come back, send a Membership request.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Leave Team" }));
    await waitFor(() => {
      expect(removed).toEqual([avery.id]);
    });
    expect(await toasts()).toHaveTextContent("You left the Payments Team.");
    // The page stays, as a non-member's, with focus on its title, as the
    // button it came from has gone.
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Leave Team…" })).not.toBeInTheDocument();
    });
    expect(screen.getByRole("heading", { level: 1, name: "Payments" })).toHaveFocus();
    expect(screen.getByRole("table", { name: "Team owners of Payments" })).toBeInTheDocument();
  });

  /** Holds the Team digest's reload, which a change waits for, until the function it returns is called. */
  function holdDigest() {
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", async () => {
        await held;
        return HttpResponse.json(paymentsDigest);
      }),
    );
    return release;
  }

  it("keeps Leave Team… open while it's sent, though a reload says you've left and its button has gone (#391)", async () => {
    const member = { ...payments, owners: [dana], myRole: "member" as const, canManage: false };
    let release: () => void = () => undefined;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization({ ...contoso, role: "member" }),
      handlers.team(member),
      handlers.teamMembers({ members: [teamMember(dana, "owner"), teamMember(avery, "member")] }),
      handlers.removeTeamMember(() => {
        // The Team reloads at once, without Avery; the digest, late.
        server.use(handlers.team({ ...member, memberCount: 1, myRole: null }));
        release = holdDigest();
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Leave Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    const verb = within(dialog).getByRole("button", { name: "Leave Team" });
    await userEvent.click(verb);
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Leave Team…" })).not.toBeInTheDocument();
    });
    // Still sending, so still there, with its words.
    await settle();
    expect(dialog).toBeInTheDocument();
    expect(verb).toHaveAttribute("aria-busy", "true");
    expect(dialog).toHaveAccessibleDescription(/^You’ll stop getting the Payments Team’s email/);
    release();
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("You left the Payments Team.");
    expect(screen.getByRole("heading", { level: 1, name: "Payments" })).toHaveFocus();
  });

  it("keeps the remove dialog open while it's sent, though the row has gone (#391)", async () => {
    let release: () => void = () => undefined;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.removeTeamMember(() => {
        server.use(handlers.teamMembers({ members: [teamMember(avery, "owner")] }));
        release = holdDigest();
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Dana Invitee" }),
    );
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove Dana Invitee?" });
    const verb = within(dialog).getByRole("button", { name: "Remove Dana Invitee" });
    await userEvent.click(verb);
    await waitFor(() => {
      expect(screen.queryByRole("row", { name: /Dana Invitee/ })).not.toBeInTheDocument();
    });
    await settle();
    expect(dialog).toBeInTheDocument();
    expect(verb).toHaveAttribute("aria-busy", "true");
    release();
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    // The row's ⋯ has gone with it, so focus goes to the Members panel.
    expect(screen.getByRole("tabpanel", { name: /^Members/ })).toHaveFocus();
  });

  it("adds a member found by searching, from the Add a member dialog", async () => {
    const added: unknown[] = [];
    const searches: (string | null)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({ accounts: [account(avery), account(dana)] }, (r) => {
        searches.push(new URL(r.url).searchParams.get("q"));
      }),
      handlers.addTeamMember(teamMember(dana, "owner"), (r) => {
        void r.json().then((b: unknown) => added.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const member = within(dialog).getByRole("combobox", { name: "Organization member" });
    const add = within(dialog).getByRole("button", { name: "Add to Team" });
    expect(add).toBeDisabled();
    await userEvent.type(member, "  in  ");
    const results = await within(dialog).findByRole("listbox", { name: "Organization member" });
    await within(results).findByRole("option", { name: "Dana Invitee" });
    // Spaces at either end don't count.
    expect(searches.at(-1)).toBe("in");
    // Avery is on the Team already.
    expect(within(results).queryByRole("option", { name: "Avery Operator" })).toBeNull();
    await userEvent.click(within(results).getByRole("option", { name: "Dana Invitee" }));
    await userEvent.selectOptions(
      within(dialog).getByRole("combobox", { name: "Team role" }),
      "Team owner",
    );
    await userEvent.click(add);
    await waitFor(() => {
      expect(added).toEqual([{ accountId: dana.id, role: "owner" }]);
    });
    expect(await screen.findByText("Added Dana Invitee to the Payments Team.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("picks a member found by searching with the arrow keys and Enter", async () => {
    const added: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({
        accounts: [account(blake), { ...account(dana), email: "dana@fabrikam.example" }],
      }),
      handlers.addTeamMember(teamMember(dana, "member"), (r) => {
        void r.json().then((b: unknown) => added.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const box = within(dialog).getByRole("combobox", { name: "Organization member" });
    expect(box).toHaveAttribute("aria-expanded", "false");
    await userEvent.type(box, "in");
    const results = await within(dialog).findByRole("listbox", { name: "Organization member" });
    const [blakeOption, danaOption] = await within(results).findAllByRole("option");
    expect(box).toHaveAttribute("aria-expanded", "true");
    expect(box).toHaveAttribute("aria-controls", results.id);
    // Each result shows the member's email, where they have one.
    expect(danaOption).toHaveAccessibleName("Dana Invitee dana@fabrikam.example");
    expect(within(dialog).getByText("2 members match.")).toBeInTheDocument();

    // Focus stays in the box; the arrow keys move the highlight.
    await userEvent.keyboard("{ArrowDown}");
    expect(box).toHaveFocus();
    expect(box).toHaveAttribute("aria-activedescendant", blakeOption?.id);
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    expect(box).toHaveAttribute("aria-activedescendant", danaOption?.id);
    await userEvent.keyboard("{ArrowUp}{ArrowDown}");
    // Enter picks the highlighted member, and doesn't submit the form.
    await userEvent.keyboard("{Enter}");
    expect(danaOption).toHaveAttribute("aria-selected", "true");
    expect(blakeOption).toHaveAttribute("aria-selected", "false");
    expect(added).toEqual([]);

    await userEvent.click(within(dialog).getByRole("button", { name: "Add to Team" }));
    await waitFor(() => {
      expect(added).toEqual([{ accountId: dana.id, role: "member" }]);
    });
  });

  // Most browsers mark an Enter that confirms IME composition, as for
  // Japanese; Safari sends it with keyCode 229 instead.
  it.each([
    ["isComposing", { isComposing: true }],
    ["keyCode 229", { keyCode: 229 }],
  ])("doesn't pick on an Enter that confirms IME composition (%s)", async (_, init) => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({ accounts: [account(blake), account(dana)] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const box = within(dialog).getByRole("combobox", { name: "Organization member" });
    await userEvent.type(box, "in");
    const option = await within(dialog).findByRole("option", { name: "Blake Member" });
    await userEvent.keyboard("{ArrowDown}");
    expect(box).toHaveAttribute("aria-activedescendant", option.id);
    fireEvent.keyDown(box, { key: "Enter", ...init });
    // Only the pick is under test: fireEvent never submits a form, and the
    // userEvent "{Enter}" tests cover sending.
    expect(option).toHaveAttribute("aria-selected", "false");
  });

  it("closes member search's results with Escape, then clears it, before closing the dialog", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({ accounts: [account(blake), account(dana)] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const box = within(dialog).getByRole("combobox", { name: "Organization member" });
    expect(box).toHaveAttribute("maxlength", "200");
    await userEvent.type(box, "in");
    await within(dialog).findByRole("listbox", { name: "Organization member" });
    await userEvent.keyboard("{ArrowDown}");
    expect(box).toHaveAttribute("aria-activedescendant");

    // The first Escape closes the list, and only the list.
    await userEvent.keyboard("{Escape}");
    expect(box).toHaveAttribute("aria-expanded", "false");
    expect(box).not.toHaveAttribute("aria-activedescendant");
    expect(within(dialog).queryByRole("listbox", { name: "Organization member" })).toBeNull();
    expect(box).toHaveValue("in");
    expect(box).toHaveFocus();
    expect(dialog).toBeInTheDocument();

    // An arrow key opens it again.
    await userEvent.keyboard("{ArrowDown}");
    expect(box).toHaveAttribute("aria-expanded", "true");
    await userEvent.keyboard("{Escape}");

    // The second clears the search.
    await userEvent.keyboard("{Escape}");
    expect(box).toHaveValue("");
    expect(box).toHaveFocus();
    expect(
      screen.getByRole("dialog", { name: "Add a member to the Payments Team" }),
    ).toBeInTheDocument();

    // Then Escape is the dialog's again.
    await userEvent.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  });

  it("says who owns the Team and when it was created, naming at most three", async () => {
    const owner = (displayName: string, i: number) => ({
      id: `b0b0b0b0-0000-4000-8000-00000000000${String(i)}`,
      displayName,
    });
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team({
        ...payments,
        owners: ["Avery", "Blake", "Dana", "Emery", "Frances"].map(owner),
      }),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const line = await screen.findByText(/^Team owners: Avery, Blake, Dana and 2 more · created/);
    expect(line.querySelector("time")).toHaveAttribute("datetime", payments.createdAt);
  });

  it("deletes the Team only once its name is typed", async () => {
    const deleted: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teams({ teams: [] }),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.deleteTeam((r) => {
        void r.json().then((b: unknown) => deleted.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Delete Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete the Payments Team?" });
    const name = within(dialog).getByRole("textbox", { name: "Team name" });
    const confirm = within(dialog).getByRole("button", { name: "Delete Team" });
    expect(confirm).toBeDisabled();
    await userEvent.type(name, "payments");
    expect(confirm).toBeDisabled();
    // Enter doesn't get round it either.
    await userEvent.type(name, "{Enter}");
    expect(deleted).toEqual([]);

    await userEvent.clear(name);
    await userEvent.type(name, "Payments");
    expect(confirm).toBeEnabled();
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(window.location.pathname).toBe("/o/contoso/teams");
    });
    expect(deleted).toEqual([{ confirmName: "Payments" }]);
  });

  it("keeps the delete dialog open while deleting, and shows why it failed", async () => {
    const { attempts, refuse } = refusedLater("post", "*/api/v1/orgs/contoso/teams/:teamId/delete");
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Delete Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete the Payments Team?" });
    const name = within(dialog).getByRole("textbox", { name: "Team name" });
    await userEvent.type(name, "Payments{Enter}");
    await waitFor(() => {
      expect(attempts).toHaveLength(1);
    });
    // Nothing closes it, or sends a second one.
    await userEvent.type(name, "{Enter}{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toBeDisabled();

    refuse();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Reload and try again.");
    expect(name).toHaveValue("Payments");
    expect(attempts).toHaveLength(1);

    // Cancel forgets the error and what was typed.
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await userEvent.click(screen.getByRole("button", { name: "Delete Team…" }));
    const again = await screen.findByRole("dialog", { name: "Delete the Payments Team?" });
    expect(within(again).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(again).getByRole("textbox", { name: "Team name" })).toHaveValue("");
  });

  it("has local tabs with counts, aria-controls and arrow keys", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.entraTenants({ entraTenants: [] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const members = await screen.findByRole("tab", { name: "Members, 2" });
    expect(members).toHaveAttribute("aria-selected", "true");
    for (const tab of screen.getAllByRole("tab")) {
      const panel = document.getElementById(tab.getAttribute("aria-controls") ?? "");
      expect(panel).toHaveAttribute("role", "tabpanel");
    }

    members.focus();
    await userEvent.keyboard("{ArrowRight}");
    const apps = screen.getByRole("tab", { name: /^App registrations/ });
    expect(apps).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    expect(apps).toHaveAttribute("aria-selected", "true");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^0 app registrations$/);
    });
    expectMasterListLink();
  });

  /** The link to the Team's app registrations, beside their count and not part of it. */
  function expectMasterListLink() {
    const panel = screen.getByRole("tabpanel", { name: /^App registrations/ });
    const link = within(panel).getByRole("link", { name: "Open in the master list" });
    const href = new URL(link.getAttribute("href") ?? "", window.location.origin);
    expect(href.pathname).toBe("/o/contoso/app-registrations");
    expect([...href.searchParams]).toEqual([["teamId", payments.id]]);
    expect(within(panel).getByRole("status")).not.toContainElement(link);
  }

  it("links to the master list though the Team's app registrations fail to load", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.entraTenants({ entraTenants: [] }),
      ...teamPageExtras(),
    );
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/app-registrations", () =>
        HttpResponse.json(
          { code: "organization_role_required", message: "You can’t list them." },
          { status: 403 },
        ),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}?tab=app-registrations`);
    const panel = await screen.findByRole("tabpanel", { name: /^App registrations/ });
    expect(await within(panel).findByText("You can’t list them.")).toBeVisible();
    expect(within(panel).getByRole("status")).toBeEmptyDOMElement();
    expectMasterListLink();
  });

  /** Serves Payments' Team page, with its counts from the handler given. */
  function serveTeamPage(counts: Parameters<typeof server.use>[number]) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.entraTenants({ entraTenants: [] }),
      ...teamPageExtras(),
    );
    // Used last, so it comes first.
    server.use(counts);
  }

  /** What an element shows on screen, leaving out what only screen readers get. */
  function visibleText(el: Element | null): string {
    if (!el) return "";
    const copy = el.cloneNode(true) as HTMLElement;
    for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
    return copy.textContent;
  }

  /** The Team page's At a glance, as term and value pairs as they show, once its counts load. */
  async function atAGlance() {
    const card = await screen.findByRole("region", { name: "At a glance" });
    await waitFor(() => {
      expect(within(card).queryByText("Loading…")).toBeNull();
    });
    return {
      card,
      rows: within(card)
        .getAllByRole("term")
        .map((dt) => [dt.textContent, visibleText(dt.nextElementSibling)]),
    };
  }

  it("shows the Team in numbers, from one count of its own", async () => {
    const asked: URLSearchParams[] = [];
    serveTeamPage(
      handlers.appRegistrationSummary(
        summary({
          clientSecrets: {
            total: 73,
            expiredUnmanaged: 14,
            expiringUnmanaged: 3,
            active: 25,
            unmanagedActive: 20,
            exemptActive: 3,
            superseded: 2,
          },
          appRegistrations: {
            total: 27,
            partiallyManaged: 6,
            withExpiredUnmanaged: 9,
            withExpiringUnmanaged: 2,
            withSuperseded: 1,
            withRotating: 3,
          },
          rotationBindings: { total: 5, rotating: 4 },
        }),
        (r) => asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);

    const { card, rows } = await atAGlance();
    expect(rows).toEqual([
      ["Members", "2"],
      ["Claimed app registrations", "27"],
      ["Partially managed", "6"],
      ["Expired, unmanaged", "14 · 19%"],
      ["Expiring in 30 days, unmanaged", "3 · 12%"],
      ["Unmanaged client secrets", "20 · 80%"],
      ["Exempt client secrets", "3"],
      ["Rotating in 30 days", "4"],
      ["Superseded, still working", "2"],
      ["Created", expect.any(String)],
    ]);
    expect(asked.map(String)).toEqual([`teamId=${payments.id}&expiringWithinDays=30`]);

    // Coverage, so uncoloured, linking to the list of them.
    const partial = within(card).getByRole("link", {
      name: "6 app registrations Partially managed, of 27 claimed",
    });
    const exempt = within(card).getByRole("link", { name: "3 exempt client secrets" });
    expect(exempt).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&hasExemptClientSecrets=true`,
    );
    expect(partial).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&management=%5B%22partially_managed%22%5D`,
    );
    expect(partial.querySelector("svg")).toBeNull();

    // 14 of 73 is 19%: Many, in red with the octagon, and the words say so too.
    const expired = within(card).getByRole("link", {
      name: /^14 expired unmanaged client secrets/,
    });
    expect(expired).toHaveAccessibleName(
      "14 expired unmanaged client secrets, 19% of 73, many, on 9 app registrations",
    );
    expect(expired).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&hasExpiredUnmanagedClientSecrets=true`,
    );
    expect(expired.querySelector(".text-danger-soft-fg, .bg-danger-soft")).not.toBeNull();
    // 3 of the 25 active is 12%: Many too, though 3 of all 73 isn't.
    const expiring = within(card).getByRole("link", {
      name: /^3 unmanaged client secrets expiring within 30 days/,
    });
    expect(expiring).toHaveAccessibleName(
      "3 unmanaged client secrets expiring within 30 days, 12% of 25 active, many, on 2 app registrations",
    );
    expect(expiring.querySelector(".text-danger-soft-fg, .bg-danger-soft")).not.toBeNull();
    expect(expiring).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&unmanagedExpiringWithinDays=30&sort=nextExpiry`,
    );
  });

  it("links what Lookout rotates itself to its lists, uncoloured", async () => {
    serveTeamPage(
      handlers.appRegistrationSummary(
        summary({
          clientSecrets: { superseded: 1 },
          appRegistrations: { withSuperseded: 1, withRotating: 3 },
          rotationBindings: { total: 5, rotating: 4 },
        }),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const { card } = await atAGlance();
    const rotating = within(card).getByRole("link", {
      name: "4 Rotation bindings rotating within 30 days, on 3 app registrations",
    });
    expect(rotating).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&rotatingWithinDays=30`,
    );
    const superseded = within(card).getByRole("link", {
      name: "1 superseded client secret still working, on 1 app registration",
    });
    expect(superseded).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations?teamId=${payments.id}&hasSupersededClientSecrets=true`,
    );
    for (const link of [rotating, superseded]) expect(link.querySelector("svg")).toBeNull();
  });

  it("shows a Team with nothing expired as a plain 0", async () => {
    serveTeamPage(
      handlers.appRegistrationSummary(
        summary({ clientSecrets: { total: 44 }, appRegistrations: { total: 18 } }),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const { card, rows } = await atAGlance();
    expect(rows.slice(1, 9)).toEqual([
      ["Claimed app registrations", "18"],
      ["Partially managed", "0"],
      ["Expired, unmanaged", "0"],
      ["Expiring in 30 days, unmanaged", "0"],
      ["Unmanaged client secrets", "0"],
      ["Exempt client secrets", "0"],
      ["Rotating in 30 days", "0"],
      ["Superseded, still working", "0"],
    ]);
    expect(within(card).queryByRole("link")).toBeNull();
  });

  it("shows a dash for each count it couldn't get", async () => {
    serveTeamPage(
      http.get("*/api/v1/orgs/:orgSlug/app-registration-summary", () =>
        HttpResponse.json(
          { code: "bad_request", message: "That Team isn't valid." },
          { status: 400 },
        ),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const { card, rows } = await atAGlance();
    expect(rows.slice(1, 9).map(([, value]) => value)).toEqual([
      "–",
      "–",
      "–",
      "–",
      "–",
      "–",
      "–",
      "–",
    ]);
    expect(within(card).getAllByText("Couldn’t count them")).toHaveLength(8);
  });

  it("keeps a member's page, and an open dialog, when a reload fails, and gives way once they've gone", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.member({ member: orgMember(blake, "member"), teams: [] }),
    );
    const { queryClient } = renderApp(`/o/contoso/members/${blake.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Remove from Organization…" }));
    const dialog = screen.getByRole("dialog");
    const reload = () =>
      act(() =>
        queryClient.refetchQueries({ queryKey: memberQuery("contoso", blake.id).queryKey }),
      );

    server.use(handlers.memberError(500, "internal", "They couldn’t be reloaded."));
    await reload();
    expect(await screen.findByText("They couldn’t be reloaded.")).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "Blake Member", hidden: true }),
    ).toBeInTheDocument();
    expect(dialog).toBeInTheDocument();

    server.use(handlers.memberError(404, "not_found", "There’s no such member."));
    await reload();
    expect(await screen.findByRole("heading", { name: "Member not found" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("previews a Team ownership transfer, then applies it", async () => {
    const transfer: OwnershipTransfer = {
      source: blake,
      target: dana,
      removeSource: true,
      teams: [{ team: { id: payments.id, name: "Payments" }, target: "added", source: "removed" }],
    };
    const previews: string[] = [];
    const applied: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.searchMembers(everyone),
      handlers.member({
        member: orgMember(blake, "member"),
        teams: [
          { team: { id: payments.id, name: "Payments" }, role: "owner", lastTeamOwner: true },
        ],
      }),
      handlers.previewOwnershipTransfer(transfer, (r) => {
        previews.push(new URL(r.url).search);
      }),
      handlers.transferOwnership(transfer, (r) => {
        void r.json().then((b: unknown) => applied.push(b));
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    expect(await screen.findByRole("heading", { name: "Blake Member" })).toBeInTheDocument();
    expect(screen.getByText("Last Team owner")).toBeInTheDocument();

    await userEvent.type(screen.getByRole("combobox", { name: "New Team owner" }), "in");
    const results = await screen.findByRole("listbox", { name: "New Team owner" });
    await within(results).findByRole("option", { name: "Dana Invitee" });
    // Blake can't take over from himself.
    expect(within(results).queryByRole("option", { name: "Blake Member" })).toBeNull();
    await userEvent.click(within(results).getByRole("option", { name: "Dana Invitee" }));
    await userEvent.click(
      screen.getByRole("checkbox", { name: "Remove Blake Member from those Teams" }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(
      await screen.findByText("Dana Invitee joins as Team owner; Blake Member leaves the Team"),
    ).toBeInTheDocument();
    expect(previews).toEqual([`?targetAccountId=${dana.id}&removeSource=true`]);
    expect(applied).toEqual([]);

    await userEvent.click(screen.getByRole("button", { name: "Transfer ownership" }));
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Transferred Team ownership of 1 Team to Dana Invitee.",
    );
    expect(applied).toEqual([
      { targetAccountId: dana.id, removeSource: true, teamIds: [payments.id] },
    ]);
  });

  it("previews nothing on Enter in the search, with another name half typed over who's picked", async () => {
    const previews: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.searchMembers(everyone),
      handlers.member({ member: orgMember(blake, "member"), teams: [] }),
      http.get("*/api/v1/orgs/contoso/members/:accountId/ownership-transfer", ({ request }) => {
        previews.push(request.url);
        return new HttpResponse(null, { status: 409 });
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    const search = await screen.findByRole("combobox", { name: "New Team owner" });
    await userEvent.type(search, "av");
    await userEvent.click(await screen.findByRole("option", { name: "Avery Operator" }));
    await userEvent.clear(search);
    await userEvent.type(search, "dan{Enter}");
    // Long enough for a request it sent to have arrived.
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(previews).toEqual([]);
  });

  it("names a replacement for each Team when removing its last Team owner", async () => {
    const removed: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.searchMembers(everyone),
      // What removing refreshes before it goes back to the members, and
      // what the Members page then loads.
      ...handlers.requests(),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.members({ members: [orgMember(avery, "admin"), orgMember(dana, "member")] }),
      handlers.invitations({ invitations: [] }),
      handlers.member({
        member: orgMember(blake, "member"),
        teams: [
          { team: { id: payments.id, name: "Payments" }, role: "owner", lastTeamOwner: true },
        ],
      }),
      handlers.removeMember((r) => {
        removed.push(new URL(r.url).search);
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    const trigger = await screen.findByRole("button", { name: "Remove from Organization…" });
    await userEvent.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: "Remove Blake Member?" });
    const remove = within(dialog).getByRole("button", { name: "Remove Blake Member" });
    expect(remove).toBeDisabled();
    await userEvent.type(screen.getByRole("combobox", { name: "Team owner of Payments" }), "av");
    await userEvent.click(await screen.findByRole("option", { name: "Avery Operator" }));
    expect(removed).toEqual([]);
    await userEvent.click(remove);
    await waitFor(() => {
      expect(removed).toEqual([
        `?replacementOwner=${encodeURIComponent(`${payments.id}:${avery.id}`)}`,
      ]);
    });
    // It then goes back to the members, before the next test starts.
    await waitFor(() => {
      expect(window.location.pathname).toBe("/o/contoso/members");
    });
  });

  it("asks for nothing but a confirmation when no Team needs a Team owner", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.member({ member: orgMember(blake, "member"), teams: [] }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Remove from Organization…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove Blake Member?" });
    expect(within(dialog).queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Remove Blake Member" })).toBeEnabled();
    // Its title and consequence, then its buttons, with no empty body
    // between, inside the part of it that scrolls.
    expect(dialog.children).toHaveLength(1);
    expect(dialog.firstElementChild?.children).toHaveLength(2);
  });

  it("removes nobody on Enter in the search, nor twice, and shows why it failed", async () => {
    const { attempts, refuse } = refusedLater("delete", "*/api/v1/orgs/contoso/members/:accountId");
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.searchMembers(everyone),
      handlers.member({
        member: orgMember(blake, "member"),
        teams: [
          { team: { id: payments.id, name: "Payments" }, role: "owner", lastTeamOwner: true },
        ],
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    const trigger = await screen.findByRole("button", { name: "Remove from Organization…" });
    await userEvent.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: "Remove Blake Member?" });
    const search = within(dialog).getByRole("combobox", { name: "Team owner of Payments" });
    const verb = within(dialog).getByRole("button", { name: "Remove Blake Member" });
    await userEvent.type(search, "av");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Avery Operator" }));
    // Another name half typed, with Avery still picked.
    await userEvent.clear(search);
    await userEvent.type(search, "dan{Enter}");
    expect(verb).toBeEnabled();
    expect(attempts).toEqual([]);

    await userEvent.click(verb);
    await waitFor(() => {
      expect(attempts).toHaveLength(1);
    });
    // Nothing closes it, or sends a second one.
    expect(verb).toHaveFocus();
    await userEvent.keyboard("{Enter}{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toBeDisabled();

    refuse();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Reload and try again.");
    expect(attempts).toHaveLength(1);

    // Cancel forgets the error and who was picked.
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(trigger).toHaveFocus();
    await userEvent.click(trigger);
    const again = await screen.findByRole("dialog", { name: "Remove Blake Member?" });
    expect(within(again).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(again).getByRole("button", { name: "Remove Blake Member" })).toBeDisabled();
  });
});

// Only Organization admins can list every member (ADR-0012). Avery is a
// plain member of Fabrikam, so these pages never ask for the member list,
// and any request without a handler fails the test.
describe("Teams for members who aren't Organization admins", () => {
  it("lets a Team owner add a member found by searching", async () => {
    const added: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({ accounts: [account(dana)] }),
      handlers.addTeamMember(teamMember(dana, "member"), (r) => {
        void r.json().then((b: unknown) => added.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    // Last sign-ins are for Organization admins. A Team owner selects rows,
    // to remove them in bulk, from the box column, first.
    const members = await screen.findByRole("table", { name: "Members of Payments" });
    expect(
      within(members)
        .getAllByRole("columnheader")
        .map((c) => c.textContent),
    ).toEqual(["Select", "Name", "Team role", "Actions"]);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    await userEvent.type(
      within(dialog).getByRole("combobox", { name: "Organization member" }),
      "da",
    );
    await userEvent.click(await within(dialog).findByRole("option", { name: "Dana Invitee" }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Add to Team" }));
    await waitFor(() => {
      expect(added).toEqual([{ accountId: dana.id, role: "member" }]);
    });
    // Nor is the member directory in the sidebar.
    expect(
      screen.getByRole("navigation", { name: "Organization" }).querySelector('a[href$="/members"]'),
    ).toBeNull();
  });

  it("shows someone outside the Team only its Team owners", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team({ ...payments, owners: [blake], myRole: null, canManage: false }),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    const owners = await screen.findByRole("table", { name: "Team owners of Payments" });
    expect(within(owners).getAllByRole("cell").length).toBe(1);
    expect(within(owners).getByRole("cell", { name: "Blake Member" })).toBeInTheDocument();
    expect(
      screen.getByText(
        "Only this Team’s members and Organization admins can see who’s on it. Ask one of its Team owners to add you, or request to join.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a member" })).not.toBeInTheDocument();
  });

  // Each Account may search members only about 30 times a minute.
  it("searches once typing stops, and only with 2 characters or more", async () => {
    const searches: (string | null)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembers({ accounts: [account(dana)] }, (r) => {
        searches.push(new URL(r.url).searchParams.get("q"));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const box = within(dialog).getByRole("combobox", { name: "Organization member" });

    // One character isn't enough to search.
    await userEvent.type(box, "d");
    await new Promise((resolve) => setTimeout(resolve, 500));
    expect(searches).toEqual([]);

    // Typing the rest sends one search, once typing stops.
    await userEvent.type(box, "ana invitee");
    await within(dialog).findByRole("option", { name: "Dana Invitee" });
    expect(searches).toEqual(["dana invitee"]);
  });

  it("says how long to wait once member search is rate-limited", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.searchMembersRateLimited(7),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Add a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a member to the Payments Team" });
    const box = within(dialog).getByRole("combobox", { name: "Organization member" });
    await userEvent.type(box, "da");
    // An alert, so a screen reader says it as it appears.
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "You’ve searched a lot in a short time. Wait 7 seconds, then change the search to try again. Typing more of a name finds people in fewer searches.",
    );
    // There's nothing to pick, so nothing to add.
    expect(box).toHaveAttribute("aria-expanded", "false");
    expect(within(dialog).queryByRole("listbox", { name: "Organization member" })).toBeNull();
    expect(within(dialog).getByRole("button", { name: "Add to Team" })).toBeDisabled();
  });
});

// Changing someone's Team role is an action, not a setting: it asks first in
// a dialog, sends nothing until its verb is pressed, and says it's done in a
// toast (#388, D11).
describe("A Team role change", () => {
  /**
   * Opens Payments with members, recording each Team role PUT's body. The
   * PUT answers with what fail says, or else 200, after a short wait, so a
   * second press of the verb would land while the first is out.
   */
  function openTeam(members: TeamMember[], fail?: string, orgRole: "admin" | "member" = "admin") {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization({ ...contoso, role: orgRole }),
      handlers.team({
        ...payments,
        owners: members.filter((m) => m.role === "owner").map((m) => m.account),
      }),
      handlers.teamMembers({ members }),
      http.put(
        "*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId/role",
        async ({ request }) => {
          const body = (await request.json()) as { role: TeamMember["role"] };
          sent.push(body);
          await new Promise((resolve) => setTimeout(resolve, 50));
          if (fail !== undefined) {
            return HttpResponse.json({ code: "conflict", message: fail }, { status: 409 });
          }
          return HttpResponse.json(teamMember(dana, body.role));
        },
      ),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    return sent;
  }

  it("asks before making someone a Team owner, and Cancel or Escape sends nothing", async () => {
    const sent = openTeam([teamMember(avery, "owner"), teamMember(dana, "member")]);
    const button = await screen.findByRole("button", { name: "Make Team owner: Dana Invitee" });

    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", {
      name: "Make Dana Invitee a Team owner of Payments?",
    });
    expect(dialog).toHaveAccessibleDescription(
      "As a Team owner, Dana Invitee can manage the Payments Team’s members, claim and release app registrations for it, and configure their rotation.",
    );
    // Nobody needs replacing.
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(button).toHaveFocus();

    await userEvent.click(button);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(button).toHaveFocus();

    await settle();
    expect(sent).toEqual([]);
    expect(screen.queryByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it.each([
    {
      change: "makes someone a Team owner",
      from: "member",
      to: "owner",
      trigger: "Make Team owner: Dana Invitee",
      title: "Make Dana Invitee a Team owner of Payments?",
      verb: "Make Dana Invitee a Team owner",
      then: "Make Team member: Dana Invitee",
      toast: "Made Dana Invitee a Team owner of the Payments Team.",
    },
    {
      change: "makes a Team owner a Team member",
      from: "owner",
      to: "member",
      trigger: "Make Team member: Dana Invitee",
      title: "Make Dana Invitee a Team member of Payments?",
      verb: "Make Dana Invitee a Team member",
      then: "Make Team owner: Dana Invitee",
      toast: "Made Dana Invitee a Team member of the Payments Team.",
    },
  ] as const)(
    "$change with one request once it's confirmed, and says so",
    async ({ from, to, trigger, title, verb, then, toast }) => {
      const sent = openTeam([teamMember(avery, "owner"), teamMember(dana, from)]);
      await userEvent.click(await screen.findByRole("button", { name: trigger }));
      const dialog = screen.getByRole("dialog", { name: title });
      expect(sent).toEqual([]);
      // What the page reloads once it's done.
      server.use(
        handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, to)] }),
      );
      // A second press, while the first is out, sends nothing more.
      await userEvent.dblClick(within(dialog).getByRole("button", { name: verb }));
      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      expect(await toasts()).toHaveTextContent(toast);
      // Focus goes back to the row's button, which now does the opposite.
      expect(await screen.findByRole("button", { name: then })).toHaveFocus();
      await settle();
      expect(sent).toEqual([{ role: to }]);
    },
  );

  it("shows a failure in the dialog, which stays open, with no toast", async () => {
    const sent = openTeam(
      [teamMember(avery, "owner"), teamMember(dana, "member")],
      "Dana Invitee left the Organization. Reload the page.",
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team owner: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee a Team owner" }),
    );
    // Escape while it's being sent leaves the dialog, to say how it ends.
    await userEvent.keyboard("{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Dana Invitee left the Organization. Reload the page.",
    );
    expect(dialog).toBeInTheDocument();
    await settle();
    expect(sent).toEqual([{ role: "owner" }]);
    expect(screen.getByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it("reloads the Team when the change is refused, so a role you may no longer change isn't offered (#424)", async () => {
    openTeam([teamMember(avery, "owner"), teamMember(dana, "member")]);
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team owner: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    // Meanwhile, in another tab, you lost the right to manage the Team.
    server.use(
      handlers.team({ ...payments, owners: [avery], myRole: "member", canManage: false }),
      http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId/role", () =>
        HttpResponse.json(
          { code: "forbidden", message: "Only Team owners and Organization admins can do that." },
          { status: 403 },
        ),
      ),
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee a Team owner" }),
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Only Team owners and Organization admins can do that.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: /^Make Team / })).toBeNull();
    });
  });

  it("asks before making yourself a Team member, says you may not undo it, then goes to the page's title", async () => {
    // Avery isn't an Organization admin here, so as a Team member she can't
    // manage the Team.
    const sent = openTeam(
      [teamMember(avery, "owner"), teamMember(dana, "owner")],
      undefined,
      "member",
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stay on the Payments Team as a Team member, no longer sent its Team owners’ emails, such as requests to join, and can no longer manage its members, claim or release app registrations for it, or configure their rotation. Another Team owner or an Organization admin can make you a Team owner again.",
    );
    // Dana is a Team owner too, so nobody needs to take over.
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    // You can't undo it.
    expect(within(dialog).getByRole("button", { name: "Make yourself a Team member" })).toHaveClass(
      "bg-danger",
    );
    expect(sent).toEqual([]);
    // Once you're a Team member, you can't manage the Team.
    server.use(
      handlers.team({ ...payments, owners: [dana], myRole: "member", canManage: false }),
      handlers.teamMembers({ members: [teamMember(avery, "member"), teamMember(dana, "owner")] }),
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make yourself a Team member" }),
    );
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("You’re now a Team member of the Payments Team.");
    expect(screen.queryByRole("button", { name: /^Make Team / })).toBeNull();
    await waitFor(() => {
      expect(screen.getByRole("heading", { level: 1, name: "Payments" })).toHaveFocus();
    });
    await settle();
    expect(sent).toEqual([{ role: "member" }]);
  });

  it("lets an Organization admin make themselves a Team member and a Team owner again, each a primary verb", async () => {
    const sent = openTeam([teamMember(avery, "owner"), teamMember(dana, "owner")]);
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const demote = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    expect(demote).toHaveAccessibleDescription(
      "You’ll stay on the Payments Team as a Team member, no longer listed as one of its Team owners or sent its Team owners’ emails, such as requests to join. As an Organization admin, you can still manage it.",
    );
    // One press undoes it, as an Organization admin still manages the Team.
    const verb = within(demote).getByRole("button", { name: "Make yourself a Team member" });
    expect(verb).toHaveClass("bg-accent");
    // As the server answers: an Organization admin still manages the Team.
    // Whether you're one is reloaded too, as it may have changed.
    let orgReloads = 0;
    server.use(
      handlers.team({ ...payments, owners: [dana], myRole: "member", canManage: true }),
      handlers.teamMembers({ members: [teamMember(avery, "member"), teamMember(dana, "owner")] }),
      http.get("*/api/v1/orgs/:orgSlug", () => {
        orgReloads++;
        return HttpResponse.json(contoso);
      }),
    );
    await userEvent.click(verb);
    await waitFor(() => {
      expect(demote).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("You’re now a Team member of the Payments Team.");
    expect(orgReloads).toBeGreaterThan(0);
    // Focus goes back to the row's button, which now does the opposite.
    const promote = await screen.findByRole("button", { name: "Make Team owner: Avery Operator" });
    await waitFor(() => {
      expect(promote).toHaveFocus();
    });

    await userEvent.click(promote);
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team owner of Payments?" });
    expect(dialog).toHaveAccessibleDescription(
      "As a Team owner, you’ll be listed as one of the Payments Team’s Team owners and sent its Team owners’ emails, such as requests to join.",
    );
    server.use(
      handlers.team({ ...payments, owners: [avery, dana], myRole: "owner", canManage: true }),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "owner")] }),
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make yourself a Team owner" }),
    );
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("You’re now a Team owner of the Payments Team.");
    await settle();
    expect(sent).toEqual([{ role: "member" }, { role: "owner" }]);
  });

  it("asks who takes over before making the last Team owner, someone else, a Team member", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team({ ...payments, owners: [dana], myRole: "member", canManage: true }),
      handlers.teamMembers({ members: [teamMember(avery, "member"), teamMember(dana, "owner")] }),
      handlers.searchMembers(everyone),
      handlers.setTeamMemberRole(teamMember(dana, "member"), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Make Dana Invitee a Team member of Payments?",
    });
    expect(dialog).toHaveAccessibleDescription(
      "Dana Invitee stays on the Payments Team as a Team member.",
    );
    const form = within(dialog).getByRole("form", { name: "Replacement Team owner" });
    expect(form).toHaveTextContent("Dana Invitee is this Team’s only Team owner.");
    const verb = within(dialog).getByRole("button", { name: "Make Dana Invitee a Team member" });
    expect(verb).toBeDisabled();
    expect(verb).toHaveClass("bg-accent");
    await userEvent.type(
      within(form).getByRole("combobox", { name: "Replacement Team owner" }),
      "bl",
    );
    await userEvent.click(await within(form).findByRole("option", { name: "Blake Member" }));
    expect(sent).toEqual([]);
    await userEvent.click(verb);
    await waitFor(() => {
      expect(sent).toEqual([{ role: "member", replacementOwnerId: blake.id }]);
    });
    const toast = await toasts();
    expect(toast).toHaveTextContent("Made Dana Invitee a Team member of the Payments Team.");
    expect(toast).toHaveTextContent("Blake Member is a Team owner now.");
  });

  const adminDemotion =
    "You’ll stay on the Payments Team as a Team member, no longer listed as one of its Team owners or sent its Team owners’ emails, such as requests to join. As an Organization admin, you can still manage it.";
  const memberDemotion =
    "You’ll stay on the Payments Team as a Team member, no longer sent its Team owners’ emails, such as requests to join, and can no longer manage its members, claim or release app registrations for it, or configure their rotation. Another Team owner or an Organization admin can make you a Team owner again.";

  it("reloads whether you're an Organization admin as it opens, to ask in the right words", async () => {
    openTeam([teamMember(avery, "owner"), teamMember(dana, "owner")]);
    const button = await screen.findByRole("button", { name: "Make Team member: Avery Operator" });
    // Avery stopped being an Organization admin since the page loaded.
    server.use(handlers.getOrganization({ ...contoso, role: "member" }));
    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    await waitFor(() => {
      expect(dialog).toHaveAccessibleDescription(memberDemotion);
    });
    expect(within(dialog).getByRole("button", { name: "Make yourself a Team member" })).toHaveClass(
      "bg-danger",
    );
  });

  it("keeps its words and its verb while it's sent, though a reload lands meanwhile", async () => {
    const sent = openTeam([teamMember(avery, "owner"), teamMember(dana, "owner")]);
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    // The reload as it opens has answered.
    await settle();
    expect(dialog).toHaveAccessibleDescription(adminDemotion);
    const verb = within(dialog).getByRole("button", { name: "Make yourself a Team member" });
    expect(verb).toHaveClass("bg-accent");
    // After the change, the Organization's reload answers at once, saying
    // Avery isn't an Organization admin now, and so does the Team's,
    // saying Dana has left as Team owner, so Avery, still a Team owner in
    // the rows on screen, would be the last one. The Team's members, and
    // the Team digest, whose reload the change waits for, answer only once
    // released, so the dialog is still sending. (The members are a paged
    // list, whose reload the change doesn't wait for: lists-at-scale.md
    // §4.5.)
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("*/api/v1/orgs/:orgSlug", () => HttpResponse.json({ ...contoso, role: "member" })),
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId", () =>
        HttpResponse.json({ ...payments, owners: [avery], myRole: "owner", canManage: true }),
      ),
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", async () => {
        await held;
        return HttpResponse.json(paymentsDigest);
      }),
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/members", async () => {
        await held;
      }),
      handlers.teamMembers({ members: [teamMember(avery, "member"), teamMember(dana, "member")] }),
    );
    await userEvent.click(verb);
    // Both reloads have landed on the page: the header names Avery the only
    // Team owner, and last sign-ins, an Organization admin's, have gone.
    await waitFor(() => {
      expect(screen.getByText(/^Team owner: Avery Operator · created/)).toBeInTheDocument();
      expect(screen.queryByRole("columnheader", { name: "Last sign-in" })).toBeNull();
    });
    await settle();
    expect(dialog).toBeInTheDocument();
    expect(verb).toHaveAttribute("aria-busy", "true");
    expect(dialog).toHaveAccessibleDescription(adminDemotion);
    expect(verb).toHaveClass("bg-accent");
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    release();
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(sent).toEqual([{ role: "member" }]);
  });

  it("keeps your own demotion open while it's sent, though a reload takes the row's actions away (#391)", async () => {
    // Avery is a Team owner, and not an Organization admin.
    openTeam([teamMember(avery, "owner"), teamMember(dana, "owner")], undefined, "member");
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    const verb = within(dialog).getByRole("button", { name: "Make yourself a Team member" });
    // The Team reloads at once: Avery can't manage it now. The digest, late.
    server.use(
      handlers.team({ ...payments, owners: [dana], myRole: "member", canManage: false }),
      handlers.teamMembers({ members: [teamMember(dana, "owner"), teamMember(avery, "member")] }),
    );
    let release: () => void = () => undefined;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", async () => {
        await new Promise<void>((resolve) => {
          release = resolve;
        });
        return HttpResponse.json(paymentsDigest);
      }),
    );
    await userEvent.click(verb);
    await waitFor(() => {
      expect(screen.queryByRole("columnheader", { name: "Actions" })).not.toBeInTheDocument();
    });
    await settle();
    expect(dialog).toBeInTheDocument();
    expect(verb).toHaveAttribute("aria-busy", "true");
    expect(dialog).toHaveAccessibleDescription(memberDemotion);
    release();
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("You’re now a Team member of the Payments Team.");
    // Its button has gone, so focus starts again at the page's title.
    expect(screen.getByRole("heading", { level: 1, name: "Payments" })).toHaveFocus();
  });

  it("words Leave Team… for your Team role as it is now, as the Team reloads (#391)", async () => {
    // Avery is one of two Team owners, and not an Organization admin.
    openTeam([teamMember(avery, "owner"), teamMember(dana, "owner")], undefined, "member");
    await userEvent.click(await screen.findByRole("button", { name: "Leave Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stop being a Team owner of the Payments Team, and stop getting its email. 1 Team owner remains. To come back, send a Membership request.",
    );
    // Dana makes Avery a Team member, in another tab, and the Team reloads.
    server.use(handlers.team({ ...payments, owners: [dana], myRole: "member", canManage: false }));
    regainFocus();
    await waitFor(() => {
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting the Payments Team’s email, and can’t manage its app registrations. To come back, send a Membership request.",
      );
    });
    expect(within(dialog).queryByRole("combobox")).toBeNull();
  });

  /** Reloads what the page shows, as the window regaining focus does. */
  function regainFocus() {
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });
  }
  afterEach(() => {
    focusManager.setFocused(undefined);
  });

  it("says nobody took over when a reload drops the replacement before it's sent", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team({ ...payments, owners: [avery] }),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.searchMembers(everyone),
      handlers.setTeamMemberRole(teamMember(avery, "member"), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    const search = within(dialog).getByRole("combobox", { name: "Replacement Team owner" });
    await userEvent.type(search, "bl");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Blake Member" }));
    // Dana became a Team owner meanwhile, so nobody needs to take over.
    server.use(
      handlers.team({ ...payments, owners: [avery, dana] }),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "owner")] }),
    );
    regainFocus();
    await waitFor(() => {
      expect(within(dialog).queryByRole("combobox")).toBeNull();
    });
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make yourself a Team member" }),
    );
    await waitFor(() => {
      expect(sent).toEqual([{ role: "member" }]);
    });
    const toast = await toasts();
    expect(toast).toHaveTextContent("You’re now a Team member of the Payments Team.");
    expect(toast).not.toHaveTextContent("Blake Member");
  });

  it("after a failure, asks in the words a reload makes true", async () => {
    const sent = openTeam(
      [teamMember(avery, "owner"), teamMember(dana, "owner")],
      "Lookout couldn't do that just now. Try again.",
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    await settle();
    expect(dialog).toHaveAccessibleDescription(adminDemotion);
    const verb = within(dialog).getByRole("button", { name: "Make yourself a Team member" });
    await userEvent.click(verb);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Lookout couldn't do that just now. Try again.",
    );
    // Avery stopped being an Organization admin meanwhile.
    server.use(handlers.getOrganization({ ...contoso, role: "member" }));
    regainFocus();
    await waitFor(() => {
      expect(dialog).toHaveAccessibleDescription(memberDemotion);
    });
    expect(verb).toHaveClass("bg-danger");
    expect(sent).toEqual([{ role: "member" }]);
  });

  /** Payments with Avery, who is signed in, Dana and Blake searchable, and how many Team owners. */
  function useTeam(owners: (typeof avery)[]) {
    const role = (a: typeof avery) => (owners.some((o) => o.id === a.id) ? "owner" : "member");
    server.use(
      handlers.team({ ...payments, owners }),
      handlers.teamMembers({
        members: [teamMember(avery, role(avery)), teamMember(dana, role(dana))],
      }),
    );
  }

  /** Answers path's method with a 409 of code, after a short wait, recording each request's body. */
  function conflict(method: "put" | "delete", path: string, code: string, message: string) {
    const sent: unknown[] = [];
    server.use(
      http[method](path, async ({ request }) => {
        sent.push(method === "put" ? await request.json() : new URL(request.url).search);
        await new Promise((resolve) => setTimeout(resolve, 50));
        return HttpResponse.json({ code, message }, { status: 409 });
      }),
    );
    return sent;
  }

  const rolePath = "*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId/role";
  // The server's own messages (server/internal/httpapi/errors.go).
  const lastTeamOwner =
    "Every Team keeps at least one Team owner. Name a replacement Team owner, or make someone else a Team owner first.";
  const replacementNotNeeded =
    "Name a replacement Team owner only when demoting or removing a Team owner, and only for Teams they're a Team owner of. Reload the page and try again.";

  function openPage() {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.searchMembers(everyone),
      ...teamPageExtras(),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
  }

  it("asks who takes over once the server says you're now the last Team owner", async () => {
    useTeam([avery, dana]);
    const sent = conflict("put", rolePath, "last_team_owner", lastTeamOwner);
    openPage();
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    // Dana stopped being a Team owner in another tab.
    useTeam([avery]);
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make yourself a Team member" }),
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(lastTeamOwner);
    const search = await within(dialog).findByRole("combobox", { name: "Replacement Team owner" });
    // The verb it had is disabled now: focus goes to the search, which says why.
    await waitFor(() => {
      expect(search).toHaveFocus();
    });
    expect(search).toHaveAccessibleDescription(expect.stringContaining(lastTeamOwner));
    expect(
      within(dialog).getByRole("button", { name: "Make yourself a Team member" }),
    ).toBeDisabled();
    expect(sent).toEqual([{ role: "member" }]);
  });

  it("stops asking who takes over once the server says they aren't a Team owner now", async () => {
    // Dana is the only Team owner, and Avery, an Organization admin, a Team member.
    useTeam([dana]);
    const sent = conflict("put", rolePath, "replacement_not_needed", replacementNotNeeded);
    openPage();
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Make Dana Invitee a Team member of Payments?",
    });
    await userEvent.type(
      within(dialog).getByRole("combobox", { name: "Replacement Team owner" }),
      "bl",
    );
    await userEvent.click(await within(dialog).findByRole("option", { name: "Blake Member" }));
    // In another tab, Avery became a Team owner and Dana a Team member.
    useTeam([avery]);
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee a Team member" }),
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(replacementNotNeeded);
    await waitFor(() => {
      expect(within(dialog).queryByRole("combobox")).toBeNull();
    });
    expect(sent).toEqual([{ role: "member", replacementOwnerId: blake.id }]);
  });

  it("asks who takes over when leaving, once the server says you're now the last Team owner", async () => {
    useTeam([avery, dana]);
    const sent = conflict(
      "delete",
      "*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId",
      "last_team_owner",
      lastTeamOwner,
    );
    openPage();
    await userEvent.click(await screen.findByRole("button", { name: "Leave Team…" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave the Team Payments" });
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    useTeam([avery]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Leave Team" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(lastTeamOwner);
    expect(
      await within(dialog).findByRole("combobox", { name: "Replacement Team owner" }),
    ).toBeInTheDocument();
    expect(sent).toHaveLength(1);
  });

  it("keeps who was sent as the replacement, whoever is picked while it's sent", async () => {
    useTeam([avery]);
    const sent: unknown[] = [];
    server.use(
      http.put(rolePath, async ({ request }) => {
        sent.push(await request.json());
        await new Promise((resolve) => setTimeout(resolve, 300));
        return HttpResponse.json(teamMember(avery, "member"));
      }),
    );
    openPage();
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team member: Avery Operator" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Make yourself a Team member of Payments?" });
    const search = within(dialog).getByRole("combobox", { name: "Replacement Team owner" });
    await userEvent.type(search, "bl");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Blake Member" }));
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make yourself a Team member" }),
    );
    // While it's sent, the search takes no typing, and Blake stays picked.
    expect(search).toHaveAttribute("readonly");
    await userEvent.type(search, "{Backspace}{Backspace}da");
    expect(search).toHaveValue("bl");
    // Nor does pressing another result pick it, and its results say so.
    expect(within(dialog).getByRole("option", { name: "Dana Invitee" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await userEvent.click(within(dialog).getByRole("option", { name: "Dana Invitee" }));
    expect(within(dialog).getByRole("option", { name: "Dana Invitee" })).toHaveAttribute(
      "aria-selected",
      "false",
    );
    expect(within(dialog).getByRole("option", { name: "Blake Member" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await toasts()).toHaveTextContent("Blake Member is a Team owner now.");
    expect(sent).toEqual([{ role: "member", replacementOwnerId: blake.id }]);
  });

  it("reloads the Team once the dialog saying someone has gone is closed, not before", async () => {
    useTeam([avery]);
    let reloads = 0;
    server.use(
      http.put(rolePath, async () => {
        await new Promise((resolve) => setTimeout(resolve, 50));
        return HttpResponse.json(
          {
            code: "not_found",
            message:
              "This Account isn't on this Team, or isn't a member of this Organization. Reload the Team's members.",
          },
          { status: 404 },
        );
      }),
    );
    openPage();
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team owner: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    // Dana left the Team in another tab.
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/members", () => {
        reloads++;
        return HttpResponse.json({ members: [teamMember(avery, "owner")] });
      }),
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee a Team owner" }),
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("isn't on this Team");
    await settle();
    expect(reloads).toBe(0);
    expect(dialog).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("row", { name: /Dana Invitee/ })).toBeNull();
    });
    expect(reloads).toBeGreaterThan(0);
    // Her row's button has gone: focus is on the Members tab's panel.
    expect(screen.getByRole("tabpanel")).toHaveFocus();
  });

  it("goes to the page's title once a dialog that found the Team deleted is closed", async () => {
    useTeam([avery]);
    const teamNotFound = {
      code: "team_not_found",
      message: "This Organization has no Team with this ID. Reload the list of Teams.",
    };
    server.use(
      http.put(rolePath, async () => {
        await new Promise((resolve) => setTimeout(resolve, 50));
        return HttpResponse.json(teamNotFound, { status: 404 });
      }),
    );
    openPage();
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Team owner: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    // The Team was deleted in another tab.
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId", () =>
        HttpResponse.json(teamNotFound, { status: 404 }),
      ),
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/members", () =>
        HttpResponse.json(teamNotFound, { status: 404 }),
      ),
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee a Team owner" }),
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("no Team with this ID");
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const title = await screen.findByRole("heading", { level: 1, name: "Team not found" });
    await waitFor(() => {
      expect(title).toHaveFocus();
    });
  });
});

describe("A Team's Members tab (#391)", () => {
  /** Avery, a Team owner, then n Team members, Member 01 and on, as the API orders them. */
  function numbered(n: number): TeamMember[] {
    return [
      teamMember(avery, "owner"),
      ...Array.from({ length: n }, (_, i) => ({
        ...teamMember(
          {
            id: `e0e0e0e0-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
            displayName: `Member ${String(i + 1).padStart(2, "0")}`,
          },
          "member",
        ),
        account: {
          id: `e0e0e0e0-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
          displayName: `Member ${String(i + 1).padStart(2, "0")}`,
          email: `member${String(i + 1).padStart(2, "0")}@contoso.example`,
          username: null,
        },
      })),
    ];
  }

  const withDana = [
    teamMember(avery, "owner"),
    {
      ...teamMember(dana, "member"),
      account: { ...account(dana), email: "dana@fabrikam.example" },
    },
  ];

  function useTeamMembers(
    list: TeamMember[],
    asked: URLSearchParams[] = [],
    close?: (q: string) => TeamMember[],
  ) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team({ ...payments, memberCount: list.length }),
      handlers.teamMembers({ members: list, ...(close ? { close } : {}) }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
      ...teamPageExtras(),
    );
  }

  const status = () => screen.getAllByRole("status")[0];
  const table = () => screen.getByRole("table", { name: "Members of Payments" });

  it("opens with one request, of 25 Team members, and Show more the rest, with focus on the first new one", async () => {
    const asked: URLSearchParams[] = [];
    useTeamMembers(numbered(30), asked);
    renderApp(`/o/contoso/teams/${payments.id}`);
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^31 members$/);
    });
    expect(asked.map((p) => p.toString())).toEqual(["limit=25"]);
    expect(screen.getByRole("tab", { name: "Members, 31" })).toBeInTheDocument();
    const rows = within(table()).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(25);
    // As the API orders them: the Team owner first.
    expect(rows[0]).toHaveTextContent(/^Avery Operator YouTeam owner/);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 31");

    await userEvent.click(screen.getByRole("button", { name: "Show 6 more" }));
    await waitFor(() => {
      expect(within(table()).getAllByRole("row")).toHaveLength(32);
    });
    // The rows have no link, so the first new one takes focus itself.
    expect(screen.getByRole("row", { name: /Member 25/ })).toHaveFocus();
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing all 31");
    expect(screen.getByText("6 more members shown. Showing 31 of 31.")).toBeInTheDocument();
    expect(asked.some((p) => p.get("cursor") === "at25")).toBe(true);
  });

  it("restores the search from the URL, asks the API for it, and marks what matched", async () => {
    const asked: URLSearchParams[] = [];
    useTeamMembers(withDana, asked);
    renderApp(`/o/contoso/teams/${payments.id}?q=FABRIKAM`);
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^1 of 2 members · “FABRIKAM”$/);
    });
    expect(screen.getByRole("searchbox", { name: "Search this Team’s members" })).toHaveValue(
      "FABRIKAM",
    );
    expect(within(table()).getAllByRole("row").slice(1)).toEqual([
      within(table()).getByRole("row", { name: /Dana Invitee/ }),
    ]);
    expect(within(table()).getByText("fabrikam").tagName).toBe("MARK");
    expect(asked.some((p) => p.get("q") === "FABRIKAM" && p.get("limit") === "25")).toBe(true);
    // The whole Team, counted alone, for the tab and "of 2".
    expect(asked.some((p) => p.get("countOnly") === "true" && !p.has("q"))).toBe(true);
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
  });

  it("puts the search in the URL, and offers Clear search when nothing matches", async () => {
    const asked: URLSearchParams[] = [];
    useTeamMembers(withDana, asked);
    renderApp(`/o/contoso/teams/${payments.id}`);
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^2 members$/);
    });
    const search = screen.getByRole("searchbox", { name: "Search this Team’s members" });
    expect(search).toHaveAttribute("placeholder", "Search this Team’s members…");
    await userEvent.type(search, "nobody");
    expect(await screen.findByText("No member matches “nobody”")).toBeInTheDocument();
    expect(
      screen.getByText("The search looks at names, email addresses and usernames."),
    ).toBeInTheDocument();
    expect(status()).toHaveTextContent(/^0 of 2 members · “nobody”$/);
    expect(new URLSearchParams(window.location.search).get("q")).toBe("nobody");

    await userEvent.click(screen.getByText("Clear search", { selector: "button" }));
    expect(search).toHaveFocus();
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^2 members$/);
    });
    expect(new URLSearchParams(window.location.search).has("q")).toBe(false);
    expect(within(table()).getAllByRole("row")).toHaveLength(3);
  });

  it("narrows the Team members on screen at once while the server searches", async () => {
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    useTeamMembers(withDana);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/members", async ({ request }) => {
        if (new URL(request.url).searchParams.has("q")) await answered;
      }),
      handlers.teamMembers({ members: withDana }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await within(await screen.findByRole("table", { name: "Members of Payments" })).findByRole(
      "row",
      { name: /Avery Operator/ },
    );
    await userEvent.type(
      screen.getByRole("searchbox", { name: "Search this Team’s members" }),
      "FABRIKAM",
    );
    expect(status()).toHaveTextContent(/^Searching 2 members…$/);
    expect(within(table()).queryByRole("row", { name: /Avery Operator/ })).toBeNull();
    expect(within(table()).getByText("fabrikam").tagName).toBe("MARK");
    answer();
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^1 of 2 members · “FABRIKAM”$/);
    });
  });

  it("shows the closest Team members when nothing matches, said to be close and not marked", async () => {
    useTeamMembers(withDana, [], () => [teamMember(dana, "member")]);
    renderApp(`/o/contoso/teams/${payments.id}?q=${encodeURIComponent("dana qzx")}`);
    expect(
      await screen.findByText("Nothing matches “dana qzx” exactly. These are close."),
    ).toBeInTheDocument();
    expect(status()).toHaveTextContent(/^0 of 2 members · “dana qzx” · showing the closest$/);
    expect(
      within(screen.getByRole("row", { name: /Dana Invitee/ })).queryByText("Dana", {
        selector: "mark",
      }),
    ).toBeNull();
    expect(screen.queryByText(/^Showing/)).toBeNull();
  });

  it("puts the Team role and last sign-in under the name, and the role change in ⋯, under 640px", async () => {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private readonly callback: ResizeObserverCallback) {}
        observe() {
          this.callback(
            [{ contentRect: { width: 358 } } as ResizeObserverEntry],
            this as unknown as ResizeObserver,
          );
        }
        disconnect() {
          // Nothing to stop.
        }
      },
    );
    try {
      useTeamMembers(withDana);
      renderApp(`/o/contoso/teams/${payments.id}`);
      const members = await screen.findByRole("table", { name: "Members of Payments" });
      await waitFor(() => {
        expect(within(members).queryByRole("columnheader", { name: "Team role" })).toBeNull();
      });
      expect(within(members).queryByRole("columnheader", { name: "Last sign-in" })).toBeNull();
      const row = screen.getByRole("row", { name: /Dana Invitee/ });
      expect(row).toHaveTextContent(
        /^Dana Inviteedana@fabrikam\.exampleTeam member · Last sign-in .*2026/,
      );
      expect(
        within(row).queryByRole("button", { name: "Make Team owner: Dana Invitee" }),
      ).toBeNull();
      const menu = within(row).getByRole("button", { name: "More actions for Dana Invitee" });
      await userEvent.click(menu);
      expect(await screen.findByRole("menuitem", { name: "Remove…" })).toBeInTheDocument();
      await userEvent.click(screen.getByRole("menuitem", { name: "Make Team owner…" }));
      const dialog = await screen.findByRole("dialog", {
        name: "Make Dana Invitee a Team owner of Payments?",
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
      await waitFor(() => {
        expect(menu).toHaveFocus();
      });
      // Your own row's ⋯ has only the role change: leaving is in the header.
      await userEvent.click(
        within(screen.getByRole("row", { name: /Avery Operator/ })).getByRole("button", {
          name: "More actions for Avery Operator",
        }),
      );
      expect(await screen.findByRole("menuitem", { name: "Make Team member…" })).toBeVisible();
      expect(screen.getAllByRole("menuitem")).toHaveLength(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("puts a role change in its row at once, with more than one page shown, loading none again", async () => {
    const asked: URLSearchParams[] = [];
    const list = numbered(30);
    useTeamMembers(list, asked);
    server.use(
      http.put(
        "*/api/v1/orgs/:orgSlug/teams/:teamId/members/:accountId/role",
        async ({ request, params }) => {
          const body = (await request.json()) as { role: TeamMember["role"] };
          const at = list.findIndex((m) => m.account.id === params.accountId);
          const changed = { ...list[at], role: body.role } as TeamMember;
          list[at] = changed;
          return HttpResponse.json(changed);
        },
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Show 6 more" }));
    const button = await screen.findByRole("button", { name: "Make Team owner: Member 28" });
    const before = asked.length;
    await userEvent.click(button);
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Make Member 28 a Team owner",
      }),
    );
    expect(
      await screen.findByRole("button", { name: "Make Team member: Member 28" }),
    ).toHaveFocus();
    expect(
      within(screen.getByRole("row", { name: /Member 28/ })).getByText("Team owner"),
    ).toBeInTheDocument();
    await settle();
    // Checked with its first page, not every page loaded again.
    expect(asked.slice(before).map((p) => p.get("cursor"))).toEqual([null]);
    expect(
      within(screen.getByRole("region", { name: "Notifications" })).queryByText(
        "This list has changed since it loaded.",
      ),
    ).toBeNull();
  });

  it("takes a removed Team member out at once, with more than one page shown, and counts them gone", async () => {
    const asked: URLSearchParams[] = [];
    const list = numbered(30);
    useTeamMembers(list, asked);
    server.use(
      handlers.removeTeamMember((_, p) => {
        list.splice(
          list.findIndex((m) => m.account.id === p.accountId),
          1,
        );
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Show 6 more" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Member 03" }),
    );
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const before = asked.length;
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Remove Member 03" }),
    );
    await waitFor(() => {
      expect(screen.queryByRole("row", { name: /Member 03/ })).toBeNull();
    });
    expect(within(table()).getAllByRole("row")).toHaveLength(31);
    await waitFor(() => {
      expect(status()).toHaveTextContent(/^30 members$/);
    });
    await settle();
    expect(asked.slice(before).map((p) => p.get("cursor"))).toEqual([null]);
    expect(
      within(screen.getByRole("region", { name: "Notifications" })).queryByText(
        "This list has changed since it loaded.",
      ),
    ).toBeNull();
  });
});
