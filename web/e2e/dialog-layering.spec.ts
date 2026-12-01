import { randomUUID } from "node:crypto";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { createOrganization, csrf, fakeContoso, signIn, unique } from "./helpers";

// A dialog's backdrop, blurred and dimmed, is under the dialog even when
// something else moves the body's children. A password manager's autofill
// button does: while a field it can fill has focus, it keeps its button the
// body's last child, by moving whatever is added after it to just before it.
// With the backdrop and the dialog as two children of the body, that put the
// dialog first, so the backdrop, with the same z-index, covered it.

/**
 * Acts as such an extension on page: while a field has focus, an element of
 * its own stays the body's last child.
 */
async function actAsAutofillExtension(page: Page) {
  await page.evaluate(() => {
    const button = document.createElement("div");
    const keepLast = new MutationObserver(() => {
      const last = document.body.lastElementChild;
      if (button.isConnected && last !== null && last !== button) {
        document.body.insertBefore(last, button);
      }
    });
    keepLast.observe(document.body, { childList: true });
    document.addEventListener("focusin", (event) => {
      if (event.target instanceof HTMLInputElement) document.body.append(button);
    });
    // It takes its button away a moment after the field loses focus, once
    // the message about it has been to the extension and back.
    document.addEventListener("focusout", (event) => {
      if (event.target instanceof HTMLInputElement) {
        setTimeout(() => {
          button.remove();
        }, 50);
      }
    });
  });
}

/** The dialog is on top: its backdrop comes before it, and its centre is its own. */
async function expectOnTop(dialog: Locator) {
  await expect(dialog).toBeVisible();
  const layering = await dialog.evaluate((el) => {
    const backdrop = el.ownerDocument.querySelector(".bg-scrim");
    const box = el.getBoundingClientRect();
    const atCentre = el.ownerDocument.elementFromPoint(
      box.left + box.width / 2,
      box.top + box.height / 2,
    );
    return {
      backdropFirst:
        backdrop !== null &&
        (backdrop.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
      centreIsTheDialog: atCentre !== null && el.contains(atCentre),
    };
  });
  expect(layering).toEqual({ backdropFirst: true, centreIsTheDialog: true });
}

test("a dialog opened from a changed field is above its backdrop", async ({ page }) => {
  const org = unique("E2E Dialog layering");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const tenantId = randomUUID();
  const tenant = await page.request.post(`${api}/entra-tenants`, {
    headers,
    data: { tenantId, displayName: `Contoso ${org.suffix}`, ...fakeContoso },
  });
  expect(tenant.status()).toBe(201);
  const mail = await page.request.put(`${api}/mail-connection`, {
    headers,
    data: {
      tenantId,
      clientId: randomUUID(),
      senderMailbox: `lookout-${org.suffix}@contoso.example`,
      clientSecret: "fake-mode-ignores-this-value",
    },
  });
  expect(mail.ok()).toBe(true);

  await page.goto(`/o/${org.slug}/email`);
  await actAsAutofillExtension(page);
  const sender = page.getByLabel("Sender mailbox");
  const bar = page.getByRole("region", { name: "Unsaved changes" });

  await test.step("self-rotation's dialog, opened while the field has focus", async () => {
    await sender.press("End");
    await sender.pressSequentially("x");
    await expect(bar).toContainText("1 unsaved change");
    // Pressed without taking focus from the field, as a click does on macOS.
    await page
      .getByRole("button", { name: "Turn off self-rotation of the Mail connection" })
      .dispatchEvent("click");
    const turnOff = page.getByRole("dialog", { name: "Turn off self-rotation?" });
    await expectOnTop(turnOff);
    await turnOff.getByRole("button", { name: "Keep self-rotation on" }).click();
    await expect(turnOff).toBeHidden();
  });

  await test.step("the leave question, asked while the field has focus", async () => {
    await sender.focus();
    await page
      .getByRole("navigation", { name: "Main" })
      .getByRole("link", { name: "Defaults" })
      .dispatchEvent("click");
    const leave = page.getByRole("dialog", { name: "Leave without saving?" });
    await expectOnTop(leave);
  });
});
