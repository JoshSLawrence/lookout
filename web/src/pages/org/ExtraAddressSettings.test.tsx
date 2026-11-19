import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { ExtraAddressSettings, OrganizationDigestExtra } from "../../api/client";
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
};

const noExtra: OrganizationDigestExtra = {
  schedule: {
    cadence: "weekly",
    time: "08:00",
    weekday: "monday",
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

async function openCard() {
  renderApp("/o/contoso/email/extra-addresses");
  const card = await screen.findByRole("region", { name: "Allowed domains" });
  await within(card).findByRole("list", { name: "Allowed domains" });
  return card;
}

describe("The Allowed domains and the Notification contact", () => {
  it("lists the allowed domains, the sender's marked, and suggests the others members use", async () => {
    useAdmin(settings);
    const card = await openCard();
    const domains = within(card).getByRole("list", { name: "Allowed domains" });
    expect(
      within(domains)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["contoso.example· sender", "contoso.onmicrosoft.example"]);
    const suggested = within(card).getByRole("list", { name: "Domains your members use" });
    expect(
      within(suggested)
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label")),
    ).toEqual([
      "Allow fabrikam.example, used by 3 members",
      "Allow partner.example, used by 1 member",
    ]);
    expect(within(card).getByRole("switch", { name: "Any domain" })).not.toBeChecked();
    expect(within(card).queryByRole("alert")).toBeNull();
  });

  it("adds a suggested domain with one press, and a typed one once it's a domain", async () => {
    const sent = useAdmin(settings);
    const card = await openCard();
    await userEvent.click(
      within(card).getByRole("button", { name: "Allow fabrikam.example, used by 3 members" }),
    );
    await waitFor(() => {
      expect(sent).toEqual([
        {
          anyDomain: false,
          domains: ["contoso.example", "contoso.onmicrosoft.example", "fabrikam.example"],
          notificationContact: null,
          dryRun: false,
        },
      ]);
    });
    expect(await screen.findByText("Allowed fabrikam.example.")).toBeInTheDocument();

    const field = within(card).getByRole("textbox", { name: "Add a domain" });
    await userEvent.type(field, "*.tailspin.example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    expect(field).toHaveAccessibleDescription(/no wildcards/);
    await userEvent.clear(field);
    await userEvent.type(field, "ops@tailspin.example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    expect(field).toHaveAccessibleDescription(/only the part of the address after the @/);
    await userEvent.clear(field);
    await userEvent.type(field, "@Tailspin.Example");
    await userEvent.click(within(card).getByRole("button", { name: "Add" }));
    await waitFor(() => {
      expect(sent.at(-1)?.domains).toContain("tailspin.example");
    });
    expect(sent).toHaveLength(2);
  });

  it("warns how many extra addresses a removal blocks, and saves only once confirmed", async () => {
    const sent = useAdmin(settings, 3);
    const card = await openCard();
    await userEvent.click(
      within(card).getByRole("button", { name: "Remove contoso.onmicrosoft.example" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Remove contoso.onmicrosoft.example?",
    });
    expect(dialog).toHaveTextContent("This blocks 3 extra addresses");
    expect(sent).toEqual([
      {
        anyDomain: false,
        domains: ["contoso.example"],
        notificationContact: null,
        dryRun: true,
      },
    ]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Block 3 extra addresses" }));
    await waitFor(() => {
      expect(sent.at(-1)).toEqual({
        anyDomain: false,
        domains: ["contoso.example"],
        notificationContact: null,
        dryRun: false,
      });
    });
    expect(await screen.findByText("Removed contoso.onmicrosoft.example.")).toBeInTheDocument();
  });

  it("removes a domain that blocks nothing without asking, and cancelling saves nothing", async () => {
    const sent = useAdmin(settings, 0);
    const card = await openCard();
    await userEvent.click(within(card).getByRole("button", { name: "Remove contoso.example" }));
    await waitFor(() => {
      expect(sent.map((b) => b.dryRun)).toEqual([true, false]);
    });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("warns while Any domain is on, and asks before turning it off would block", async () => {
    const sent = useAdmin({ ...settings, anyDomain: true }, 2);
    const card = await openCard();
    const any = within(card).getByRole("switch", { name: "Any domain" });
    expect(any).toBeChecked();
    expect(card).toHaveTextContent("Team owners can send Contoso’s email");
    await userEvent.click(any);
    const dialog = await screen.findByRole("dialog", { name: "Turn off Any domain?" });
    expect(dialog).toHaveTextContent("This blocks 2 extra addresses");
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(sent.map((b) => b.dryRun)).toEqual([true]);
  });

  it("says nothing can be added with no domains", async () => {
    useAdmin({ ...settings, domains: [] });
    renderApp("/o/contoso/email/extra-addresses");
    const card = await screen.findByRole("region", { name: "Allowed domains" });
    expect(await within(card).findByText(/No domain is allowed/)).toBeInTheDocument();
  });

  it("saves the Notification contact, and clears it", async () => {
    const sent = useAdmin({ ...settings, notificationContact: "old@contoso.example" });
    await openCard();
    const card = screen.getByRole("region", { name: "Notification contact" });
    const field = within(card).getByRole("textbox", {
      name: "Address for readers of extra addresses",
    });
    expect(field).toHaveValue("old@contoso.example");
    const save = within(card).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await userEvent.clear(field);
    await userEvent.type(field, "two@contoso.example, three@contoso.example");
    await userEvent.click(save);
    expect(field).toHaveAccessibleDescription(/Enter one email address/);
    await userEvent.clear(field);
    await userEvent.type(field, "lookout-admins@contoso.example");
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent).toEqual([
        {
          anyDomain: false,
          domains: settings.domains,
          notificationContact: "lookout-admins@contoso.example",
          dryRun: false,
        },
      ]);
    });
    await userEvent.clear(field);
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent.at(-1)?.notificationContact).toBe("");
    });
    expect(await screen.findByText("Removed the Notification contact.")).toBeInTheDocument();
  });

  it("isn't shown to Organization members", async () => {
    server.use(handlers.getMe(testMe), handlers.getOrganization({ ...contoso, role: "member" }));
    renderApp("/o/contoso/email/extra-addresses");
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Allowed domains" })).toBeNull();
  });
});
