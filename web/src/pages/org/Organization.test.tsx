import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it, vi } from "vitest";

import { CSRF_HEADER, type Invitation, type Member } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

/** Avery's Invitation number n, to email. */
function invitation(n: number, email: string, status: Invitation["status"]): Invitation {
  return {
    id: `e0e0e0e0-0000-4000-8000-${String(n).padStart(12, "0")}`,
    email,
    status,
    role: "member",
    invitedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
    createdAt: "2026-11-15T12:00:00Z",
    sentAt: "2026-11-15T12:00:00Z",
    expiresAt: "2026-11-29T12:00:00Z",
    respondedAt: status === "pending" ? null : "2026-11-16T12:00:00Z",
  };
}

const members = {
  members: [
    {
      account: {
        id: testMeWithOrgs.account.id,
        displayName: "Avery Operator",
        email: "avery@contoso.example",
        username: "avery@contoso.example",
      },
      role: "admin" as const,
      joinedAt: "2026-11-01T09:00:00Z",
      lastSignInAt: "2026-11-15T12:00:00Z",
    },
    {
      account: {
        id: "d0d0d0d0-0000-4000-8000-000000000001",
        displayName: "Dana Invitee",
        email: "dana@fabrikam.example",
        username: null,
      },
      role: "member" as const,
      joinedAt: "2026-11-02T09:00:00Z",
      lastSignInAt: "2026-11-14T08:30:00Z",
    },
  ],
};

describe("Organizations", () => {
  it("sends the home page to the Default Organization", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      // The Overview it opens, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/");
    expect(await screen.findByRole("heading", { name: "Contoso" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso");
  });

  it("switches Organization from the shell", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      // The Overview it switches to, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/o/contoso/members");
    const switcher = await screen.findByRole("button", {
      name: "Contoso, Organization admin. Switch Organization",
    });
    await userEvent.click(switcher);
    const menu = await screen.findByRole("menu", { name: "Organizations" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((o) => o.textContent),
    ).toEqual(["Contoso Default", "Fabrikam"]);
    expect(within(menu).getByRole("menuitem", { name: "Contoso Default" })).toHaveAttribute(
      "aria-current",
      "true",
    );

    server.use(handlers.getOrganization(fabrikam));
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Fabrikam" }));
    expect(await screen.findByRole("heading", { name: "Fabrikam" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/fabrikam");
    expect(
      screen.getByRole("button", { name: "Fabrikam, Member. Switch Organization" }),
    ).toHaveFocus();
    // Fabrikam's members don't get the admin pages.
    expect(screen.queryByRole("link", { name: "Members" })).not.toBeInTheDocument();
  });

  // The member directory and the Invitations are for Organization admins
  // (ADR-0012). Avery is a plain member of Fabrikam: the pages explain
  // instead of asking for them.
  it.each([
    ["/o/fabrikam/members", "Members"],
    ["/o/fabrikam/members?tab=invitations", "Members"],
    ["/o/fabrikam/invitations", "Members"],
    ["/o/fabrikam/members/d0d0d0d0-0000-4000-8000-000000000001", "Member"],
  ])(
    "tells a member who isn't an Organization admin that %s is for admins",
    async (path, title) => {
      const asked: string[] = [];
      server.use(
        handlers.getMe(testMeWithOrgs),
        handlers.getOrganization(fabrikam),
        // Each would answer 403; the pages mustn't ask.
        ...[
          "*/api/v1/orgs/fabrikam/members",
          "*/api/v1/orgs/fabrikam/members/:accountId",
          "*/api/v1/orgs/fabrikam/invitations",
        ].map((path) =>
          http.get(path, ({ request }) => {
            asked.push(new URL(request.url).pathname);
            return HttpResponse.json(
              { code: "forbidden", message: "Your role doesn’t allow this." },
              { status: 403 },
            );
          }),
        ),
      );
      renderApp(path);
      expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
      expect(
        screen.getByText(
          /^Only Organization admins can see the Organization’s members and Invitations\. Ask an Organization admin to invite someone\./,
        ),
      ).toBeInTheDocument();
      expect(screen.queryByRole("tab")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Invite" })).not.toBeInTheDocument();
      expect(
        screen
          .getByRole("navigation", { name: "Organization" })
          .querySelector('a[href$="/members"]'),
      ).toBeNull();
      expect(asked).toEqual([]);
    },
  );

  it("says when an Organization isn't one of yours", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganizationNotFound());
    renderApp("/o/someone-elses");
    expect(
      await screen.findByRole("heading", { name: "Organization not found" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("that you're a member of");
  });

  it("shows members with their last sign-in, and explains a refused change", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      handlers.setMemberRoleConflict(
        "An Organization must keep at least one Organization admin. Promote another member to Organization admin first.",
      ),
    );
    renderApp("/o/contoso/members");
    const dana = await screen.findByRole("row", { name: /Dana Invitee/ });
    expect(within(dana).getByText("Member")).toBeInTheDocument();
    expect(within(dana).getByRole("time")).toHaveAttribute("datetime", "2026-11-14T08:30:00Z");

    await userEvent.click(screen.getByRole("button", { name: "Make member: Avery Operator" }));
    // It asks first, and says why it was refused in the dialog.
    const dialog = screen.getByRole("dialog", { name: "Make yourself a member?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Make yourself a member" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "must keep at least one Organization admin",
    );
  });

  it("sends an Invitation with the CSRF token", async () => {
    const sent: { csrf: string | null; body: unknown; slug: string | undefined }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      handlers.createInvitation(
        invitation(1, "dana@fabrikam.example", "pending"),
        (request, params) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => {
              sent.push({ csrf: request.headers.get(CSRF_HEADER), body, slug: params.orgSlug });
            });
        },
      ),
    );
    // The Invitations page is now the Members page's Invitations tab.
    renderApp("/o/contoso/invitations");
    expect(await screen.findByRole("tab", { name: /^Invitations/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(window.location.pathname).toBe("/o/contoso/members");
    expect(window.location.search).toBe("?tab=invitations");
    await userEvent.click(await screen.findByRole("button", { name: "Invite" }));
    expect(
      screen.getByText(/emails them an Invitation to this Organization, which they accept/),
    ).toBeInTheDocument();
    await userEvent.type(
      await screen.findByRole("textbox", { name: "Email address" }),
      "dana@fabrikam.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          csrf: testMeWithOrgs.csrfToken,
          body: { email: "dana@fabrikam.example", role: "member" },
          slug: "contoso",
        },
      ]);
    });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });

  it("sends an Invitation with the role chosen, and opens on Organization member every time", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      handlers.createInvitation(
        { ...invitation(1, "dana@fabrikam.example", "pending"), role: "admin" },
        (request) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => sent.push(body));
        },
      ),
    );
    renderApp("/o/contoso/members");
    /** Opens the dialog, and chooses Organization admin. */
    const chooseAdmin = async () => {
      await userEvent.click(await screen.findByRole("button", { name: "Invite" }));
      const role = within(await screen.findByRole("dialog")).getByRole("group", { name: "Role" });
      expect(within(role).getByRole("radio", { name: "Organization member" })).toBeChecked();
      const admin = within(role).getByRole("radio", { name: "Organization admin" });
      expect(admin).toHaveAccessibleDescription(/^Also manages its members, Entra tenants/);
      await userEvent.click(admin);
      expect(admin).toBeChecked();
    };
    await chooseAdmin();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    await chooseAdmin();
    await userEvent.type(
      screen.getByRole("textbox", { name: "Email address" }),
      "dana@fabrikam.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    await waitFor(() => {
      expect(sent).toEqual([{ email: "dana@fabrikam.example", role: "admin" }]);
    });
  });
});

describe("the Members page", () => {
  it("says in the Remove dialog how to replace a last Team owner", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
    );
    renderApp("/o/contoso/members");
    const name = members.members[1]?.account.displayName ?? "";
    await userEvent.click(await screen.findByRole("button", { name: `More actions for ${name}` }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    expect(
      await screen.findByRole("dialog", { name: `Remove ${name}?` }),
    ).toHaveAccessibleDescription(
      /If they’re the last Team owner of one, open them from the list instead, to choose who replaces them\.$/,
    );
  });

  const invitations = {
    invitations: [
      invitation(1, "blake@contoso.example", "pending"),
      invitation(2, "casey@contoso.example", "pending"),
      invitation(3, "dana@fabrikam.example", "accepted"),
    ],
  };

  it("has Members and Invitations tabs, with counts, and Invite on both", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members");
    const membersTab = await screen.findByRole("tab", { name: "Members, 2" });
    expect(membersTab).toHaveAttribute("aria-selected", "true");
    // The Invitations tab counts the pending ones.
    const invitationsTab = await screen.findByRole("tab", { name: "Invitations, 2 pending" });
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Members" })).toBeInTheDocument();

    await userEvent.click(invitationsTab);
    expect(invitationsTab).toHaveAttribute("aria-selected", "true");
    expect(window.location.search).toBe("?tab=invitations");
    expect(screen.getByRole("table", { name: "Invitations" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();

    // Members, the default, leaves the URL without a tab.
    await userEvent.keyboard("{ArrowLeft}");
    expect(membersTab).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    expect(membersTab).toHaveAttribute("aria-selected", "true");
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  /** Avery, then Member 01 to Member n-1, each a plain member. */
  const numbered = (n: number): Member[] => [
    ...members.members.slice(0, 1),
    ...Array.from({ length: n - 1 }, (_, i) => ({
      account: {
        id: `b0b0b0b0-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
        displayName: `Member ${String(i + 1).padStart(2, "0")}`,
        email: `member${String(i + 1).padStart(2, "0")}@contoso.example`,
        username: null,
      },
      role: "member" as const,
      joinedAt: "2026-11-02T09:00:00Z",
      lastSignInAt: "2026-11-14T08:30:00Z",
    })),
  ];

  function useMembers(
    list: Member[],
    asked: URLSearchParams[] = [],
    close?: (q: string) => Member[],
  ) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members({ members: list, ...(close ? { close } : {}) }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
      handlers.invitations(invitations),
    );
  }

  it("restores the search from the URL, asks the API for it, and marks what matched", async () => {
    const asked: URLSearchParams[] = [];
    useMembers(members.members, asked);
    renderApp("/o/contoso/members?q=FABRIKAM");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 of 2 members · “FABRIKAM”$/);
    });
    expect(screen.getByRole("searchbox", { name: "Search members" })).toHaveValue("FABRIKAM");
    const table = screen.getByRole("table", { name: "Members" });
    expect(within(table).getAllByRole("row").slice(1)).toEqual([
      within(table).getByRole("row", { name: /Dana Invitee/ }),
    ]);
    // Marked where it matched, in the email under the name.
    expect(within(table).getByText("fabrikam").tagName).toBe("MARK");
    expect(
      asked.some(
        (p) => p.get("q") === "FABRIKAM" && p.get("limit") === "25" && !p.has("countOnly"),
      ),
    ).toBe(true);
    // The tab counts the whole directory, not the search.
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
  });

  it("opens with one request, of 25 members by name", async () => {
    const asked: URLSearchParams[] = [];
    useMembers(members.members, asked);
    renderApp("/o/contoso/members");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 members$/);
    });
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
    expect(asked.map((p) => p.toString())).toEqual(["limit=25"]);
  });

  it("puts the search in the URL, and offers Clear search when nothing matches", async () => {
    const asked: URLSearchParams[] = [];
    useMembers(members.members, asked);
    renderApp("/o/contoso/members");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 members$/);
    });
    const search = screen.getByRole("searchbox", { name: "Search members" });
    await userEvent.type(search, "nobody");
    expect(await screen.findByText("No member matches “nobody”")).toBeInTheDocument();
    expect(
      screen.getByText("The search looks at names, email addresses and usernames."),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/^0 of 2 members · “nobody”$/);
    expect(new URLSearchParams(window.location.search).get("q")).toBe("nobody");
    expect(asked.at(-1)?.get("q")).toBe("nobody");

    await userEvent.click(screen.getByText("Clear search", { selector: "button" }));
    // Its button goes with the message, so focus goes back to the box.
    expect(search).toHaveFocus();
    expect(search).toHaveValue("");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^2 members$/);
    });
    expect(new URLSearchParams(window.location.search).has("q")).toBe(false);
    expect(within(screen.getByRole("table", { name: "Members" })).getAllByRole("row")).toHaveLength(
      3,
    );
  });

  it("narrows the members on screen at once while the server searches, by name, email or username", async () => {
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/members", async ({ request }) => {
        if (new URL(request.url).searchParams.has("q")) await answered;
      }),
      handlers.members(members),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members");
    const table = await screen.findByRole("table", { name: "Members" });
    await within(table).findByRole("row", { name: /Avery Operator/ });

    // By email, ignoring case, before the server answers.
    await userEvent.type(screen.getByRole("searchbox", { name: "Search members" }), "FABRIKAM");
    expect(screen.getByRole("status")).toHaveTextContent(/^Searching 2 members…$/);
    expect(within(table).queryByRole("row", { name: /Avery Operator/ })).toBeNull();
    expect(within(table).getByRole("row", { name: /Dana Invitee/ })).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Searching" })).toBeInTheDocument();
    // Marked as typed.
    expect(within(table).getByText("fabrikam").tagName).toBe("MARK");

    answer();
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 of 2 members · “FABRIKAM”$/);
    });
    expect(screen.queryByRole("img", { name: "Searching" })).toBeNull();
  });

  it("narrows the rows as they are now, after a role change put one in place", async () => {
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    const list: Member[] = members.members.map((m) => ({ ...m }));
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/members", async ({ request }) => {
        if (new URL(request.url).searchParams.has("q")) await answered;
      }),
      handlers.members({ members: list }),
      handlers.invitations(invitations),
      http.put("*/api/v1/orgs/:orgSlug/members/:accountId/role", async ({ request, params }) => {
        const body = (await request.json()) as { role: "admin" | "member" };
        const at = list.findIndex((m) => m.account.id === params.accountId);
        const changed = { ...list[at], role: body.role } as Member;
        list[at] = changed;
        return HttpResponse.json(changed);
      }),
    );
    renderApp("/o/contoso/members");
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Organization admin: Dana Invitee" }),
    );
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Make Dana Invitee an Organization admin",
      }),
    );
    expect(await screen.findByRole("button", { name: "Make member: Dana Invitee" })).toHaveFocus();

    await userEvent.type(screen.getByRole("searchbox", { name: "Search members" }), "dana");
    expect(screen.getByRole("status")).toHaveTextContent(/^Searching 2 members…$/);
    const dana = screen.getByRole("row", { name: /Dana Invitee/ });
    expect(within(dana).getByText("Organization admin")).toBeInTheDocument();
    expect(
      within(dana).getByRole("button", { name: "Make member: Dana Invitee" }),
    ).toBeInTheDocument();
    answer();
  });

  it("shows 25 members, and Show more the rest, with focus on the first new one", async () => {
    const asked: URLSearchParams[] = [];
    useMembers(numbered(30), asked);
    renderApp("/o/contoso/members");
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^30 members$/);
    });
    expect(screen.getByRole("tab", { name: "Members, 30" })).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Members" });
    expect(within(table).getAllByRole("link")).toHaveLength(25);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 30");

    await userEvent.click(screen.getByRole("button", { name: "Show 5 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("link")).toHaveLength(30);
    });
    expect(screen.getByRole("link", { name: "Member 25" })).toHaveFocus();
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing all 30");
    expect(screen.getByText("5 more members shown. Showing 30 of 30.")).toBeInTheDocument();
    expect(asked.some((p) => p.get("cursor") === "at25")).toBe(true);
  });

  it("shows the closest members when nothing matches, said to be close and not marked", async () => {
    const dana = members.members[1];
    if (!dana) throw new Error("No Dana");
    useMembers(members.members, [], () => [dana]);
    // "dana" is in a close match's name, and still isn't marked: the row
    // isn't what was typed.
    renderApp(`/o/contoso/members?q=${encodeURIComponent("dana qzx")}`);
    expect(
      await screen.findByText("Nothing matches “dana qzx” exactly. These are close."),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(
      /^0 of 2 members · “dana qzx” · showing the closest$/,
    );
    expect(screen.getByRole("link", { name: "Dana Invitee" }).querySelector("mark")).toBeNull();
    expect(screen.queryByText(/^Showing/)).toBeNull();
  });

  it("puts a member's role and last sign-in under their name, and the role change in ⋯, under 640px", async () => {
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
      useMembers(members.members);
      renderApp("/o/contoso/members");
      const table = await screen.findByRole("table", { name: "Members" });
      await waitFor(() => {
        expect(within(table).queryByRole("columnheader", { name: "Role" })).toBeNull();
      });
      expect(within(table).queryByRole("columnheader", { name: "Last sign-in" })).toBeNull();
      const dana = screen.getByRole("row", { name: /Dana Invitee/ });
      expect(dana).toHaveTextContent(
        /^Dana Inviteedana@fabrikam\.exampleMember · Last sign-in .*2026/,
      );
      expect(within(dana).getByRole("time")).toHaveAttribute("datetime", "2026-11-14T08:30:00Z");
      // The row keeps only its ⋯, which has the role change too.
      expect(
        within(dana).queryByRole("button", { name: "Make Organization admin: Dana Invitee" }),
      ).toBeNull();
      const menu = within(dana).getByRole("button", { name: "More actions for Dana Invitee" });
      await userEvent.click(menu);
      await userEvent.click(
        await screen.findByRole("menuitem", { name: "Make Organization admin…" }),
      );
      const dialog = await screen.findByRole("dialog", {
        name: "Make Dana Invitee an Organization admin?",
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
      expect(dialog).not.toBeInTheDocument();
      // Focus goes back to the ⋯ it came from.
      await waitFor(() => {
        expect(menu).toHaveFocus();
      });
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("puts a role change in its row at once, with more than one page shown, loading none again", async () => {
    const asked: URLSearchParams[] = [];
    const list = numbered(30);
    useMembers(list, asked);
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/members/:accountId/role", async ({ request, params }) => {
        const body = (await request.json()) as { role: "admin" | "member" };
        const at = list.findIndex((m) => m.account.id === params.accountId);
        const changed = { ...list[at], role: body.role } as Member;
        list[at] = changed;
        return HttpResponse.json(changed);
      }),
    );
    renderApp("/o/contoso/members");
    await userEvent.click(await screen.findByRole("button", { name: "Show 5 more" }));
    const button = await screen.findByRole("button", {
      name: "Make Organization admin: Member 28",
    });
    const before = asked.length;
    await userEvent.click(button);
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Make Member 28 an Organization admin",
      }),
    );
    // Focus goes back to the row's button, which now does the opposite.
    expect(await screen.findByRole("button", { name: "Make member: Member 28" })).toHaveFocus();
    expect(
      within(screen.getByRole("row", { name: /Member 28/ })).getByText("Organization admin"),
    ).toBeInTheDocument();
    await new Promise((resolve) => setTimeout(resolve, 200));
    // Checked with its first page, not every page loaded again.
    expect(asked.slice(before).map((p) => p.get("cursor"))).toEqual([null]);
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^30 members$/);
    expect(
      within(screen.getByRole("region", { name: "Notifications" })).queryByText(
        "This list has changed since it loaded.",
      ),
    ).toBeNull();
  });

  it("takes a removed member out at once, with more than one page shown, and counts them gone", async () => {
    const asked: URLSearchParams[] = [];
    const list = numbered(30);
    useMembers(list, asked);
    server.use(
      handlers.removeMember((_, p) => {
        list.splice(
          list.findIndex((m) => m.account.id === p.accountId),
          1,
        );
      }),
    );
    renderApp("/o/contoso/members");
    await userEvent.click(await screen.findByRole("button", { name: "Show 5 more" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Member 03" }),
    );
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const before = asked.length;
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Remove Member 03" }),
    );
    await waitFor(() => {
      expect(screen.queryByRole("link", { name: "Member 03" })).toBeNull();
    });
    expect(
      within(screen.getByRole("table", { name: "Members" })).getAllByRole("link"),
    ).toHaveLength(29);
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^29 members$/);
    });
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(asked.slice(before).map((p) => p.get("cursor"))).toEqual([null]);
    expect(
      within(screen.getByRole("region", { name: "Notifications" })).queryByText(
        "This list has changed since it loaded.",
      ),
    ).toBeNull();
  });

  it("shows a member as their own page loaded them, on Back to the list", async () => {
    const list = numbered(30);
    useMembers(list);
    const member28 = list[28];
    if (!member28) throw new Error("No Member 28");
    // Someone made Member 28 an Organization admin elsewhere; their page
    // loads them so. The list's own check wouldn't find it, as they're
    // past its first page.
    server.use(handlers.member({ member: { ...member28, role: "admin" }, teams: [] }));
    renderApp("/o/contoso/members");
    await userEvent.click(await screen.findByRole("button", { name: "Show 5 more" }));
    await userEvent.click(await screen.findByRole("link", { name: "Member 28" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Member 28" })).toBeInTheDocument();
    act(() => {
      window.history.back();
    });
    const row = await screen.findByRole("row", { name: /Member 28/ });
    expect(within(row).getByText("Organization admin")).toBeInTheDocument();
  });

  it("resends and revokes open Invitations from the Invitations tab", async () => {
    const resent: (string | undefined)[] = [];
    const revoked: (string | undefined)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations),
      handlers.resendInvitation(invitation(1, "blake@contoso.example", "pending"), (_, p) => {
        resent.push(p.invitationId);
      }),
      handlers.revokeInvitation(invitation(2, "casey@contoso.example", "revoked"), (_, p) => {
        revoked.push(p.invitationId);
      }),
    );
    renderApp("/o/contoso/members?tab=invitations");
    const blake = await screen.findByRole("row", { name: /blake@contoso\.example/ });
    const table = screen.getByRole("table", { name: "Invitations" });
    expect(blake).toHaveTextContent("Pending");
    // An accepted Invitation has nothing left to do.
    const dana = within(table).getByRole("row", { name: /dana@fabrikam\.example/ });
    expect(dana).toHaveTextContent("Accepted");
    expect(within(dana).queryByRole("button")).not.toBeInTheDocument();

    await userEvent.click(
      within(blake).getByRole("button", { name: "Resend the Invitation to blake@contoso.example" }),
    );
    await waitFor(() => {
      expect(resent).toEqual([invitations.invitations[0]?.id]);
    });

    const casey = within(table).getByRole("row", { name: /casey@contoso\.example/ });
    await userEvent.click(
      within(casey).getByRole("button", { name: "More actions for casey@contoso.example" }),
    );
    const menu = await screen.findByRole("menu");
    // Revoke is last.
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Make Organization admin", "Revoke…"]);
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Revoke…" }));
    const dialog = await screen.findByRole("dialog");
    expect(revoked).toEqual([]);
    await userEvent.click(
      within(dialog).getByRole("button", {
        name: "Revoke the Invitation to casey@contoso.example",
      }),
    );
    await waitFor(() => {
      expect(revoked).toEqual([invitations.invitations[1]?.id]);
    });
  });

  it("changes the role an open Invitation gives from its ⋯, with no dialog", async () => {
    const list = [...invitations.invitations];
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: list }),
      http.put(
        "*/api/v1/orgs/:orgSlug/invitations/:invitationId/role",
        async ({ request, params }) => {
          const { role } = (await request.json()) as { role: Invitation["role"] };
          sent.push({ id: params.invitationId, role });
          const at = list.findIndex((i) => i.id === params.invitationId);
          const changed = { ...list[at], role } as Invitation;
          list[at] = changed;
          return HttpResponse.json(changed);
        },
      ),
    );
    renderApp("/o/contoso/members?tab=invitations");
    const row = await screen.findByRole("row", { name: /blake@contoso\.example/ });
    expect(within(row).getByText("Member")).toBeInTheDocument();
    const more = within(row).getByRole("button", {
      name: "More actions for blake@contoso.example",
    });
    await userEvent.click(more);
    await userEvent.click(await screen.findByRole("menuitem", { name: "Make Organization admin" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await within(row).findByText("Organization admin")).toBeInTheDocument();
    expect(
      screen.getByText(
        "The Invitation to blake@contoso.example now makes them an Organization admin.",
      ),
    ).toBeInTheDocument();
    expect(sent).toEqual([{ id: invitations.invitations[0]?.id, role: "admin" }]);
    await waitFor(() => {
      expect(more).not.toHaveAttribute("aria-busy");
    });
    expect(more).toHaveFocus();
    // And back again.
    await userEvent.click(more);
    await userEvent.click(
      await screen.findByRole("menuitem", { name: "Make Organization member" }),
    );
    expect(await within(row).findByText("Member")).toBeInTheDocument();
  });

  /** n pending Invitations, to person01@contoso.example and on, newest first. */
  const pendingInvitations = (n: number): Invitation[] =>
    Array.from({ length: n }, (_, i) =>
      invitation(i + 10, `person${String(i + 1).padStart(2, "0")}@contoso.example`, "pending"),
    );

  it("pages the Invitations, 25 at a time, with the tab's count of those pending from the API", async () => {
    const asked: URLSearchParams[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(
        {
          invitations: [
            ...pendingInvitations(30),
            invitation(3, "dana@fabrikam.example", "accepted"),
          ],
        },
        (r) => asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp("/o/contoso/members?tab=invitations");
    expect(await screen.findByRole("tab", { name: "Invitations, 30 pending" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^31 Invitations$/);
    });
    const table = screen.getByRole("table", { name: "Invitations" });
    expect(within(table).getAllByRole("row").slice(1)).toHaveLength(25);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 31");
    // One request opens the tab: its rows, its total and those pending.
    expect(asked.map((p) => p.toString())).toEqual(["limit=25"]);

    await userEvent.click(screen.getByRole("button", { name: "Show 6 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("row").slice(1)).toHaveLength(31);
    });
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing all 31");
    expect(screen.getByText("6 more Invitations shown. Showing 31 of 31.")).toBeInTheDocument();
    expect(asked.some((p) => p.get("cursor") === "at25")).toBe(true);
  });

  it("searches the Invitations by email address, in the URL, and offers Clear search when nothing matches", async () => {
    const asked: URLSearchParams[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations, (r) => asked.push(new URL(r.url).searchParams)),
    );
    renderApp("/o/contoso/members?tab=invitations");
    const search = await screen.findByRole("searchbox", { name: "Search Invitations" });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^3 Invitations$/);
    });
    await userEvent.type(search, "FABRIKAM");
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(
        /^1 of 3 Invitations · “FABRIKAM”$/,
      );
    });
    const params = new URLSearchParams(window.location.search);
    expect(params.get("tab")).toBe("invitations");
    expect(params.get("q")).toBe("FABRIKAM");
    expect(asked.some((p) => p.get("q") === "FABRIKAM" && p.get("limit") === "25")).toBe(true);
    const table = screen.getByRole("table", { name: "Invitations" });
    expect(within(table).getAllByRole("row").slice(1)).toEqual([
      within(table).getByRole("row", { name: /dana@fabrikam\.example/ }),
    ]);
    expect(within(table).getByText("fabrikam").tagName).toBe("MARK");
    // The tab still counts every pending Invitation, not the search's.
    expect(screen.getByRole("tab", { name: "Invitations, 2 pending" })).toBeInTheDocument();

    await userEvent.clear(search);
    await userEvent.type(search, "nobody");
    expect(await screen.findByText("No Invitation matches “nobody”")).toBeInTheDocument();
    expect(screen.getByText("The search looks at email addresses.")).toBeInTheDocument();
    await userEvent.click(screen.getByText("Clear search", { selector: "button" }));
    expect(search).toHaveFocus();
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^3 Invitations$/);
    });
    expect(window.location.search).toBe("?tab=invitations");
  });

  it("shows the closest Invitations when nothing matches, said to be close and not marked", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({
        ...invitations,
        close: () => [invitation(2, "casey@contoso.example", "pending")],
      }),
    );
    renderApp(`/o/contoso/members?tab=invitations&q=${encodeURIComponent("cassey")}`);
    expect(
      await screen.findByText("Nothing matches “cassey” exactly. These are close."),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(
      /^0 of 3 Invitations · “cassey” · showing the closest$/,
    );
    const casey = screen.getByRole("row", { name: /casey@contoso\.example/ });
    expect(casey.querySelector("mark")).toBeNull();
    expect(screen.queryByText(/^Showing/)).toBeNull();
  });

  it("reloads a tab's list when the tab is opened again", async () => {
    let accepted = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/contoso/members", () => {
        const list = accepted ? members.members : members.members.slice(0, 1);
        return HttpResponse.json({
          members: list,
          total: list.length,
          nextCursor: null,
          closeMatches: false,
        });
      }),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members?tab=invitations");
    expect(await screen.findByRole("tab", { name: "Members, 1" })).toBeInTheDocument();

    // Dana accepts her Invitation while the page is open.
    accepted = true;
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    expect(await screen.findByRole("row", { name: /Dana Invitee/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
  });

  it("opens the Invitations tab once an Invitation is sent from the Members tab", async () => {
    let sent = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      http.get("*/api/v1/orgs/contoso/invitations", () =>
        HttpResponse.json({
          invitations: sent ? [invitation(4, "erin@contoso.example", "pending")] : [],
          total: sent ? 1 : 0,
          pending: sent ? 1 : 0,
          nextCursor: null,
          closeMatches: false,
        }),
      ),
      handlers.createInvitation(invitation(4, "erin@contoso.example", "pending"), () => {
        sent = true;
      }),
    );
    renderApp("/o/contoso/members");
    expect(await screen.findByRole("tab", { name: "Members, 2" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    const entries = window.history.length;
    await userEvent.click(screen.getByRole("button", { name: "Invite" }));
    await userEvent.type(
      await screen.findByRole("textbox", { name: "Email address" }),
      "erin@contoso.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    expect(await screen.findByRole("tab", { name: "Invitations, 1 pending" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // The page opened the tab by itself, so it changed the entry it's on.
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=invitations");
    });
    expect(window.history.length).toBe(entries);
    expect(await screen.findByRole("row", { name: /erin@contoso\.example/ })).toHaveTextContent(
      "Pending",
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

// Changing someone's Organization role is an action, not a setting: it asks
// first in a dialog, sends nothing until its verb is pressed, and says it's
// done in a toast (#388, D11).
describe("An Organization role change", () => {
  const dana = {
    account: {
      id: "d0d0d0d0-0000-4000-8000-000000000001",
      displayName: "Dana Invitee",
      email: "dana@fabrikam.example",
      username: null,
    },
    role: "member" as const,
    joinedAt: "2026-11-02T09:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
  const withDana = (role: "admin" | "member") => ({
    members: [
      ...members.members.filter((m) => m.account.id !== dana.account.id),
      { ...dana, role },
    ],
  });

  /**
   * Opens the Members page with Dana in role, recording each role PUT's
   * body. The PUT answers with what fail says, or else 200, after a short
   * wait, so a second press of the verb would land while the first is out.
   */
  function openMembers(role: "admin" | "member", fail?: string) {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(withDana(role)),
      handlers.invitations({ invitations: [] }),
      http.put("*/api/v1/orgs/:orgSlug/members/:accountId/role", async ({ request }) => {
        const body = (await request.json()) as { role: "admin" | "member" };
        sent.push(body);
        await new Promise((resolve) => setTimeout(resolve, 50));
        if (fail !== undefined) {
          return HttpResponse.json({ code: "conflict", message: fail }, { status: 409 });
        }
        return HttpResponse.json({ ...dana, role: body.role });
      }),
    );
    renderApp("/o/contoso/members");
    return sent;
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

  it("asks before making someone an Organization admin, and Cancel or Escape sends nothing", async () => {
    const sent = openMembers("member");
    const button = await screen.findByRole("button", {
      name: "Make Organization admin: Dana Invitee",
    });

    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", {
      name: "Make Dana Invitee an Organization admin?",
    });
    expect(dialog).toHaveAccessibleDescription(
      "As an Organization admin, Dana Invitee can manage this Organization’s members, Entra tenants, Key Vaults, defaults and mail configuration, and act as a Team owner of any of its Teams.",
    );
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
    expect(screen.getByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it.each([
    {
      change: "makes someone an Organization admin",
      from: "member",
      to: "admin",
      trigger: "Make Organization admin: Dana Invitee",
      verb: "Make Dana Invitee an Organization admin",
      description: null,
      then: "Make member: Dana Invitee",
      toast: ["Made Dana Invitee an Organization admin."],
    },
    {
      change: "makes an Organization admin a member",
      from: "admin",
      to: "member",
      trigger: "Make member: Dana Invitee",
      verb: "Make Dana Invitee a member",
      description:
        "Dana Invitee stays a member of this Organization and keeps their Team roles, but is no longer an Organization admin: they can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams they don’t own.",
      then: "Make Organization admin: Dana Invitee",
      toast: ["Dana Invitee is no longer an Organization admin."],
    },
  ] as const)(
    "$change with one request once it's confirmed, and says so",
    async ({ from, to, trigger, verb, description, then, toast }) => {
      const sent = openMembers(from);
      await userEvent.click(await screen.findByRole("button", { name: trigger }));
      const dialog = screen.getByRole("dialog", { name: `${verb}?` });
      if (description !== null) expect(dialog).toHaveAccessibleDescription(description);
      expect(sent).toEqual([]);
      // What the page reloads once it's done.
      server.use(handlers.members(withDana(to)));
      // A second press, while the first is out, sends nothing more.
      await userEvent.dblClick(within(dialog).getByRole("button", { name: verb }));
      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      const region = await toasts();
      for (const line of toast) expect(region).toHaveTextContent(line);
      // Focus goes back to the row's button, which now does the opposite.
      expect(await screen.findByRole("button", { name: then })).toHaveFocus();
      await settle();
      expect(sent).toEqual([{ role: to }]);
    },
  );

  it("shows a failure in the dialog, which stays open, with no toast", async () => {
    const sent = openMembers("member", "Dana Invitee left the Organization. Reload the page.");
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Organization admin: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee an Organization admin" }),
    );
    // Escape while it's being sent leaves the dialog, to say how it ends.
    await userEvent.keyboard("{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Dana Invitee left the Organization. Reload the page.",
    );
    expect(dialog).toBeInTheDocument();
    await settle();
    expect(sent).toEqual([{ role: "admin" }]);
    expect(screen.getByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it("asks before making yourself a member, says you can't undo it, then goes to the page's title", async () => {
    const sent = openMembers("member");
    const button = await screen.findByRole("button", { name: "Make member: Avery Operator" });
    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", { name: "Make yourself a member?" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stay a member of this Organization and keep your Team roles, but you’ll no longer be an Organization admin: you can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams you don’t own, and you’ll no longer see this page. Another Organization admin can make you one again.",
    );
    expect(sent).toEqual([]);
    // Once you're a member, the page is for Organization admins only.
    server.use(handlers.getOrganization({ ...contoso, role: "member" }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Make yourself a member" }));
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(await toasts()).toHaveTextContent("You’re no longer an Organization admin.");
    await waitFor(() => {
      expect(screen.getByRole("heading", { level: 1, name: "Members" })).toHaveFocus();
    });
    await settle();
    expect(sent).toEqual([{ role: "member" }]);
  });
});
