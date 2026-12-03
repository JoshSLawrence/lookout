import { randomUUID } from "node:crypto";

import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, orgTab, signIn, unique } from "./helpers";

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

/** The axe violations inside selector, in the light and dark themes. */
function axeViolations(page: Page, selector: string) {
  return axeInEachTheme(page, { include: selector });
}

/** The one email in Mailpit to address whose subject is subject, as text. */
async function emailTo(request: APIRequestContext, address: string, subject: string) {
  let id = "";
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `to:"${address}" subject:"${subject}"` },
        });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: { ID: string }[] };
        id = body.messages[0]?.ID ?? "";
        return body.messages.length;
      },
      { message: `"${subject}" to ${address} in Mailpit`, timeout: 45_000 },
    )
    .toBe(1);
  const res = await request.get(`${mailpit}/api/v1/message/${id}`);
  expect(res.ok()).toBe(true);
  const email = (await res.json()) as { Text: string };
  return email.Text.replace(/\s+/g, " ");
}

test("an Organization admin adds extra addresses to the Organization digest, which are told so and get their version", async ({
  page,
  request,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Org Extra");
  const leaders = `leaders-${org.suffix}@contoso.example`;
  const identity = `identity-${org.suffix}@contoso.example`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // A Mail connection: extra addresses must be in its sender's domain.
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();

  await page
    .getByRole("navigation", { name: "Email" })
    .getByRole("link", { name: "Extra addresses" })
    .click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email/extra-addresses$`));
  const card = page.getByRole("region", { name: "Organization digest" });
  await expect(card.getByText(/No extra addresses yet/)).toBeVisible();

  await test.step("Avery adds one with the Member version, and one with the Admin version", async () => {
    await card.getByRole("button", { name: "Add an address" }).click();
    let dialog = page.getByRole("dialog", { name: "Add an address to the Organization digest" });
    const field = dialog.getByRole("textbox", { name: "Email address" });
    // Avery is an Organization member: the server refuses her own address.
    await field.fill("avery@contoso.example");
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(field).toHaveAccessibleDescription(
      /avery@contoso\.example is an Organization member\./,
    );
    await field.fill(leaders);
    await expect(dialog.getByRole("radio", { name: /Member/ })).toBeChecked();
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${leaders}.`)).toBeVisible();

    await card.getByRole("button", { name: "Add an address" }).click();
    dialog = page.getByRole("dialog", { name: "Add an address to the Organization digest" });
    await dialog.getByRole("textbox", { name: "Email address" }).fill(identity);
    await dialog.getByRole("radio", { name: /Admin/ }).check();
    await expect(dialog.getByText(/The Admin version names your Entra connections/)).toBeVisible();
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${identity}.`)).toBeVisible();

    await expect(card.getByRole("combobox", { name: `Version for ${leaders}` })).toHaveValue(
      "member",
    );
    await expect(card.getByRole("combobox", { name: `Version for ${identity}` })).toHaveValue(
      "admin",
    );
    await expect(card).toContainText("2 of 20.");
    await expect(card).toContainText("Mondays at 08:00, UTC.");
    expect(await axeViolations(page, "main")).toEqual([]);
  });

  await test.step("each gets one notice, naming its version and who added it by role", async () => {
    const subject = `This address now gets ${org.name}'s Organization digest from Lookout`;
    for (const [address, version] of [
      [leaders, "The Member version"],
      [identity, "The Admin version"],
    ] as const) {
      const text = await emailTo(request, address, subject);
      expect(text).toContain(
        `An Organization admin of ${org.name} added ${address} to the Organization digest`,
      );
      expect(text).toContain(version);
      expect(text).toContain(
        `because an Organization admin of ${org.name} added this address to the Organization digest.`,
      );
      expect(text).toContain(
        `To stop these emails, ask an Organization admin of ${org.name} to remove it.`,
      );
      expect(text).not.toContain("Avery");
    }
    await page.reload();
    await expect(
      card.getByRole("combobox", { name: `Version for ${leaders}` }).locator("xpath=ancestor::tr"),
    ).not.toContainText("Not emailed yet");
  });

  await test.step("Send now to everyone reaches both, each its version, counted as recipients", async () => {
    await page.goto(`/o/${org.slug}/notifications`);
    const digest = page.getByRole("region", { name: "Organization digest" });
    await expect(
      digest.getByText("The Organization digest also goes to 2 extra addresses."),
    ).toBeVisible();
    await expect(digest.getByRole("link", { name: "Manage" })).toHaveAttribute(
      "href",
      `/o/${org.slug}/email/extra-addresses`,
    );
    await digest.getByRole("button", { name: "Send now" }).click();
    const dialog = page.getByRole("dialog", { name: "Send the Organization digest now" });
    const everyone = dialog.getByRole("radio", { name: "Everyone who receives it" });
    await expect(everyone).toHaveAccessibleDescription("2 extra addresses.");
    await everyone.check();
    await dialog.getByRole("button", { name: "Send to 2 recipients" }).click();
    await expect(page.getByText("Sent the Organization digest to 2 recipients.")).toBeVisible();
    for (const address of [leaders, identity]) {
      const text = await emailTo(request, address, `Organization digest for ${org.name}`);
      expect(text).toContain(`Lookout sent this to ${address}`);
      expect(text).toContain(
        `because an Organization admin of ${org.name} added this address to the Organization digest, and an Organization admin sent this digest on demand.`,
      );
      expect(text).toContain("Links open Lookout and need a sign-in.");
      expect(text).not.toContain(`/o/${org.slug}/notifications`);
      // Who sent it, by role: anyone on a list may read it.
      expect(text).not.toContain("Avery");
    }
  });

  await test.step("the Admin version warns under the table, and the page's one Save sends both versions", async () => {
    await page.goto(`/o/${org.slug}/email/extra-addresses`);
    const settings = page.getByRole("form", { name: "Extra addresses" });
    const bar = settings.getByRole("region", { name: "Unsaved changes" });
    const toMember = card.getByRole("combobox", { name: `Version for ${identity}` });
    await toMember.selectOption("member");
    await expect(page.getByRole("dialog")).toHaveCount(0);

    const toAdmin = card.getByRole("combobox", { name: `Version for ${leaders}` });
    await toAdmin.selectOption("admin");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const warning = `The Admin version names your Entra connections and their problems. Everyone who can read ${leaders} will see them.`;
    await expect(card).toContainText(warning);
    await expect(
      card.getByRole("combobox", { name: `Version for ${leaders} not saved` }),
    ).toHaveAccessibleDescription(warning);
    await expect(bar).toContainText("2 unsaved changes");
    expect(await axeViolations(page, "main")).toEqual([]);

    await bar.getByRole("button", { name: "Save" }).click();
    await expect(settings.locator(':scope > p[role="status"]')).toHaveText("Saved 2 changes.");
    await expect(card).not.toContainText("Everyone who can read");
    await page.reload();
    await expect(card.getByRole("combobox", { name: `Version for ${leaders}` })).toHaveValue(
      "admin",
    );
    await expect(card.getByRole("combobox", { name: `Version for ${identity}` })).toHaveValue(
      "member",
    );
  });

  await test.step("the audit log records each addition, and removing one stops its email", async () => {
    await orgTab(page, "Audit log").click();
    await expect(
      page.getByRole("row").filter({
        hasText: new RegExp(`Added ${identity} to the Organization digest \\(Admin version\\)`),
      }),
    ).toBeVisible();
    await page.goto(`/o/${org.slug}/email/extra-addresses`);
    await card.getByRole("button", { name: `Remove ${leaders}` }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: `Remove ${leaders}` })
      .click();
    await expect(page.getByText(`Removed ${leaders}.`)).toBeVisible();
    await expect(card.getByRole("combobox", { name: `Version for ${leaders}` })).toHaveCount(0);
    await expect(card).toContainText("1 of 20.");
  });
});
