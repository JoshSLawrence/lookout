import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Breadcrumb, type Crumb } from "./Breadcrumb";

// jsdom lays nothing out, so these check what each crumb is. How the
// browser lays them out, at 1280px and 390px with long names, is in
// e2e/components.spec.ts and e2e/scale.spec.ts.

const appName = "Litware SharePoint Migration Function App (legacy)";
const secretName =
  "litware-sharepoint-migration-function-app-legacy-client-secret-for-the-legacy-on-premises-connector";

const org = { to: "/o/$orgSlug", params: { orgSlug: "contoso" } } as const;
const apps = { to: "/o/$orgSlug/app-registrations", params: { orgSlug: "contoso" } } as const;
const app = {
  to: "/o/$orgSlug/app-registrations/$appRegistrationId",
  params: { orgSlug: "contoso", appRegistrationId: "a1" },
} as const;

const trail: Crumb[] = [
  { id: "org", label: "Contoso", link: org },
  { id: "apps", label: "App registrations", link: apps },
  { id: "app", label: appName, link: app },
  { id: "binding", label: secretName },
];

async function renderTrail(crumbs: Crumb[]) {
  const root = createRootRoute({
    component: () => (
      <>
        <Breadcrumb crumbs={crumbs} />
        <p>The page</p>
      </>
    ),
  });
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(<RouterProvider router={router} />);
  await screen.findByText("The page");
  return screen.queryByRole("navigation", { name: "Breadcrumb" });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("Breadcrumb", () => {
  it("links each crumb to its page, in order, and the last is the open page", async () => {
    const nav = await renderTrail(trail);
    if (!nav) throw new Error("No breadcrumb");
    expect(
      within(nav)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["Contoso", "/App registrations", `/${appName}`, `/${secretName}`]);
    expect(within(nav).getByRole("link", { name: "Contoso" })).toHaveAttribute(
      "href",
      "/o/contoso",
    );
    expect(within(nav).getByRole("link", { name: appName })).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations/a1",
    );
    expect(within(nav).getAllByRole("link")).toHaveLength(3);
    expect(within(nav).getByText(secretName)).toHaveAttribute("aria-current", "page");
  });

  it("puts each crumb on one line, cut where it's too long", async () => {
    const nav = await renderTrail(trail);
    if (!nav) throw new Error("No breadcrumb");
    for (const name of ["Contoso", "App registrations", appName]) {
      expect(within(nav).getByRole("link", { name }).parentElement).toHaveAttribute(
        "data-lines",
        "1",
      );
    }
    expect(within(nav).getByText(secretName).parentElement).toHaveAttribute("data-lines", "1");
  });

  it("gives a cut crumb its whole name in its tooltip, and one that fits none", async () => {
    // The link to the app registration is cut; nothing else is.
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (
      this: HTMLElement,
    ) {
      return this.textContent === appName ? 400 : 100;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(100);
    const nav = await renderTrail(trail);
    if (!nav) throw new Error("No breadcrumb");
    expect(within(nav).getByRole("link", { name: appName }).parentElement).toHaveAttribute(
      "title",
      appName,
    );
    expect(within(nav).getByRole("link", { name: "Contoso" }).parentElement).not.toHaveAttribute(
      "title",
    );
  });

  it("shows nothing with no crumbs", async () => {
    await renderTrail([]);
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });
});
