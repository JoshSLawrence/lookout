import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

test("the Notifications page gathers what Lookout emails you, and the old links still land", async ({
  page,
}) => {
  const org = unique("E2E Notif");
  const team = `Alerts ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const base = `/o/${org.slug}`;

  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  const teamPath = new URL(page.url()).pathname;

  await test.step("the Team's Subscribe shortcut opens Notifications, pre-filled", async () => {
    const subscribe = page.getByRole("link", { name: `Subscribe to ${team}’s app registrations` });
    const href = (await subscribe.getAttribute("href")) ?? "";
    expect(href).toContain(`${base}/notifications?`);
    await subscribe.click();
    const form = page.getByRole("form", { name: "New Subscription" });
    await expect(form.getByRole("radio", { name: "These Teams" })).toBeChecked();
    await expect(form.getByRole("list", { name: "Chosen Teams" })).toContainText(team);

    // An old link to the Subscriptions page, with the same draft, lands
    // here too, still pre-filled.
    await page.goto(href.replace("/notifications?", "/subscriptions?"));
    await expect(page).toHaveURL(new RegExp(`${base}/notifications\\?.*subscribe=true`));
    await expect(form.getByRole("list", { name: "Chosen Teams" })).toContainText(team);
    await form.getByRole("button", { name: "Subscribe" }).click();
    await expect(page.getByRole("listitem", { name: "Subscription 1" })).toContainText(team);
    await expect(page).toHaveURL(new RegExp(`${base}/notifications$`));
  });

  await test.step("it lists the Team's digest, linking to the Team's Notifications tab", async () => {
    const line = page
      .getByRole("region", { name: "From your Teams" })
      .getByRole("listitem", { name: team });
    await expect(line).toContainText("Team owner");
    await expect(line).toContainText("Team digest: Mondays at 08:00, UTC.");
    await line.getByRole("link", { name: team }).click();
    await expect(page.getByRole("tab", { name: "Notifications" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(
      page.getByRole("form", { name: `Team notifications of ${team}` }).getByRole("region", {
        name: "Team digest",
      }),
    ).toBeVisible();
    // A link to the Digest tab, as older emails have, opens it too.
    await page.goto(`${teamPath}?tab=digest`);
    await expect(page.getByRole("tab", { name: "Notifications" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  await test.step("on a phone, the arrow keys bring the Team's last tab into view", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(teamPath);
    const row = page.getByRole("tablist", { name: "Team" });
    const members = row.getByRole("tab", { name: /^Members/ });
    const activity = row.getByRole("tab", { name: "Activity" });
    await members.focus();
    await expect(members).toBeFocused();
    for (const name of [/^App registrations/, "Notifications", "Defaults", "Activity"]) {
      await page.keyboard.press("ArrowRight");
      await expect(row.getByRole("tab", { name })).toBeFocused();
    }
    await expect(activity).toBeFocused();
    // Passing the tabs opened none of them; Enter opens the one with focus.
    await expect(members).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Enter");
    await expect(activity).toHaveAttribute("aria-selected", "true");
    // Its box, focus ring and all, sits inside the row's visible part, and
    // the row, scrolled to its end, no longer fades out there.
    await expect(async () => {
      const tab = await activity.boundingBox();
      const visible = await row.boundingBox();
      if (!tab || !visible) throw new Error("no layout");
      expect(tab.x).toBeGreaterThanOrEqual(visible.x);
      expect(tab.x + tab.width).toBeLessThanOrEqual(visible.x + visible.width);
    }).toPass({ timeout: 5_000 });
    await expect(row).toHaveAttribute("data-hidden-edges", "start");
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  await test.step("Organization admins are pointed to Notification timing", async () => {
    await orgTab(page, "Notifications").click();
    await page.getByRole("link", { name: "Defaults’ Notification timing" }).click();
    await expect(page).toHaveURL(new RegExp(`${base}/defaults#notification-timing$`));
    await expect(page.getByRole("heading", { name: "Notification timing" })).toBeInViewport();
  });

  await test.step("the Mail connection and Email deliveries are the Email page's tabs", async () => {
    await page.goto(`${base}/mail`);
    await expect(page).toHaveURL(new RegExp(`${base}/email$`));
    const tabs = page.getByRole("navigation", { name: "Email" });
    await expect(tabs.getByRole("link", { name: "Mail connection" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(page.getByRole("form", { name: "Mail connection" })).toContainText("Not set up");
    await page.goto(`${base}/deliveries`);
    await expect(page).toHaveURL(new RegExp(`${base}/email/deliveries$`));
    await expect(tabs.getByRole("link", { name: "Deliveries" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(page.getByText("No emails yet")).toBeVisible();
  });

  await test.step("the Account page links to each Organization's Notifications page", async () => {
    // Emails sent before this page linked to the Account page's
    // Subscriptions.
    await page.goto("/account#subscriptions");
    const link = page.getByRole("link", { name: `Notifications in ${org.name}` });
    await expect(link).toBeVisible();
    await expect(page.getByRole("region", { name: "Organization digest" })).toHaveCount(0);
    await link.click();
    await expect(page).toHaveURL(new RegExp(`${base}/notifications$`));
    await expect(page.getByRole("heading", { name: "Notifications", level: 1 })).toBeVisible();
  });
});
