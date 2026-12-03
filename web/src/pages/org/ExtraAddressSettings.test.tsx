import type { QueryClient } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type { ExtraAddressSettings, OrganizationDigestExtra } from "../../api/client";
import { SAVE_TIMEOUT_MS, tooSlow } from "../../components/ui/useSettingsForm";
import { contoso, handlers, testMe, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type Sent = Parameters<NonNullable<Parameters<typeof handlers.setExtraAddressSettings>[1]>>[0];

const settings: ExtraAddressSettings = {
  anyDomain: false,
  domains: ["contoso.example", "contoso.onmicrosoft.example"],
  notificationContact: null,
  suggestions: [
    { domain: "contoso.example", members: 12 },
    { domain: "fabrikam.example", members: 3 },
    { domain: "partner.example", members: 1 },
  ],
  senderDomain: "contoso.example",
  version: 4,
};

const noExtra: OrganizationDigestExtra = {
  schedule: {
    cadence: "weekly",
    time: "08:00",
    weekday: "monday",
    monthDay: 1,
    timeZone: "Europe/London",
    nextDigestAt: null,
  },
  addresses: [],
  limit: 20,
  allowedDomains: { anyDomain: false, domains: settings.domains },
};

function useAdmin(body: ExtraAddressSettings, wouldBlock = 0, sent: Sent[] = []) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.organizationDigestExtra(noExtra),
    handlers.extraAddressSettings(body),
    handlers.setExtraAddressSettings(wouldBlock, (b) => sent.push(b)),
  );
  return sent;
}

/** The query client of the app the last openCard rendered. */
let client: QueryClient | undefined;

async function openCard() {
  client = renderApp("/o/contoso/email/extra-addresses").queryClient;
  const card = await screen.findByRole("region", { name: "Allowed domains" });
  await within(card).findByRole("list", { name: "Allowed domains" });
  return card;
}

/** The tab's one settings form, and its save bar. */
const theForm = () => screen.getByRole("form", { name: "Extra addresses" });
const bar = () => within(theForm()).queryByRole("region", { name: "Unsaved changes" });
const theBar = () => within(theForm()).getByRole("region", { name: "Unsaved changes" });
const save = () => userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
/** The form's own status line, which says what each change and Save did. */
function formStatus() {
  const status = theForm().querySelector<HTMLElement>(':scope > p[role="status"]');
  if (!status) throw new Error("no status line");
  return status;
}
const allow = (card: HTMLElement, domain: string, members: string) =>
  userEvent.click(
    within(card).getByRole("button", {
      name: new RegExp(`^Allow ?${domain.replaceAll(".", "\\.")} ?· ${members}$`),
    }),
  );

describe("The Allowed domains and the Notification contact", () => {
  it("lists the allowed domains, the sender's marked, and suggests the others members use", async () => {
    useAdmin(settings);
    const card = await openCard();
    const domains = within(card).getByRole("list", { name: "Allowed domains" });
    expect(
      within(domains)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["contoso.example · sender", "contoso.onmicrosoft.example"]);
    const suggested = within(card).getByRole("list", { name: "Domains your members use" });
    expect(
      within(suggested)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Allow fabrikam.example · 3 members", "Allow partner.example · 1 member"]);
    expect(within(card).getByRole("switch", { name: "Any domain" })).not.toBeChecked();
    expect(within(card).queryByRole("alert")).toBeNull();
    expect(card).toHaveTextContent(
      "Extra addresses on Teams, the Organization digest, Organization admin email and Rotation bindings must be at one of these.",
    );
  });

  it("adds a suggested domain with one press, and a typed one once it's a domain, saving both with one Save", async () => {
    const sent = useAdmin(settings);
    const card = await openCard();
    await allow(card, "fabrikam.example", "3 members");
    // Nothing is sent until Save.
    expect(sent).toEqual([]);
    const list = within(card).getByRole("list", { name: "Allowed domains not saved" });
    expect(within(list).getByText("fabrikam.example")).toBeInTheDocument();
    expect(theBar()).toHaveTextContent("1 unsaved change");

    const field = within(card).getByRole("textbox", { name: "Add a domain" });
    await userEvent.type(field, "*.tailspin.example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    expect(field).toHaveAccessibleDescription(/no wildcards/);
    await userEvent.clear(field);
    await userEvent.type(field, "ops@tailspin.example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    expect(field).toHaveAccessibleDescription(/only the part of the address after the @/);
    await userEvent.clear(field);
    // Enter in the field adds, and doesn't save the page.
    await userEvent.type(field, "@Tailspin.Example{Enter}");
    expect(within(list).getByText("tailspin.example")).toBeInTheDocument();
    expect(field).toHaveValue("");
    expect(sent).toEqual([]);
    // The list is one setting, however many domains it gains.
    expect(theBar()).toHaveTextContent("1 unsaved change");

    await save();
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    // Widening allows more, so no dry run: one PUT.
    expect(sent).toEqual([
      {
        anyDomain: false,
        domains: [
          "contoso.example",
          "contoso.onmicrosoft.example",
          "fabrikam.example",
          "tailspin.example",
        ],
        notificationContact: "",
        dryRun: false,
        version: 4,
      },
    ]);
  });

  it("isn't a change once a removed domain is allowed again, wherever it's put back", async () => {
    useAdmin(settings);
    const card = await openCard();
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    expect(theBar()).toHaveTextContent("1 unsaved change");
    // Focus goes to the next chip's button, not the page.
    expect(
      within(card).getByRole("button", { name: "Remove contoso.onmicrosoft.example" }),
    ).toHaveFocus();
    await userEvent.type(
      within(card).getByRole("textbox", { name: "Add a domain" }),
      "contoso.example{Enter}",
    );
    expect(bar()).toBeNull();
    const list = within(card).getByRole("list", { name: "Allowed domains" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["contoso.example · sender", "contoso.onmicrosoft.example"]);
  });

  it("asks the server what a removal blocks at Save, and saves only once Block is pressed", async () => {
    const sent = useAdmin(settings, 3);
    const card = await openCard();
    await userEvent.click(
      within(card).getByRole("button", { name: "Remove contoso.onmicrosoft.example" }),
    );
    // Nothing is asked, or sent, until Save.
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent).toEqual([]);
    await save();
    const dialog = await screen.findByRole("dialog", {
      name: "Remove contoso.onmicrosoft.example?",
    });
    expect(dialog).toHaveTextContent(
      "This blocks 3 extra addresses, on Teams, the Organization digest, Organization admin email or Rotation bindings.",
    );
    // Behind the question, which hides the page, nothing is being saved yet.
    const behind = screen.getByRole("form", { name: "Extra addresses", hidden: true });
    expect(
      within(behind).getByRole("region", { name: "Unsaved changes", hidden: true }),
    ).toHaveTextContent("Checking 1 change…");
    expect(behind.querySelector(':scope > p[role="status"]')).toHaveTextContent(
      "Checking 1 change…",
    );
    expect(sent).toEqual([
      {
        anyDomain: false,
        domains: ["contoso.example"],
        notificationContact: "",
        dryRun: true,
        version: 4,
      },
    ]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Block 3 extra addresses" }));
    // The bar says how many the save blocked, as the API counted them.
    const blocked =
      "Saved 1 change. 3 extra addresses now get nothing until their domains are allowed again.";
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent(blocked);
    });
    expect(theBar()).toHaveTextContent(blocked);
    expect(sent.at(-1)).toEqual({
      anyDomain: false,
      domains: ["contoso.example"],
      notificationContact: "",
      dryRun: false,
      version: 4,
    });
    expect(sent).toHaveLength(2);
  });

  it("saves a removal that blocks nothing without asking", async () => {
    const sent = useAdmin(settings, 0);
    const card = await openCard();
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    await save();
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent(/^Saved 1 change\.$/);
    });
    expect(sent.map((b) => b.dryRun)).toEqual([true, false]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("reloads every list whose addresses the domains can block once they save, Organization admin email's too", async () => {
    useAdmin(settings, 0);
    const card = await openCard();
    // Loaded elsewhere earlier, such as on the Organization admin email tab.
    const adminEmail = ["orgs", "contoso", "organization-admin-email"];
    client?.setQueryData(adminEmail, {
      extraAddresses: [],
      extraAddressLimit: 20,
      allowedDomains: { anyDomain: false, domains: settings.domains },
    });
    expect(client?.getQueryState(adminEmail)?.isInvalidated).toBe(false);
    await allow(card, "fabrikam.example", "3 members");
    await save();
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    await waitFor(() => {
      expect(client?.getQueryState(adminEmail)?.isInvalidated).toBe(true);
    });
  });

  it("fails the Save, rather than checking for good, when the dry run gets no answer in 30 seconds", async () => {
    useAdmin(settings);
    server.use(
      http.put(
        "*/api/v1/orgs/:orgSlug/extra-address-settings",
        () => new Promise<never>(() => undefined),
      ),
    );
    const card = await openCard();
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    vi.useFakeTimers();
    try {
      fireEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      await vi.advanceTimersByTimeAsync(SAVE_TIMEOUT_MS - 1);
      expect(theBar()).toHaveTextContent("Checking 1 change…");
      await vi.advanceTimersByTimeAsync(1);
    } finally {
      vi.useRealTimers();
    }
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      `Nothing was saved.The Allowed domains and the Notification contact didn’t save: ${tooSlow}`,
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("warns while Any domain is on; Cancel on what turning it off blocks sends nothing, and keeps the change", async () => {
    const sent = useAdmin({ ...settings, anyDomain: true }, 2);
    const card = await openCard();
    const any = within(card).getByRole("switch", { name: "Any domain" });
    expect(any).toBeChecked();
    expect(card).toHaveTextContent("Team owners can send Contoso’s email");
    await userEvent.click(any);
    expect(any).not.toBeChecked();
    expect(any).toHaveAccessibleName("Any domain not saved");
    // The warning follows what the switch shows.
    expect(card).not.toHaveTextContent("Team owners can send Contoso’s email");
    await save();
    const dialog = await screen.findByRole("dialog", { name: "Turn off Any domain?" });
    expect(dialog).toHaveTextContent("This blocks 2 extra addresses");
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(sent.map((b) => b.dryRun)).toEqual([true]);
    // Back to the form, with the change still unsaved, and Save focused.
    expect(any).not.toBeChecked();
    expect(any).toBeEnabled();
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(within(theBar()).queryByRole("alert")).toBeNull();
    await waitFor(() => {
      expect(within(theBar()).getByRole("button", { name: "Save" })).toHaveFocus();
    });
  });

  it("asks once about everything a Save narrows, and saves every change with it", async () => {
    const extraAddress = {
      id: "f0f0f0f0-0000-4000-8000-000000000001",
      address: "it-leadership@contoso.example",
      version: "member" as const,
      addedAt: "2026-11-16T09:00:00Z",
      lastDelivery: null,
    };
    const sent = useAdmin({ ...settings, anyDomain: true }, 4);
    const patched: unknown[] = [];
    server.use(
      handlers.organizationDigestExtra({ ...noExtra, addresses: [extraAddress] }),
      handlers.setOrganizationDigestExtraAddress({ ...extraAddress, version: "admin" }, (r) => {
        void r.json().then((b: unknown) => {
          patched.push(b);
        });
      }),
    );
    const card = await openCard();
    await userEvent.click(within(card).getByRole("switch", { name: "Any domain" }));
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    await userEvent.click(
      within(card).getByRole("button", { name: "Remove contoso.onmicrosoft.example" }),
    );
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: `Version for ${extraAddress.address}` }),
      "admin",
    );
    await userEvent.type(
      screen.getByRole("textbox", { name: "Address for readers of extra addresses" }),
      "lookout-admins@contoso.example",
    );
    expect(theBar()).toHaveTextContent("4 unsaved changes");
    await save();
    const dialog = await screen.findByRole("dialog", {
      name: "Turn off Any domain and remove contoso.example and contoso.onmicrosoft.example?",
    });
    expect(dialog).toHaveTextContent("This blocks 4 extra addresses");
    // Nothing but the dry run is sent while it asks.
    expect(patched).toEqual([]);
    expect(sent).toEqual([
      {
        anyDomain: false,
        domains: [],
        notificationContact: "lookout-admins@contoso.example",
        dryRun: true,
        version: 4,
      },
    ]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Block 4 extra addresses" }));
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 4 changes.");
    });
    expect(patched).toEqual([{ version: "admin" }]);
    expect(sent.map((b) => b.dryRun)).toEqual([true, false]);
  });

  it("doesn't count what Add a domain says is wrong as a setting to fix", async () => {
    const sent = useAdmin(settings);
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/extra-address-settings", async ({ request }) => {
        sent.push((await request.json()) as Sent);
        return HttpResponse.json(
          {
            code: "invalid_address",
            message:
              "The Notification contact must be one email address, such as lookout-admins@contoso.example.",
          },
          { status: 400 },
        );
      }),
    );
    const card = await openCard();
    const add = within(card).getByRole("textbox", { name: "Add a domain" });
    await userEvent.type(add, "ops@tailspin.example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    expect(add).toHaveAttribute("aria-invalid", "true");
    const contact = screen.getByRole("textbox", { name: "Address for readers of extra addresses" });
    await userEvent.type(contact, "nope");
    await save();
    const alert = await within(theBar()).findByRole("alert");
    await waitFor(() => {
      expect(alert).toHaveTextContent(
        "1 setting needs fixing before this can save.Address for readers of extra addresses",
      );
    });
    expect(within(alert).queryByRole("link", { name: "Add a domain" })).toBeNull();
    expect(contact).toHaveFocus();
    expect(sent).toHaveLength(1);
  });

  it("names the Allowed domains and the Notification contact when they don't save", async () => {
    useAdmin(settings);
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/extra-address-settings", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    const card = await openCard();
    await userEvent.click(within(card).getByRole("switch", { name: "Any domain" }));
    await save();
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      "Nothing was saved.The Allowed domains and the Notification contact didn’t save: Lookout couldn’t reach its database. Try again.",
    );
  });

  it("puts every change back on Discard, and sends nothing", async () => {
    const sent = useAdmin(settings);
    const card = await openCard();
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    await userEvent.click(within(card).getByRole("switch", { name: "Any domain" }));
    await userEvent.type(
      screen.getByRole("textbox", { name: "Address for readers of extra addresses" }),
      "lookout-admins@contoso.example",
    );
    expect(theBar()).toHaveTextContent("3 unsaved changes");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(bar()).toBeNull();
    expect(formStatus()).toHaveTextContent("Discarded 3 changes.");
    expect(within(card).getByRole("switch", { name: "Any domain" })).not.toBeChecked();
    expect(
      within(within(card).getByRole("list", { name: "Allowed domains" })).getAllByRole("listitem"),
    ).toHaveLength(2);
    expect(
      screen.getByRole("textbox", { name: "Address for readers of extra addresses" }),
    ).toHaveValue("");
    expect(sent).toEqual([]);
  });

  it("says nothing can be added with no domains", async () => {
    useAdmin({ ...settings, domains: [] });
    renderApp("/o/contoso/email/extra-addresses");
    const card = await screen.findByRole("region", { name: "Allowed domains" });
    expect(await within(card).findByText(/No domain is allowed/)).toBeInTheDocument();
  });

  it("saves the Notification contact with the page's Save, and clears it", async () => {
    const sent = useAdmin({ ...settings, notificationContact: "old@contoso.example" });
    await openCard();
    const card = screen.getByRole("region", { name: "Notification contact" });
    const field = within(card).getByRole("textbox", {
      name: "Address for readers of extra addresses",
    });
    expect(field).toHaveValue("old@contoso.example");
    // No Save of its own.
    expect(within(card).queryByRole("button", { name: "Save" })).toBeNull();
    // Spaces around it are no change, as the API trims them.
    await userEvent.type(field, "  ");
    expect(bar()).toBeNull();
    await userEvent.clear(field);
    // Enter in it saves the page.
    await userEvent.type(field, "lookout-admins@contoso.example{Enter}");
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([
      {
        anyDomain: false,
        domains: settings.domains,
        notificationContact: "lookout-admins@contoso.example",
        dryRun: false,
        version: 4,
      },
    ]);
    await userEvent.clear(field);
    expect(field).toHaveAccessibleName("Address for readers of extra addresses not saved");
    await save();
    await waitFor(() => {
      expect(sent.at(-1)?.notificationContact).toBe("");
    });
    // The version the last save answered.
    expect(sent.at(-1)?.version).toBe(5);
  });

  it("says under the Notification contact why the API refused it, and the bar links to it", async () => {
    const sent = useAdmin(settings);
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/extra-address-settings", async ({ request }) => {
        sent.push((await request.json()) as Sent);
        return HttpResponse.json(
          {
            code: "invalid_address",
            message:
              "The Notification contact must be one email address, such as lookout-admins@contoso.example.",
          },
          { status: 400 },
        );
      }),
    );
    await openCard();
    const field = screen.getByRole("textbox", { name: "Address for readers of extra addresses" });
    await userEvent.type(field, "two@contoso.example, three@contoso.example");
    await save();
    await waitFor(() => {
      expect(field).toHaveAccessibleDescription(/must be one email address/);
    });
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveFocus();
    const alert = within(theBar()).getByRole("alert");
    expect(alert).toHaveTextContent("1 setting needs fixing before this can save.");
    expect(
      within(alert).getByRole("link", { name: "Address for readers of extra addresses" }),
    ).toBeInTheDocument();
    expect(sent).toHaveLength(1);
  });

  it("sends the version the changes started from, and on a conflict offers theirs, without merging", async () => {
    let reads = 0;
    let held = settings;
    const sent: Sent[] = [];
    useAdmin(settings);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/extra-address-settings", () => {
        reads++;
        return HttpResponse.json(held);
      }),
      handlers.setExtraAddressSettingsChanged((b) => sent.push(b)),
    );
    const card = await openCard();
    expect(reads).toBe(1);
    await allow(card, "fabrikam.example", "3 members");
    // Another Organization admin saves meanwhile.
    held = { ...settings, version: 5, notificationContact: "theirs@contoso.example" };
    await save();
    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(
      "Someone changed the Allowed domains or the Notification contact after you opened them.Your 1 change wasn’t saved.",
    );
    expect(sent.map((b) => b.version)).toEqual([4]);
    // Theirs shows where the person changed nothing.
    await waitFor(() => {
      expect(
        screen.getByRole("textbox", { name: "Address for readers of extra addresses" }),
      ).toHaveValue("theirs@contoso.example");
    });
    expect(within(theBar()).queryByRole("button", { name: "Save" })).toBeNull();
    await userEvent.click(
      within(theBar()).getByRole("button", { name: "Discard mine and show theirs" }),
    );
    expect(bar()).toBeNull();
    expect(
      within(within(card).getByRole("list", { name: "Allowed domains" })).queryByText(
        "fabrikam.example",
      ),
    ).toBeNull();
    await waitFor(() => {
      expect(reads).toBeGreaterThanOrEqual(3);
    });
  });

  it("says another admin changed them first when the dry run says so, and asks nothing", async () => {
    const sent: Sent[] = [];
    useAdmin(settings);
    server.use(handlers.setExtraAddressSettingsChanged((b) => sent.push(b)));
    const card = await openCard();
    await userEvent.click(
      within(card).getByRole("button", { name: "Remove contoso.onmicrosoft.example" }),
    );
    await save();
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      "Someone changed the Allowed domains or the Notification contact after you opened them.",
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent.map((b) => b.dryRun)).toEqual([true]);
  });

  it("keeps sending the version the changes started from after a reload brings someone else's", async () => {
    let held = settings;
    const sent: Sent[] = [];
    useAdmin(settings);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/extra-address-settings", () => HttpResponse.json(held)),
      handlers.setExtraAddressSettings(0, (b) => sent.push(b)),
    );
    const card = await openCard();
    await allow(card, "fabrikam.example", "3 members");
    held = { ...settings, version: 6 };
    // A reload, as on the window regaining focus.
    await client?.invalidateQueries({ queryKey: ["orgs", "contoso", "extra-address-settings"] });
    await save();
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]?.version).toBe(4);
  });

  it("asks for a domain's ASCII form", async () => {
    const sent = useAdmin(settings);
    const card = await openCard();
    const field = within(card).getByRole("textbox", { name: "Add a domain" });
    for (const typed of ["fabrİkam.example", "bücher.example", "＠fabrikam.example"]) {
      await userEvent.clear(field);
      await userEvent.type(field, typed);
      await userEvent.click(within(card).getByRole("button", { name: "Add" }));
      expect(field).toHaveAccessibleDescription(
        /Use the domain’s ASCII form, such as xn--bcher-kva\.example/,
      );
    }
    expect(sent).toEqual([]);
  });

  it("isn't shown to Organization members", async () => {
    server.use(handlers.getMe(testMe), handlers.getOrganization({ ...contoso, role: "member" }));
    renderApp("/o/contoso/email/extra-addresses");
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Allowed domains" })).toBeNull();
  });
});
