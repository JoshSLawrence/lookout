import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type {
  OrganizationDigest,
  OrganizationDigestExtra,
  OrganizationDigestExtraAddress,
} from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const leadership: OrganizationDigestExtraAddress = {
  id: "f0f0f0f0-0000-4000-8000-000000000001",
  address: "it-leadership@contoso.example",
  version: "member",
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: { status: "sent", at: "2026-11-16T09:01:00Z" },
};

const identity: OrganizationDigestExtraAddress = {
  id: "f0f0f0f0-0000-4000-8000-000000000002",
  address: "identity-admins@contoso.example",
  version: "admin",
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: null,
};

const vendor: OrganizationDigestExtraAddress = {
  id: "f0f0f0f0-0000-4000-8000-000000000003",
  address: "ops@fabrikam.example",
  version: "member",
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: { status: "failed", at: "2026-11-16T09:01:00Z" },
  blocked: "domain",
};

function extra(addresses: OrganizationDigestExtraAddress[]): OrganizationDigestExtra {
  return {
    schedule: {
      cadence: "weekly",
      time: "08:00",
      weekday: "monday",
      monthDay: 1,
      timeZone: "Europe/London",
      nextDigestAt: addresses.length > 0 ? "2026-11-23T08:00:00Z" : null,
    },
    addresses,
    limit: 20,
    allowedDomains: { anyDomain: false, domains: ["contoso.example"] },
  };
}

function useAdmin(body: OrganizationDigestExtra) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.organizationDigestExtra(body),
    // The tab's Allowed domains card, which allows what the digest says.
    handlers.extraAddressSettings({
      anyDomain: body.allowedDomains.anyDomain,
      domains: body.allowedDomains.domains,
      notificationContact: null,
      suggestions: [],
      senderDomain: "contoso.example",
      version: 1,
    }),
  );
}

async function openTab() {
  renderApp("/o/contoso/email/extra-addresses");
  return screen.findByRole("region", { name: "Organization digest" });
}

/** The tab's one settings form, and its save bar. */
const theForm = () => screen.getByRole("form", { name: "Extra addresses" });
const theBar = () => within(theForm()).getByRole("region", { name: "Unsaved changes" });
/** The form's own status line, which says what each change and Save did. */
function formStatus() {
  const status = theForm().querySelector<HTMLElement>(':scope > p[role="status"]');
  if (!status) throw new Error("no status line");
  return status;
}

describe("The Organization digest's extra addresses", () => {
  it("is the Email page's third tab, for Organization admins", async () => {
    useAdmin(extra([]));
    server.use(handlers.mailConnectionNotConfigured(), handlers.deliveries({ deliveries: [] }));
    renderApp("/o/contoso/email");
    const tabs = await screen.findByRole("navigation", { name: "Email" });
    const tab = within(tabs).getByRole("link", { name: "Extra addresses" });
    expect(tab).toHaveAttribute("href", "/o/contoso/email/extra-addresses");
    await userEvent.click(tab);
    const card = await screen.findByRole("region", { name: "Organization digest" });
    expect(tab).toHaveAttribute("aria-current", "page");
    expect(await within(card).findByText(/No extra addresses yet/)).toBeInTheDocument();
    expect(card).toHaveTextContent("Mondays at 08:00, Europe/London.");
    expect(card).toHaveTextContent("0 of 20.");
  });

  it("lists each address with its version and last email, or why it gets nothing", async () => {
    useAdmin(extra([identity, leadership, vendor]));
    const card = await openTab();
    // Once loaded: while loading, a skeleton table has the same name.
    await within(card).findByRole("combobox", { name: `Version for ${leadership.address}` });
    const table = within(card).getByRole("table", { name: "Extra addresses" });
    const row = (name: string) => {
      // The address may break before its @, so find it by its version.
      const tr = within(table)
        .getByRole("combobox", { name: `Version for ${name}` })
        .closest("tr");
      if (!tr) throw new Error(`no row for ${name}`);
      return tr;
    };
    expect(
      within(row(leadership.address)).getByRole("combobox", {
        name: `Version for ${leadership.address}`,
      }),
    ).toHaveValue("member");
    expect(within(row(identity.address)).getByRole("combobox")).toHaveValue("admin");
    expect(row(identity.address)).toHaveTextContent("Not emailed yet");
    expect(row(vendor.address)).toHaveTextContent(
      "Blocked: domain not allowedGets nothing: its domain isn’t one of the allowed domains, which Organization admins choose under Administration › Email.",
    );
    expect(card).toHaveTextContent("3 of 20.");
    expect(card).toHaveTextContent("Next:");
  });

  it("adds an address with the Member version, warning before the Admin one", async () => {
    useAdmin(extra([]));
    let body: unknown;
    server.use(
      handlers.addOrganizationDigestExtraAddress(
        { extraAddress: identity, noticeSent: true },
        (r) => {
          void r.json().then((b: unknown) => {
            body = b;
          });
        },
      ),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Add an address to the Organization digest",
    });
    expect(within(dialog).getByRole("radio", { name: /Member/ })).toBeChecked();
    expect(within(dialog).queryByText(/names your Entra connections/)).toBeNull();
    // An address outside the domain is caught before sending.
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Email address" }),
      "ops@fabrikam.example",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    expect(
      await within(dialog).findByText(
        /fabrikam\.example isn’t an allowed domain\. Ask an Organization admin to add it under Administration › Email\./,
      ),
    ).toBeInTheDocument();
    expect(body).toBeUndefined();

    const input = within(dialog).getByRole("textbox", { name: "Email address" });
    await userEvent.clear(input);
    await userEvent.type(input, identity.address);
    await userEvent.click(within(dialog).getByRole("radio", { name: /Admin/ }));
    expect(
      within(dialog).getByText(
        "The Admin version names your Entra connections and their problems. Everyone who can read this mailbox will see it.",
      ),
    ).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    await waitFor(() => {
      expect(body).toEqual({ address: identity.address, version: "admin" });
    });
    expect(await screen.findByText(`Added ${identity.address}.`)).toBeInTheDocument();
  });

  it("shows an address added at once, in its place, before the list loads again", async () => {
    useAdmin(extra([leadership]));
    let holding = false;
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      handlers.addOrganizationDigestExtraAddress({ extraAddress: identity, noticeSent: true }),
      http.get("*/api/v1/orgs/:orgSlug/organization-digest/extra", async () => {
        if (holding) await held;
      }),
    );
    const card = await openTab();
    await within(card).findByRole("combobox", { name: `Version for ${leadership.address}` });
    holding = true;
    await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Add an address to the Organization digest",
    });
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Email address" }),
      identity.address,
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    expect(await screen.findByText(`Added ${identity.address}.`)).toBeInTheDocument();
    // Where the server puts it, by address, though the reload isn't answered.
    const versions = within(within(card).getByRole("table", { name: "Extra addresses" }))
      .getAllByRole("combobox")
      .map((c) => c.getAttribute("aria-label"));
    expect(versions).toEqual([
      `Version for ${identity.address}`,
      `Version for ${leadership.address}`,
    ]);
    expect(card).toHaveTextContent("2 of 20.");
    release();
  });

  it("says why the server refused an address, under the field", async () => {
    useAdmin(extra([]));
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/organization-digest/extra/addresses", () =>
        HttpResponse.json(
          {
            code: "is_organization_member",
            message:
              "blake@contoso.example is an Organization member. They can turn on the Organization digest for themselves, on their Notifications page.",
          },
          { status: 409 },
        ),
      ),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Email address" }),
      "blake@contoso.example",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    expect(await within(dialog).findByText(/is an Organization member/)).toBeInTheDocument();
  });

  it("changes an address's version with the page's Save, warning under the table first, and removes it at once", async () => {
    useAdmin(extra([leadership]));
    const patched: unknown[] = [];
    let removed = false;
    // What the server holds, which the reload after the save reads.
    let held = leadership;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/organization-digest/extra", () =>
        HttpResponse.json(extra([held])),
      ),
      http.patch(
        "*/api/v1/orgs/:orgSlug/organization-digest/extra/addresses/:addressId",
        async ({ request }) => {
          const body = (await request.json()) as { version: "member" | "admin" };
          patched.push(body);
          held = { ...held, version: body.version };
          return HttpResponse.json(held);
        },
      ),
      handlers.removeOrganizationDigestExtraAddress(() => {
        removed = true;
      }),
    );
    const card = await openTab();
    const select = await within(card).findByRole("combobox", {
      name: `Version for ${leadership.address}`,
    });
    // The Admin version doesn't ask in a dialog: a warning under the table
    // says who will read it, and the Save confirms it.
    await userEvent.selectOptions(select, "admin");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(select).toHaveAccessibleName(`Version for ${leadership.address} not saved`);
    const warning = `The Admin version names your Entra connections and their problems. Everyone who can read ${leadership.address} will see them.`;
    expect(card).toHaveTextContent(warning);
    expect(select).toHaveAccessibleDescription(warning);
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(patched).toEqual([]);

    // Discard puts it back, and sends nothing.
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(select).toHaveValue("member");
    expect(card).not.toHaveTextContent("Everyone who can read");
    expect(patched).toEqual([]);

    await userEvent.selectOptions(select, "admin");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(patched).toEqual([{ version: "admin" }]);
    expect(select).toHaveValue("admin");
    expect(select).toHaveAccessibleName(`Version for ${leadership.address}`);
    expect(card).not.toHaveTextContent("Everyone who can read");
    // The bar says it saved, and nothing else does.
    expect(screen.queryByText(`${leadership.address} gets the Admin version.`)).toBeNull();

    await userEvent.click(
      within(card).getByRole("button", { name: `Remove ${leadership.address}` }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: `Remove ${leadership.address}` }),
    );
    await waitFor(() => {
      expect(removed).toBe(true);
    });
  });

  it("names every address changed to the Admin version in one warning", async () => {
    const second = {
      ...leadership,
      id: "f0f0f0f0-0000-4000-8000-000000000004",
      address: "ops@contoso.example",
    };
    useAdmin(extra([leadership, second]));
    const card = await openTab();
    for (const a of [leadership, second]) {
      await userEvent.selectOptions(
        await within(card).findByRole("combobox", { name: `Version for ${a.address}` }),
        "admin",
      );
    }
    expect(card).toHaveTextContent(
      `Everyone who can read ${leadership.address} or ${second.address} will see them.`,
    );
    expect(theBar()).toHaveTextContent("2 unsaved changes");
  });

  it("changes the schedule they share", async () => {
    useAdmin(extra([leadership]));
    let saved: unknown;
    server.use(
      handlers.setOrganizationDigestExtraSchedule(
        {
          cadence: "daily",
          time: "07:30",
          weekday: "monday",
          monthDay: 1,
          timeZone: "Europe/London",
          nextDigestAt: null,
        },
        (r) => {
          void r.json().then((b: unknown) => {
            saved = b;
          });
        },
      ),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Change schedule" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.selectOptions(
      within(dialog).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    const time = within(dialog).getByLabelText("Time of day");
    await userEvent.clear(time);
    await userEvent.type(time, "07:30");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(saved).toEqual({ cadence: "daily", time: "07:30", weekday: "monday", monthDay: 1 });
    });
  });

  it("makes the schedule monthly, on a day of the month", async () => {
    useAdmin(extra([leadership]));
    let saved: unknown;
    server.use(
      handlers.setOrganizationDigestExtraSchedule(
        {
          cadence: "monthly",
          time: "08:00",
          weekday: "monday",
          monthDay: 31,
          timeZone: "Europe/London",
          nextDigestAt: "2026-11-30T08:00:00Z",
        },
        (r) => {
          void r.json().then((b: unknown) => {
            saved = b;
          });
        },
      ),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Change schedule" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.selectOptions(
      within(dialog).getByRole("combobox", { name: "How often" }),
      "monthly",
    );
    expect(within(dialog).queryByRole("combobox", { name: "Day" })).toBeNull();
    const day = within(dialog).getByRole("combobox", { name: "Day of the month" });
    expect(day).toHaveValue("1");
    await userEvent.selectOptions(day, "31");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(saved).toEqual({ cadence: "monthly", time: "08:00", weekday: "monday", monthDay: 31 });
    });
  });

  it("says when a monthly schedule goes out", async () => {
    const body = extra([leadership]);
    useAdmin({ ...body, schedule: { ...body.schedule, cadence: "monthly", monthDay: 15 } });
    const card = await openTab();
    await within(card).findByRole("button", { name: "Change schedule" });
    expect(card).toHaveTextContent("Monthly on the 15th at 08:00, Europe/London.");
  });

  it("has nothing to save when what the schedule shows is what's saved", async () => {
    const body = extra([leadership]);
    useAdmin({ ...body, schedule: { ...body.schedule, cadence: "daily" } });
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Change schedule" }));
    const dialog = await screen.findByRole("dialog");
    const often = within(dialog).getByRole("combobox", { name: "How often" });
    // A Day picked, then hidden again by the saved cadence, Daily.
    await userEvent.selectOptions(often, "weekly");
    await userEvent.selectOptions(within(dialog).getByRole("combobox", { name: "Day" }), "friday");
    await userEvent.selectOptions(often, "daily");
    expect(within(dialog).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("saves the saved value of a schedule field its cadence hides", async () => {
    const body = extra([leadership]);
    useAdmin({ ...body, schedule: { ...body.schedule, cadence: "daily" } });
    let saved: unknown;
    server.use(
      handlers.setOrganizationDigestExtraSchedule(
        { ...body.schedule, cadence: "daily", time: "09:45" },
        (r) => {
          void r.json().then((b: unknown) => {
            saved = b;
          });
        },
      ),
    );
    const card = await openTab();
    await userEvent.click(await within(card).findByRole("button", { name: "Change schedule" }));
    const dialog = await screen.findByRole("dialog");
    const often = within(dialog).getByRole("combobox", { name: "How often" });
    await userEvent.selectOptions(often, "weekly");
    await userEvent.selectOptions(within(dialog).getByRole("combobox", { name: "Day" }), "friday");
    await userEvent.selectOptions(often, "daily");
    const time = within(dialog).getByLabelText("Time of day");
    await userEvent.clear(time);
    await userEvent.type(time, "09:45");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    // The saved Day, not the hidden Friday.
    await waitFor(() => {
      expect(saved).toEqual({ cadence: "daily", time: "09:45", weekday: "monday", monthDay: 1 });
    });
  });

  it("says why a version didn't save under its row, keeps it marked, and saves the rest", async () => {
    useAdmin(extra([leadership, identity]));
    const patched: string[] = [];
    server.use(
      http.patch(
        "*/api/v1/orgs/:orgSlug/organization-digest/extra/addresses/:addressId",
        ({ params }) => {
          patched.push(String(params.addressId));
          if (params.addressId === leadership.id) {
            return HttpResponse.json(
              { code: "not_found", message: "That extra address was removed. Reload the page." },
              { status: 404 },
            );
          }
          return HttpResponse.json({ ...identity, version: "member" });
        },
      ),
    );
    const card = await openTab();
    const first = await within(card).findByRole("combobox", {
      name: `Version for ${leadership.address}`,
    });
    const second = within(card).getByRole("combobox", { name: `Version for ${identity.address}` });
    await userEvent.selectOptions(first, "admin");
    // Back to the Member version: no warning, and nothing asks.
    await userEvent.selectOptions(second, "member");
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(
      `Saved 1 of 2 changes.The version for ${leadership.address} didn’t save: That extra address was removed. Reload the page.`,
    );
    expect(patched.toSorted()).toEqual([leadership.id, identity.id].toSorted());
    expect(first).toHaveAccessibleName(`Version for ${leadership.address} not saved`);
    expect(second).toHaveAccessibleName(`Version for ${identity.address}`);
    const row = first.closest("tr")?.nextElementSibling;
    expect(row).toHaveTextContent("That extra address was removed. Reload the page.");
    expect(theBar()).toHaveTextContent("1 unsaved change");
  });

  it("takes an address being removed out of the form, with its unsaved change", async () => {
    const second = { ...identity, version: "member" as const };
    useAdmin(extra([leadership, second]));
    let release = () => {};
    server.use(
      http.delete(
        "*/api/v1/orgs/:orgSlug/organization-digest/extra/addresses/:addressId",
        () =>
          new Promise<Response>((resolve) => {
            release = () => {
              resolve(new HttpResponse(null, { status: 204 }));
            };
          }),
      ),
    );
    const card = await openTab();
    await userEvent.selectOptions(
      await within(card).findByRole("combobox", { name: `Version for ${leadership.address}` }),
      "admin",
    );
    await userEvent.selectOptions(
      within(card).getByRole("combobox", { name: `Version for ${second.address}` }),
      "admin",
    );
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    await userEvent.click(
      within(card).getByRole("button", { name: `Remove ${leadership.address}` }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: `Remove ${leadership.address}` }),
    );
    // Out of the form as it's confirmed: its change neither counts nor warns.
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("1 unsaved change");
    });
    expect(card).toHaveTextContent(`Everyone who can read ${second.address} will see them.`);
    expect(card).not.toHaveTextContent(`read ${leadership.address}`);
    release();
    expect(await screen.findByText(`Removed ${leadership.address}.`)).toBeInTheDocument();
  });

  it("is never shown to, or asked of the API for, anyone but an Organization admin", async () => {
    const asked: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      http.get("*/api/v1/orgs/:orgSlug/organization-digest/extra", ({ request }) => {
        asked.push(request.url);
        return new HttpResponse(null, { status: 403 });
      }),
    );
    renderApp("/o/fabrikam/email/extra-addresses");
    expect(
      await screen.findByText(/Only Organization admins can see how Fabrikam sends/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Organization digest" })).toBeNull();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByRole("button", { name: "Add an address" })).toBeNull();
    expect(asked).toEqual([]);
  });
});

describe("The Organization digest card, for an Organization admin", () => {
  const digest: OrganizationDigest = {
    cadence: "weekly",
    time: "08:00",
    weekday: "monday",
    monthDay: 1,
    timeZone: "Europe/London",
    nextDigestAt: "2026-11-23T08:00:00Z",
    recipients: 15,
    extraAddresses: 3,
    sendsToRecipientsLeft: 3,
  };

  function useNotifications(d: OrganizationDigest) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.organizationDigest(d),
      handlers.myTeams(),
      handlers.myTeamEmail({ timeZone: "UTC", teams: [] }),
      handlers.mySubscriptions({ subscriptions: [] }),
      // What an Organization admin gets as one, for the page's As an Organization admin.
      handlers.myOrganizationAdminEmail({
        receives: { routine: true, attention: true, claimRequests: true },
      }),
    );
  }

  it("says the digest also goes to its extra addresses, and links to them", async () => {
    useNotifications(digest);
    renderApp("/o/contoso/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    expect(await within(card).findByText(/also goes to 3 extra addresses/)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Manage" })).toHaveAttribute(
      "href",
      "/o/contoso/email/extra-addresses",
    );
  });

  it("counts members and extra addresses in Send now, as recipients", async () => {
    useNotifications(digest);
    server.use(
      handlers.sendOrganizationDigest({
        to: "recipients",
        recipients: 15,
        builtAt: "2026-11-21T14:05:00Z",
      }),
    );
    renderApp("/o/contoso/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(
      "The 12 members who turned it on, and 3 extra addresses. Each member gets their own, for their own period.",
    );
    await userEvent.click(within(dialog).getByRole("radio", { name: /Everyone who receives it/ }));
    expect(
      within(dialog).getByRole("button", { name: "Send to 15 recipients" }),
    ).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to 15 recipients" }));
    expect(
      await screen.findByText("Sent the Organization digest to 15 recipients."),
    ).toBeInTheDocument();
  });

  it("says nothing of extra addresses to a member", async () => {
    useNotifications({ ...digest, recipients: null, extraAddresses: null });
    renderApp("/o/contoso/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    await within(card).findByRole("button", { name: "Send now" });
    expect(card).not.toHaveTextContent(/extra address/i);
    expect(within(card).queryByRole("link", { name: "Manage" })).toBeNull();
  });
});
