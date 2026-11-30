import { expect, type Locator, type Page } from "@playwright/test";

// The audit log's and each Activity's table where it's narrower than 640px,
// as on a phone: each row's cells stack, When, Who, then What at the full
// width (docs/design/proposals/audit-table-phone.md).

/** The roles of the parts of the table named label, in Chromium's own accessibility tree. */
async function chromiumTableRoles(page: Page, label: string) {
  const cdp = await page.context().newCDPSession(page);
  try {
    const { nodes } = await cdp.send("Accessibility.getFullAXTree");
    const byId = new Map(nodes.map((n) => [n.nodeId, n]));
    const table = nodes.find(
      (n) => !n.ignored && n.role?.value === "table" && n.name?.value === label,
    );
    const headings: string[] = [];
    const rows: number[] = [];
    // Each row's cells, and the column headings, under the table.
    const walk = (id: string) => {
      const node = byId.get(id);
      if (!node) return;
      const role: unknown = node.ignored ? undefined : node.role?.value;
      if (role === "columnheader") headings.push(String(node.name?.value ?? ""));
      if (role === "row") rows.push(0);
      if (role === "cell" && rows.length > 0) rows.push((rows.pop() ?? 0) + 1);
      for (const child of node.childIds ?? []) walk(child);
    };
    for (const child of table?.childIds ?? []) walk(child);
    return { table: table !== undefined, headings, cells: rows.filter((n) => n > 0) };
  } finally {
    await cdp.detach();
  }
}

/**
 * Checks that table, named label, is stacked at the page's width now, with
 * row in it: nothing scrolls sideways, What starts at the card's edge and
 * has most of its width, the table keeps its headings, hidden from sight,
 * and its roles, and each link in row has a tap area 24px tall that no
 * other link shares.
 */
export async function expectStacked(page: Page, table: Locator, row: Locator, label: string) {
  const card = table.locator("xpath=..");
  await expect(row).toHaveCount(1);
  // It doesn't scroll, so it isn't a region to reach with the keyboard.
  await expect(page.getByRole("region", { name: label })).toHaveCount(0);
  await expect
    .poll(() => card.evaluate((el) => el.scrollWidth - el.clientWidth), {
      message: "the card scrolls sideways",
    })
    .toBe(0);

  const cardBox = await card.boundingBox();
  const whatBox = await row.getByRole("cell").nth(2).boundingBox();
  if (!cardBox || !whatBox) throw new Error("the card or its What cell isn't shown");
  expect(whatBox.x - cardBox.x, "What's distance from the card's left edge").toBeLessThanOrEqual(
    40,
  );
  expect(whatBox.width, "What's width").toBeGreaterThanOrEqual(240);

  // Still a table: its headings, clipped rather than removed, and the roles
  // its parts state, which Chromium keeps though they're blocks.
  await expect(table).toHaveAttribute("role", "table");
  await expect(table.getByRole("columnheader")).toHaveText(["When", "Who", "What"]);
  expect(
    await table.locator("thead").evaluate((el) => el.getBoundingClientRect().width),
    "the headings' width on screen",
  ).toBeLessThanOrEqual(1);
  await expect(row).toHaveAttribute("role", "row");
  await expect(row.getByRole("cell")).toHaveCount(3);
  for (const cell of await row.getByRole("cell").all()) {
    await expect(cell).toHaveAttribute("role", "cell");
  }
  const roles = await chromiumTableRoles(page, label);
  expect(roles.table, `Chromium has no table named ${label}`).toBe(true);
  expect(roles.headings).toEqual(["When", "Who", "What"]);
  expect(roles.cells.length).toBeGreaterThan(0);
  expect(new Set(roles.cells)).toEqual(new Set([3]));

  // Each line of each link: 24px tall, and sharing no space with another's.
  // Half a pixel is left for rounding.
  const boxes = await row.getByRole("link").evaluateAll((links) =>
    links.flatMap((link) =>
      [...link.getClientRects()].map((r) => ({
        link: link.textContent,
        top: r.top,
        bottom: r.bottom,
        left: r.left,
        right: r.right,
      })),
    ),
  );
  expect(boxes.length, "links in the row").toBeGreaterThan(0);
  for (const box of boxes) {
    expect(box.bottom - box.top, `the height of ${box.link}`).toBeGreaterThanOrEqual(23.5);
  }
  const overlaps = boxes.flatMap((a, i) =>
    boxes
      .slice(i + 1)
      .filter(
        (b) =>
          Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 0.5 &&
          Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5,
      )
      .map((b) => `${a.link} and ${b.link}`),
  );
  expect(overlaps).toEqual([]);
}
