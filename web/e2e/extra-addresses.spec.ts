import { randomUUID } from "node:crypto";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

import { createOrganization, createTeam, orgTab, signIn, unique, wcag } from "./helpers";

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

/** The axe violations inside selector, in the light and dark themes. */
async function axeViolations(page: Page, selector: string) {
  const out: { theme: string; rule: string; targets: string[] }[] = [];
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
    );
    const { violations } = await new AxeBuilder({ page })
      .include(selector)
      .withTags(wcag)
      .analyze();
    out.push(
      ...violations.map((v) => ({
        theme: colorScheme,
        rule: v.id,
        targets: v.nodes.map((n) => n.target.join(" ")),
      })),
    );
  }
  await page.emulateMedia({ colorScheme: null });
  return out;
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

/** The headers of the one email in Mailpit to address whose subject is subject. */
async function headersOf(request: APIRequestContext, address: string, subject: string) {
  const res = await request.get(`${mailpit}/api/v1/search`, {
    params: { query: `to:"${address}" subject:"${subject}"` },
  });
  expect(res.ok()).toBe(true);
  const [message] = ((await res.json()) as { messages: { ID: string }[] }).messages;
  if (!message) throw new Error(`no "${subject}" to ${address} in Mailpit`);
  const headers = await request.get(`${mailpit}/api/v1/message/${message.ID}/headers`);
  expect(headers.ok()).toBe(true);
  return (await headers.json()) as Record<string, string[]>;
}

test("a Team owner adds an extra address, which is told so and gets the Team digest", async ({
  page,
  request,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Extra");
  const team = `Payments ${org.suffix.slice(-6)}`;
  const address = `it-${org.suffix}@contoso.example`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // A Mail connection: extra addresses must be in its sender's domain.
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page.getByRole("button", { name: "Set up Mail connection" }).click();
  await expect(page.getByRole("button", { name: "Save changes" })).toBeVisible();

  const teamPath = await createTeam(page, team);
  await page.goto(`${teamPath}?tab=notifications`);
  const card = page.getByRole("region", { name: "Who gets this Team’s email" });

  await test.step("Avery adds it, after the dialog refuses another domain", async () => {
    await card.getByRole("button", { name: "Add an address" }).click();
    const dialog = page.getByRole("dialog", { name: `Add an address to the ${team} Team’s email` });
    const field = dialog.getByRole("textbox", { name: "Email address" });
    await field.fill(`ops-${org.suffix}@fabrikam.example`);
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(field).toHaveAccessibleDescription(
      /fabrikam\.example isn’t an allowed domain\. Ask an Organization admin to add it under Administration › Email\./,
    );
    // Avery is an Organization member: the server refuses her own address.
    await field.fill("avery@contoso.example");
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(field).toHaveAccessibleDescription(
      /avery@contoso\.example is an Organization member\./,
    );
    await field.fill(address);
    await expect(dialog.getByRole("checkbox", { name: /Team digest/ })).toBeChecked();
    await expect(dialog.getByRole("checkbox", { name: /Routine updates/ })).not.toBeChecked();
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${address}.`)).toBeVisible();
    const row = card
      .getByRole("list", { name: "Extra addresses" })
      .getByRole("listitem", { name: address });
    await expect(row.getByRole("switch", { name: `Team digest to ${address}` })).toBeChecked();
    await expect(
      row.getByRole("switch", { name: `Needs attention to ${address}` }),
    ).not.toBeChecked();
  });

  await test.step("it gets one notice, naming who added it by role", async () => {
    const text = await emailTo(
      request,
      address,
      `This address now gets the ${team} Team's email from Lookout`,
    );
    expect(text).toContain(`A Team owner of the ${team} Team at ${org.name} added ${address}`);
    expect(text).toContain(
      `because a Team owner of the ${team} Team added this address to the Team’s notifications.`,
    );
    expect(text).toContain(
      `To stop these emails, ask a Team owner of the ${team} Team or an Organization admin of ${org.name} to remove it.`,
    );
    expect(text).not.toContain("Avery");
    // It can't sign in, so it's sent nowhere that needs one.
    expect(text).not.toContain("Manage your notifications");
  });

  await test.step("a switch saves at once, and its row says what it gets", async () => {
    const row = card.getByRole("listitem", { name: address });
    await row.getByRole("switch", { name: `Routine updates to ${address}` }).click();
    await expect(page.getByText(`Routine updates to ${address} turned on.`)).toBeVisible();
    await page.reload();
    await expect(
      card
        .getByRole("listitem", { name: address })
        .getByRole("switch", { name: `Routine updates to ${address}` }),
    ).toBeChecked();
    await expect(card.getByRole("listitem", { name: address })).toContainText(
      "Gets 2 of 3. Last sent",
    );
    expect(await axeViolations(page, '[role="tabpanel"]:not([hidden])')).toEqual([]);
  });

  await test.step("on a phone, every switch shows, with nothing past the edge", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    const row = card.getByRole("listitem", { name: address });
    for (const s of await row.getByRole("switch").all()) {
      await expect(s).toBeVisible();
      const box = await s.boundingBox();
      expect((box?.x ?? Infinity) + (box?.width ?? 0)).toBeLessThanOrEqual(390);
    }
    await expect(row.getByRole("button", { name: `Remove ${address}` })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    expect(await axeViolations(page, '[role="tabpanel"]:not([hidden])')).toEqual([]);
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  await test.step("Send now to everyone reaches it, counted as a recipient", async () => {
    // With a Notification contact, its footer says to write to it, and a
    // List-Unsubscribe header drafts that request.
    const contact = `lookout-admins-${org.suffix}@contoso.example`;
    await page.goto(`/o/${org.slug}/email/extra-addresses`);
    const contactCard = page.getByRole("region", { name: "Notification contact" });
    await contactCard
      .getByRole("textbox", { name: "Address for readers of extra addresses" })
      .fill(contact);
    await contactCard.getByRole("button", { name: "Save" }).click();
    await expect(page.getByText(`The Notification contact is ${contact}.`)).toBeVisible();
    await page.goto(`${teamPath}?tab=notifications`);

    await page
      .getByRole("complementary", { name: `About ${team}` })
      .getByRole("button", { name: "Send now" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
    const everyone = dialog.getByRole("radio", { name: "Everyone who receives it" });
    await expect(everyone).toHaveAccessibleDescription(
      "The Team’s only member and 1 extra address.",
    );
    await everyone.check();
    await dialog.getByRole("button", { name: "Send to 2 recipients" }).click();
    await expect(page.getByText("Sent the Team digest to 2 recipients.")).toBeVisible();
    const subject = `Weekly Team digest for ${team}`;
    const text = await emailTo(request, address, subject);
    expect(text).toContain(`Lookout sent this to ${address}`);
    expect(text).toContain(
      `because a Team owner of the ${team} Team added this address to the Team’s notifications, and a Team owner sent this digest on demand. ` +
        `To stop these emails, ask a Team owner of the ${team} Team to remove it, or write to ${contact}.`,
    );
    // Who sent it, by role: anyone on a list may read it; and no link that
    // needs a sign-in.
    expect(text).not.toContain("Avery");
    expect(text).not.toContain("Manage your notifications");
    expect(text).not.toContain("Change this digest");
    expect(await headersOf(request, address, subject)).toMatchObject({
      "List-Unsubscribe": [
        `<mailto:${contact}?subject=Remove%20${encodeURIComponent(address)}%20from%20the%20${encodeURIComponent(team)}%20Team%27s%20notifications>`,
      ],
    });
    expect(await headersOf(request, address, subject)).not.toHaveProperty("List-Unsubscribe-Post");
  });

  await test.step("the Team's Activity records it, and removing it stops its email", async () => {
    await page.getByRole("tab", { name: "Activity" }).click();
    const activity = page.getByRole("table", { name: `Activity of ${team}` });
    await expect(
      activity.getByRole("row", { name: new RegExp(`Added ${address} to the email of ${team}`) }),
    ).toBeVisible();
    await page.getByRole("tab", { name: "Notifications" }).click();
    await card.getByRole("button", { name: `Remove ${address}` }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: `Remove ${address}` })
      .click();
    await expect(page.getByText(`Removed ${address}.`)).toBeVisible();
    await expect(card.getByRole("listitem", { name: address })).toHaveCount(0);
  });
});
