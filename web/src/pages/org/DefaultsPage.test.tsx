import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

function useDefaults() {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.orgDefaults(builtinDefaults()),
  );
}

async function field(name: string) {
  return screen.findByRole("textbox", { name });
}

describe("Organization defaults", () => {
  it("is a tab for Organization admins only", async () => {
    useDefaults();
    renderApp("/o/contoso");
    const nav = await screen.findByRole("navigation", { name: "Organization" });
    expect(within(nav).getByRole("link", { name: "Defaults" })).toHaveAttribute(
      "href",
      "/o/contoso/defaults",
    );

    server.use(handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam");
    expect(await screen.findByRole("heading", { name: "Fabrikam" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Defaults" })).not.toBeInTheDocument();
  });

  it("checks the rules as you type", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const threshold = await field("Rotation threshold (days)");
    expect(threshold).toHaveValue("30");
    const save = screen.getByRole("button", { name: "Save defaults" });
    expect(save).toBeDisabled(); // Nothing has changed yet.

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "200");
    expect(threshold).toHaveAttribute("aria-invalid", "true");
    expect(threshold).toHaveAccessibleDescription(/must be less than the Lifetime \(180 days\)/);
    // The heads-up offset is now at or below the rotation threshold too.
    expect(await field("Heads-up offset (days)")).toHaveAccessibleDescription(
      /must be more than the rotation threshold \(200 days\)/,
    );
    expect(save).toBeDisabled();

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "abc");
    expect(threshold).toHaveAccessibleDescription(/Enter a whole number of days/);
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "30");
    expect(threshold).toHaveAttribute("aria-invalid", "false");

    const offsets = await field("Expiry warning offsets for unmanaged client secrets (days)");
    await userEvent.clear(offsets);
    await userEvent.type(offsets, "30, 30");
    expect(offsets).toHaveAccessibleDescription(/can appear only once/);
  });

  it("narrows what Rotation bindings may choose, unless the Lifetime is Locked", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    const lifetime = screen.getByRole("combobox", { name: "Lifetime" });
    const allowed = screen.getByRole("group", { name: "Lifetimes a Rotation binding may choose" });
    await userEvent.click(within(allowed).getByRole("checkbox", { name: "180 days" }));
    expect(lifetime).toHaveAccessibleDescription(/don't include the default Lifetime of 180 days/);
    expect(screen.getByRole("button", { name: "Save defaults" })).toBeDisabled();

    // Locked, every Rotation binding uses the default, so the allowed
    // Lifetimes don't matter.
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the Lifetime" }));
    expect(allowed).toHaveTextContent(/Ignored while the Lifetime is Locked/);
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    expect(screen.getByRole("button", { name: "Save defaults" })).toBeEnabled();
  });

  it("has no lock for the Expiry warning offsets", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    expect(screen.getAllByRole("checkbox", { name: /^Lock the / })).toHaveLength(4);
    expect(
      screen.queryByRole("checkbox", { name: /Lock the Expiry warning offsets/ }),
    ).not.toBeInTheDocument();
  });

  it("saves the defaults and locks with the CSRF token", async () => {
    const sent: { body: unknown; csrf: string | null }[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body, request) => {
        sent.push({ body, csrf: request.headers.get(CSRF_HEADER) });
      }),
    );
    renderApp("/o/contoso/defaults");
    const headsUp = await field("Heads-up offset (days)");
    await userEvent.clear(headsUp);
    await userEvent.type(headsUp, "45");
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the rotation threshold" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "730 days" }));
    await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));

    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
    const want = builtinDefaults();
    want.lifetime = { days: 180, locked: false, allowedDays: [90, 180, 365, 545] };
    want.rotationThreshold.locked = true;
    want.headsUpOffset.days = 45;
    await waitFor(() => {
      expect(sent).toEqual([{ body: want, csrf: testMeWithOrgs.csrfToken }]);
    });
  });

  it("shows the API's violations against their fields", async () => {
    useDefaults();
    const message =
      "The Entra tenant's app management policy limits client secrets to 100 days (passwordLifetime).";
    server.use(
      handlers.setOrgDefaultsInvalid({
        code: "invalid_organization_defaults",
        message,
        violations: [{ field: "lifetime.days", rule: "lifetime_policy_cap", message }],
      }),
    );
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Lifetime" }), "365");
    await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));
    await waitFor(() => {
      expect(screen.getByRole("combobox", { name: "Lifetime" })).toHaveAccessibleDescription(
        /limits client secrets to 100 days/,
      );
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
