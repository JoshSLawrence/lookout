import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type {
  OrganizationAdminEmail,
  OrganizationAdminEmailChoice,
  OrganizationAdminEmailReceives,
  OrganizationAdminExtraAddress,
} from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const path = "/o/contoso/email/organization-admins";
const api = "*/api/v1/orgs/:orgSlug/organization-admin-email";

const admins: OrganizationAdminExtraAddress = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  address: "lookout-admins@contoso.example",
  receives: { routine: true, attention: true, claimRequests: true },
  addedAt: "2026-12-01T09:00:00Z",
  lastDelivery: { status: "sent", at: "2026-12-02T09:14:00Z" },
};

const desk: OrganizationAdminExtraAddress = {
  id: "a0a0a0a0-0000-4000-8000-000000000002",
  address: "servicedesk@contoso.example",
  receives: { routine: false, attention: true, claimRequests: false },
  addedAt: "2026-12-01T09:00:00Z",
  lastDelivery: null,
};

const vendor: OrganizationAdminExtraAddress = {
  id: "a0a0a0a0-0000-4000-8000-000000000003",
  address: "oncall@fabrikam.example",
  receives: { routine: false, attention: true, claimRequests: false },
  addedAt: "2026-11-28T16:00:00Z",
  lastDelivery: { status: "failed", at: "2026-11-28T16:02:00Z" },
  blocked: "domain",
};

const blake: OrganizationAdminExtraAddress = {
  id: "a0a0a0a0-0000-4000-8000-000000000004",
  address: "blake@contoso.example",
  receives: { routine: false, attention: true, claimRequests: false },
  addedAt: "2026-11-20T10:00:00Z",
  lastDelivery: { status: "sent", at: "2026-11-21T10:00:00Z" },
  blocked: "organization_admin",
};

function email(extraAddresses: OrganizationAdminExtraAddress[]): OrganizationAdminEmail {
  return {
    admins: 2,
    receiving: { routine: 2, attention: 2, claimRequests: 2 },
    extraAddresses,
    extraAddressLimit: 20,
    allowedDomains: { anyDomain: false, domains: ["contoso.example"] },
  };
}

/** Avery, the signed-in Organization admin, who gets everything. */
const avery: OrganizationAdminEmailChoice = {
  account: { id: testMeWithOrgs.account.id, displayName: testMeWithOrgs.account.displayName },
  receives: { routine: true, attention: true, claimRequests: true },
};

/** Blake, another Organization admin, who turned off everything. */
const blakeChoice: OrganizationAdminEmailChoice = {
  account: { id: "b1b1b1b1-0000-4000-8000-000000000001", displayName: "Blake Rivera" },
  receives: { routine: false, attention: false, claimRequests: false },
};

/** Casey, who gets only Needs attention. */
const casey: OrganizationAdminEmailChoice = {
  account: { id: "b1b1b1b1-0000-4000-8000-000000000002", displayName: "Casey Liu" },
  receives: { routine: false, attention: true, claimRequests: false },
};

function useAdmin(
  body: OrganizationAdminEmail,
  choices: OrganizationAdminEmailChoice[] = [avery, blakeChoice],
) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.organizationAdminEmail(body),
    handlers.organizationAdminEmailChoices({ choices, total: choices.length, nextCursor: null }),
  );
}

/** The Organization admins' choices, once loaded: not the skeleton named the same while they load. */
async function choicesTable(card: HTMLElement) {
  await waitFor(() => {
    const table = within(card).getByRole("table", { name: "Organization admins’ choices" });
    expect(table).not.toHaveAttribute("aria-busy");
  });
  return within(card).getByRole("table", { name: "Organization admins’ choices" });
}

/** The extra addresses' table, and their count over it. */
function addressesTable(card: HTMLElement) {
  return within(card).getByRole("table", { name: "Extra addresses" });
}

async function openTab() {
  renderApp(path);
  return screen.findByRole("region", { name: "Who gets Organization admin email" });
}

/** The tab's one settings form, and its save bar. */
const theForm = () => screen.getByRole("form", { name: "Organization admin email" });
const theBar = () => within(theForm()).getByRole("region", { name: "Unsaved changes" });
/** The form's own status line, which says what each change and Save did. */
function formStatus() {
  const status = theForm().querySelector<HTMLElement>(':scope > p[role="status"]');
  if (!status) throw new Error("no status line");
  return status;
}

/** An address's switch for a group, by its accessible name, saved or not. */
function switchOf(group: string, address: string) {
  return screen.getByRole("switch", {
    name: new RegExp(`^${group} to ${address.replaceAll(".", "\\.")}( not saved)?$`),
  });
}

/** The table row of an address, found by its first switch. */
function rowOf(address: string) {
  const tr = switchOf("Routine updates", address).closest("tr");
  if (!tr) throw new Error(`no row for ${address}`);
  return tr;
}

describe("The Email page's Organization admin email tab", () => {
  it("is the Email page's last tab, for Organization admins", async () => {
    useAdmin(email([]));
    server.use(handlers.mailConnectionNotConfigured());
    renderApp("/o/contoso/email");
    const tabs = await screen.findByRole("navigation", { name: "Email" });
    expect(
      within(tabs)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["Mail connection", "Deliveries", "Extra addresses", "Organization admin email"]);
    expect(
      screen.getByText("How Contoso sends notification email, what it sent, and who else gets it."),
    ).toBeInTheDocument();
    const tab = within(tabs).getByRole("link", { name: "Organization admin email" });
    expect(tab).toHaveAttribute("href", path);
    await userEvent.click(tab);
    const card = await screen.findByRole("region", { name: "Who gets Organization admin email" });
    expect(tab).toHaveAttribute("aria-current", "page");
    expect(
      await within(card).findByText(
        "No extra addresses yet. Organization admins get what they choose without one.",
      ),
    ).toBeInTheDocument();
    expect(card).toHaveTextContent("0 of 20.");
    expect(within(card).getByRole("link", { name: "Allowed domains" })).toHaveAttribute(
      "href",
      "/o/contoso/email/extra-addresses",
    );
  });

  // admin-email.md slice 4: what slice 2 left out until admins could opt out.
  it("says each Organization admin can turn it off, and that an admin's own address follows their choices", async () => {
    useAdmin(email([admins]));
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    expect(card).toHaveTextContent(
      "Every Organization admin gets it unless they turn it off on their own Notifications page. Extra addresses get what an Organization admin switches on, and must be in the Allowed domains.",
    );
    expect(within(card).getByRole("link", { name: "Notifications page" })).toHaveAttribute(
      "href",
      "/o/contoso/notifications",
    );
    expect(card).toHaveTextContent(
      "1 of 20. An address that’s an Organization admin’s own gets nothing here: their own choices apply.",
    );
    expect(card).not.toHaveTextContent("Every Organization admin gets it.");
  });

  describe("the Organization admins' choices", () => {
    it("lists each admin by name, read-only, with the reader marked, and counts who gets each group", async () => {
      useAdmin(
        { ...email([desk]), admins: 3, receiving: { routine: 1, attention: 2, claimRequests: 1 } },
        [avery, blakeChoice, casey],
      );
      const card = await openTab();
      const table = await choicesTable(card);
      // Above the extra addresses.
      expect(
        table.compareDocumentPosition(addressesTable(card)) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(
        within(table)
          .getAllByRole("columnheader")
          .map((h) => h.textContent),
      ).toEqual(["Organization admin", "Routine updates", "Needs attention", "Claim requests"]);
      const rows = within(table).getAllByRole("row");
      // The heading, three admins and the foot.
      expect(rows.map((r) => r.textContent)).toEqual([
        "Organization adminRoutine updatesNeeds attentionClaim requests",
        "Avery Operator(you)Routine updatesOnNeeds attentionOnClaim requestsOn",
        "Blake RiveraRoutine updatesOffNeeds attentionOffClaim requestsOff",
        "Casey LiuRoutine updatesOffNeeds attentionOnClaim requestsOff",
        "Receiving1 of 32 of 31 of 3",
      ]);
      // Read-only: only the reader's own Notifications page changes them.
      expect(within(table).queryByRole("switch")).toBeNull();
      expect(within(table).queryByRole("checkbox")).toBeNull();
      // Each name opens the member's page.
      expect(within(table).getByRole("link", { name: "Blake Rivera" })).toHaveAttribute(
        "href",
        `/o/contoso/members/${blakeChoice.account.id}`,
      );
      // On a phone, the counts are a line of their own under the table.
      expect(card).toHaveTextContent(
        "Receiving: Routine updates 1 of 3 · Needs attention 2 of 3 · Claim requests 1 of 3",
      );
      // A list of 25 or fewer has no foot.
      expect(within(card).queryByRole("button", { name: /^Show \d+ more$/ })).toBeNull();
    });

    it("counts 0 of them for a group nobody gets, and warns of nothing", async () => {
      useAdmin(
        { ...email([]), admins: 2, receiving: { routine: 0, attention: 0, claimRequests: 0 } },
        [
          { ...avery, receives: { routine: false, attention: false, claimRequests: false } },
          blakeChoice,
        ],
      );
      const card = await openTab();
      const table = await choicesTable(card);
      await within(table).findByText("Blake Rivera");
      expect(within(table).getAllByRole("row").at(-1)).toHaveTextContent(
        "Receiving0 of 20 of 20 of 2",
      );
      expect(within(card).queryByRole("alert")).toBeNull();
    });

    it("pages them, 25 at a time, with the list's foot, and asks for the next page by its cursor", async () => {
      const many: OrganizationAdminEmailChoice[] = Array.from({ length: 30 }, (_, i) => ({
        account: {
          id: `c2c2c2c2-0000-4000-8000-${String(i).padStart(12, "0")}`,
          displayName: `Admin ${String(i + 1).padStart(2, "0")}`,
        },
        receives: { routine: i % 2 === 0, attention: true, claimRequests: false },
      }));
      useAdmin({
        ...email([]),
        admins: 30,
        receiving: { routine: 15, attention: 30, claimRequests: 0 },
      });
      const asked: (string | null)[] = [];
      server.use(
        http.get(`${api}/choices`, ({ request }) => {
          const url = new URL(request.url);
          const cursor = url.searchParams.get("cursor");
          asked.push(cursor);
          expect(url.searchParams.get("limit")).toBe("25");
          return HttpResponse.json(
            cursor === null
              ? { choices: many.slice(0, 25), total: 30, nextCursor: "page-2" }
              : { choices: many.slice(25), total: 30, nextCursor: null },
          );
        }),
      );
      const card = await openTab();
      const table = await choicesTable(card);
      await within(table).findByText("Admin 25");
      expect(within(table).queryByText("Admin 26")).toBeNull();
      expect(within(card).getAllByRole("status")[0]).toHaveTextContent("30 Organization admins");
      // The counts are the server's, of every admin, not of the rows shown.
      expect(within(table).getAllByRole("row").at(-1)).toHaveTextContent(
        "Receiving15 of 3030 of 300 of 30",
      );
      const more = await within(card).findByRole("button", { name: "Show 5 more" });
      await userEvent.click(more);
      expect(await within(table).findByText("Admin 30")).toBeInTheDocument();
      expect(asked).toEqual([null, "page-2"]);
      expect(card).toHaveTextContent("Showing all 30");
      // Focus goes to the first new row's link, where the button was.
      await waitFor(() => {
        expect(within(table).getByRole("link", { name: "Admin 26" })).toHaveFocus();
      });
    });

    it("says why when the choices can't load, with no table left loading", async () => {
      useAdmin(email([desk]));
      server.use(
        http.get(`${api}/choices`, () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
            { status: 500 },
          ),
        ),
      );
      const card = await openTab();
      expect(await within(card).findByRole("alert")).toHaveTextContent(
        "Lookout couldn’t reach its database. Try again.",
      );
      expect(
        within(card).queryByRole("table", { name: "Organization admins’ choices" }),
      ).toBeNull();
      expect(card.querySelector('[aria-busy="true"]')).toBeNull();
      expect(within(card).queryByText(/^Loading/)).toBeNull();
      // The extra addresses are there as ever.
      expect(
        await within(card).findByRole("table", { name: "Extra addresses" }),
      ).toBeInTheDocument();
    });
  });

  it("lists each address with a switch for each group and its last email, or why it gets nothing", async () => {
    useAdmin(email([admins, blake, vendor, desk]));
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    // Each list has its status line: the Organization admins', then the addresses'.
    expect(
      within(card)
        .getAllByRole("status")
        .map((s) => s.textContent),
    ).toEqual(["2 Organization admins", "4 extra addresses"]);
    expect(card).toHaveTextContent("4 of 20.");
    expect(
      within(addressesTable(card))
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual([
      "Address",
      "Routine updates",
      "Needs attention",
      "Claim requests",
      "Last email",
      "Actions",
    ]);

    for (const g of ["Routine updates", "Needs attention", "Claim requests"]) {
      expect(switchOf(g, admins.address)).toBeChecked();
    }
    expect(switchOf("Routine updates", desk.address)).not.toBeChecked();
    expect(switchOf("Needs attention", desk.address)).toBeChecked();
    expect(switchOf("Claim requests", desk.address)).not.toBeChecked();
    expect(rowOf(desk.address)).toHaveTextContent("Not emailed yet");
    expect(rowOf(vendor.address)).toHaveTextContent("Last email failed");

    // Blocked by its domain, a problem: a danger Pill. An Organization
    // admin's own address isn't one, as they get it as an admin: neutral,
    // as a Team's "Now a Team member" is.
    expect(rowOf(vendor.address)).toHaveTextContent(
      "Blocked: domain not allowedGets nothing: its domain isn’t one of the allowed domains",
    );
    expect(within(rowOf(vendor.address)).getByText("Blocked: domain not allowed")).toHaveClass(
      "bg-danger-soft",
    );
    expect(rowOf(blake.address)).toHaveTextContent(
      "Now an Organization adminGets nothing as an extra address: that Organization admin’s own choices apply.",
    );
    expect(within(rowOf(blake.address)).getByText("Now an Organization admin")).toHaveClass(
      "bg-neutral-soft",
    );
    // A blocked address's switches are off limits until it isn't.
    for (const a of [vendor, blake]) {
      for (const s of within(rowOf(a.address)).getAllByRole("switch")) expect(s).toBeDisabled();
    }
    for (const s of within(rowOf(desk.address)).getAllByRole("switch")) expect(s).toBeEnabled();
  });

  it("sends nothing until Save, which sends a PATCH of all three groups for each address changed", async () => {
    useAdmin(email([admins, desk]));
    const patched: { id: string; body: OrganizationAdminEmailReceives }[] = [];
    let loads = 0;
    // What the server holds, which the reload after the save reads.
    const held = new Map([admins, desk].map((a) => [a.id, a]));
    server.use(
      http.get(api, () => {
        loads++;
        return HttpResponse.json(email([...held.values()]));
      }),
      http.patch(`${api}/addresses/:addressId`, async ({ request, params }) => {
        const id = String(params.addressId);
        const body = (await request.json()) as OrganizationAdminEmailReceives;
        patched.push({ id, body });
        const was = held.get(id);
        if (!was) return new HttpResponse(null, { status: 404 });
        const now = { ...was, receives: body };
        held.set(id, now);
        return HttpResponse.json(now);
      }),
    );
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    expect(within(theForm()).queryByRole("region", { name: "Unsaved changes" })).toBeNull();

    await userEvent.click(switchOf("Routine updates", desk.address));
    await userEvent.click(switchOf("Claim requests", desk.address));
    await userEvent.click(switchOf("Routine updates", admins.address));
    expect(theBar()).toHaveTextContent("3 unsaved changes");
    expect(switchOf("Routine updates", desk.address)).toHaveAccessibleName(
      `Routine updates to ${desk.address} not saved`,
    );
    // A switch pressed back isn't a change.
    await userEvent.click(switchOf("Routine updates", admins.address));
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    expect(patched).toEqual([]);

    // Discard puts them back, and sends nothing.
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(formStatus()).toHaveTextContent("Discarded 2 changes.");
    expect(switchOf("Routine updates", desk.address)).not.toBeChecked();
    expect(switchOf("Claim requests", desk.address)).not.toBeChecked();
    expect(patched).toEqual([]);

    await userEvent.click(switchOf("Routine updates", desk.address));
    await userEvent.click(switchOf("Claim requests", desk.address));
    await userEvent.click(switchOf("Needs attention", admins.address));
    const before = loads;
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 3 changes.");
    });
    expect(patched.toSorted((a, b) => a.id.localeCompare(b.id))).toEqual([
      { id: admins.id, body: { routine: true, attention: false, claimRequests: true } },
      { id: desk.id, body: { routine: true, attention: true, claimRequests: true } },
    ]);
    // Reloaded once, after the last request.
    await waitFor(() => {
      expect(loads).toBe(before + 1);
    });
    expect(switchOf("Routine updates", desk.address)).toBeChecked();
    expect(switchOf("Routine updates", desk.address)).toHaveAccessibleName(
      `Routine updates to ${desk.address}`,
    );
    expect(switchOf("Needs attention", admins.address)).not.toBeChecked();
  });

  it("keeps what didn't save marked, with why under its row, and saves the rest", async () => {
    useAdmin(email([admins, desk]));
    server.use(
      http.patch(`${api}/addresses/:addressId`, ({ params }) => {
        if (params.addressId === admins.id) {
          return HttpResponse.json(
            { code: "not_found", message: "That extra address was removed. Reload the page." },
            { status: 404 },
          );
        }
        return HttpResponse.json({ ...desk, receives: { ...desk.receives, routine: true } });
      }),
    );
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    await userEvent.click(switchOf("Routine updates", admins.address));
    await userEvent.click(switchOf("Routine updates", desk.address));
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(
      `Saved 1 of 2 changes.What ${admins.address} gets didn’t save: That extra address was removed. Reload the page.`,
    );
    expect(switchOf("Routine updates", admins.address)).toHaveAccessibleName(
      `Routine updates to ${admins.address} not saved`,
    );
    expect(switchOf("Routine updates", admins.address)).not.toBeChecked();
    expect(switchOf("Routine updates", desk.address)).toHaveAccessibleName(
      `Routine updates to ${desk.address}`,
    );
    expect(rowOf(admins.address).nextElementSibling).toHaveTextContent(
      "That extra address was removed. Reload the page.",
    );
    expect(theBar()).toHaveTextContent("1 unsaved change");
  });

  it("adds an address with Needs attention only to start, warning what the emails name", async () => {
    useAdmin(email([desk]));
    let body: unknown;
    const added: OrganizationAdminExtraAddress = {
      ...admins,
      receives: { routine: true, attention: true, claimRequests: false },
      lastDelivery: null,
    };
    // What the server holds, which the reload after the addition reads.
    let held = [desk];
    server.use(
      http.get(api, () => HttpResponse.json(email(held))),
      handlers.addOrganizationAdminExtraAddress({ extraAddress: added, noticeSent: true }, (r) => {
        held = [added, desk];
        void r.json().then((b: unknown) => {
          body = b;
        });
      }),
    );
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    await userEvent.click(switchOf("Claim requests", desk.address));
    await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Add an address to Organization admin email",
    });
    expect(dialog).toHaveTextContent(
      "For a distribution list or shared mailbox with no Lookout Account. Someone who signs in should be made an Organization admin instead, so they can choose for themselves.",
    );
    const group = within(dialog).getByRole("group", { name: "It gets" });
    expect(within(group).getByRole("checkbox", { name: /Routine updates/ })).not.toBeChecked();
    expect(within(group).getByRole("checkbox", { name: /Needs attention/ })).toBeChecked();
    expect(within(group).getByRole("checkbox", { name: /Claim requests/ })).not.toBeChecked();
    expect(dialog).toHaveTextContent(
      "These emails name connections, Registered vaults, app registrations and Lookout’s errors. Everyone who can read this mailbox will see them.",
    );
    const field = within(dialog).getByRole("textbox", { name: "Email address" });
    expect(field).toHaveAccessibleDescription(
      "Must be at contoso.example. Organization admins choose the allowed domains.",
    );
    // Outside the Allowed domains: caught before sending.
    await userEvent.type(field, "ops@fabrikam.example");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    expect(field).toHaveAccessibleDescription(/fabrikam\.example isn’t an allowed domain/);
    expect(body).toBeUndefined();

    await userEvent.clear(field);
    await userEvent.type(field, added.address);
    await userEvent.click(within(group).getByRole("checkbox", { name: /Routine updates/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    await waitFor(() => {
      expect(body).toEqual({
        address: added.address,
        receives: { routine: true, attention: true, claimRequests: false },
      });
    });
    expect(await screen.findByText(`Added ${added.address}.`)).toBeInTheDocument();
    expect(
      screen.getByText("Lookout is emailing it now, to say it was added and what it will get."),
    ).toBeInTheDocument();
    // Shown at once, in its place, and the other change is still unsaved.
    expect(switchOf("Routine updates", added.address)).toBeChecked();
    expect(switchOf("Claim requests", added.address)).not.toBeChecked();
    expect(card).toHaveTextContent("2 of 20.");
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(switchOf("Claim requests", desk.address)).toBeChecked();
  });

  it("starts each Add afresh, with Needs attention only", async () => {
    useAdmin(email([]));
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    let dialog = await screen.findByRole("dialog");
    await userEvent.click(within(dialog).getByRole("checkbox", { name: /Needs attention/ }));
    await userEvent.click(within(dialog).getByRole("checkbox", { name: /Claim requests/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
    dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("checkbox", { name: /Needs attention/ })).toBeChecked();
    expect(within(dialog).getByRole("checkbox", { name: /Claim requests/ })).not.toBeChecked();
  });

  // Each of the API's refusals of an address, with the server's own words
  // (organizationAdminExtraFailure and extraAddressFailure, in
  // server/internal/httpapi): those about the address under its field, the
  // rest in the dialog.
  it.each([
    [
      "invalid_address",
      400,
      "That isn't one email address of at most 254 characters, such as it-team@contoso.example.",
      true,
    ],
    [
      "already_listed",
      409,
      "lookout-admins@contoso.example already gets Organization admin email as an extra address. Change what it gets in its row instead.",
      true,
    ],
    [
      "domain_not_allowed",
      400,
      "fabrikam.example isn't an allowed domain for Contoso. Ask an Organization admin to add it under Administration › Email.",
      true,
    ],
    [
      "is_organization_member",
      409,
      "lookout-admins@contoso.example is an Organization member. Make them an Organization admin instead, so they choose what they get for themselves.",
      true,
    ],
    [
      "rate_limited",
      429,
      "You've added 20 extra addresses in the last hour. Try again in 12 minutes.",
      false,
    ],
    [
      "limit_reached",
      409,
      "Organization admin email can have 20 extra addresses. Remove one first, or use a distribution list.",
      false,
    ],
    [
      "no_allowed_domains",
      409,
      "Contoso has no allowed domains yet. Ask an Organization admin to set them under Administration › Email.",
      false,
    ],
  ] as const)("says why the API refused an address: %s", async (code, status, message, onField) => {
    useAdmin(email([]));
    let posted = 0;
    server.use(
      http.post(`${api}/addresses`, () => {
        posted++;
        return HttpResponse.json({ code, message }, { status });
      }),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog");
    const field = within(dialog).getByRole("textbox", { name: "Email address" });
    await userEvent.type(field, "lookout-admins@contoso.example");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    await waitFor(() => {
      expect(posted).toBe(1);
    });
    if (onField) {
      await waitFor(() => {
        expect(field).toHaveAttribute("aria-invalid", "true");
      });
      expect(field.getAttribute("aria-describedby")).toBeTruthy();
      expect(within(dialog).getByText(message)).toBeInTheDocument();
      expect(within(dialog).queryByRole("alert")).toBeNull();
    } else {
      expect(await within(dialog).findByRole("alert")).toHaveTextContent(message);
      expect(field).not.toHaveAttribute("aria-invalid", "true");
    }
    // Nothing was added, and the dialog stays.
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(card).toHaveTextContent("0 of 20.");
  });

  /** n extra addresses, each at contoso.example. */
  const many = (n: number) =>
    Array.from({ length: n }, (_, i) => ({
      ...desk,
      id: `a0a0a0a0-0000-4000-8000-0000000001${String(i).padStart(2, "0")}`,
      address: `list-${String(i)}@contoso.example`,
    }));

  it("can add a 20th", async () => {
    useAdmin(email(many(19)));
    const card = await openTab();
    expect(await within(card).findByRole("button", { name: "Add an address" })).toBeEnabled();
    expect(card).toHaveTextContent("19 of 20.");
  });

  it("can't add a 21st", async () => {
    useAdmin(email(many(20)));
    const card = await openTab();
    expect(await within(card).findByRole("button", { name: "Add an address" })).toBeDisabled();
    expect(card).toHaveTextContent("20 of 20.");
  });

  it("can't add any while no domain is allowed, and says why", async () => {
    useAdmin({ ...email([]), allowedDomains: { anyDomain: false, domains: [] } });
    const card = await openTab();
    const add = await within(card).findByRole("button", { name: "Add an address" });
    expect(add).toBeDisabled();
    expect(add).toHaveAttribute("title", expect.stringMatching(/No domain is allowed/));
  });

  it("removes an address after asking, and takes its unsaved change with it", async () => {
    useAdmin(email([admins, desk]));
    let removed = "";
    let release = () => {};
    // What the server holds, which the reload after the removal reads.
    let held = [admins, desk];
    server.use(
      http.get(api, () => HttpResponse.json(email(held))),
      http.delete(
        `${api}/addresses/:addressId`,
        ({ params }) =>
          new Promise<Response>((resolve) => {
            removed = String(params.addressId);
            release = () => {
              held = held.filter((a) => a.id !== removed);
              resolve(new HttpResponse(null, { status: 204 }));
            };
          }),
      ),
    );
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    await userEvent.click(switchOf("Routine updates", desk.address));
    await userEvent.click(switchOf("Routine updates", admins.address));
    expect(theBar()).toHaveTextContent("2 unsaved changes");

    await userEvent.click(within(card).getByRole("button", { name: `Remove ${desk.address}` }));
    const dialog = await screen.findByRole("dialog", { name: `Remove ${desk.address}?` });
    expect(dialog).toHaveTextContent(
      "It stops getting Organization admin email at once. Lookout doesn’t email it to say so.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: `Remove ${desk.address}` }));
    // Out of the form as it's confirmed: its change neither counts nor sends.
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("1 unsaved change");
    });
    // It shows what's saved meanwhile.
    expect(switchOf("Routine updates", desk.address)).not.toBeChecked();
    expect(switchOf("Routine updates", desk.address)).toBeDisabled();
    release();
    expect(await screen.findByText(`Removed ${desk.address}.`)).toBeInTheDocument();
    expect(screen.getByText("It gets no more Organization admin email.")).toBeInTheDocument();
    expect(removed).toBe(desk.id);
    expect(within(card).queryByRole("switch", { name: new RegExp(desk.address) })).toBeNull();
    expect(card).toHaveTextContent("1 of 20.");
    expect(switchOf("Routine updates", admins.address)).not.toBeChecked();
    expect(theBar()).toHaveTextContent("1 unsaved change");
  });

  it("puts an address back in the form, as saved, when its removal fails, with why under its row", async () => {
    useAdmin(email([admins, desk]));
    server.use(
      http.delete(`${api}/addresses/:addressId`, () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t remove that. Try again." },
          { status: 500 },
        ),
      ),
    );
    const card = await openTab();
    await within(card).findByRole("table", { name: "Extra addresses" });
    await userEvent.click(switchOf("Routine updates", desk.address));
    await userEvent.click(switchOf("Claim requests", admins.address));
    expect(theBar()).toHaveTextContent("2 unsaved changes");

    await userEvent.click(within(card).getByRole("button", { name: `Remove ${desk.address}` }));
    const dialog = await screen.findByRole("dialog", { name: `Remove ${desk.address}?` });
    await userEvent.click(within(dialog).getByRole("button", { name: `Remove ${desk.address}` }));

    // Still listed, why under its row, and back in the form as saved: its
    // change went with the removal; the other address's stays.
    await waitFor(() => {
      expect(rowOf(desk.address).nextElementSibling).toHaveTextContent(
        "Lookout couldn’t remove that. Try again.",
      );
    });
    expect(switchOf("Routine updates", desk.address)).toBeEnabled();
    expect(switchOf("Routine updates", desk.address)).not.toBeChecked();
    expect(switchOf("Routine updates", desk.address)).toHaveAccessibleName(
      `Routine updates to ${desk.address}`,
    );
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(switchOf("Claim requests", admins.address)).not.toBeChecked();
    expect(card).toHaveTextContent("2 of 20.");
    expect(screen.queryByText(`Removed ${desk.address}.`)).toBeNull();
    // Its switches are settings again: a change to it counts.
    await userEvent.click(switchOf("Needs attention", desk.address));
    expect(theBar()).toHaveTextContent("2 unsaved changes");
  });

  it("is never shown to, or asked of the API for, anyone but an Organization admin", async () => {
    const asked: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      http.get(api, ({ request }) => {
        asked.push(request.url);
        return new HttpResponse(null, { status: 403 });
      }),
    );
    renderApp("/o/fabrikam/email/organization-admins");
    expect(
      await screen.findByText(/Only Organization admins can see how Fabrikam sends/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Who gets Organization admin email" })).toBeNull();
    expect(screen.queryByRole("navigation", { name: "Email" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Add an address" })).toBeNull();
    expect(asked).toEqual([]);
  });
});
