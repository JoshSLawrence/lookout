import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it, vi } from "vitest";

import { CSRF_HEADER, type EntraTenant } from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, fabrikam, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

function useDefaults(entraTenants: EntraTenant[] = []) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.orgDefaults(builtinDefaults()),
    handlers.entraTenants({ entraTenants }),
    handlers.orgTimeZone("UTC"),
    handlers.orphanHandling("delete"),
    handlers.rotationOverrides(),
  );
}

/** An Entra tenant whose passwordLifetime policy is days, or unknown. */
function entraTenant(displayName: string, days: number | null): EntraTenant {
  return {
    tenantId: crypto.randomUUID(),
    displayName,
    usersMaySignIn: false,
    connection: {
      clientId: "bbbbbbbb-2222-4222-8222-222222222222",
      clientSecretSetAt: "2026-11-10T09:00:00Z",
      clientSecretUnreadable: null,
    },
    writeMode: { mode: "tenant_wide", grantedPermissions: [], checkedAt: null },
    passwordLifetime:
      days === null
        ? { status: "unknown", maxLifetime: null, days: null }
        : { status: "set", maxLifetime: `P${String(days)}D`, days },
    sync: {
      inProgress: false,
      lastStartedAt: null,
      lastFinishedAt: null,
      lastSucceededAt: null,
      lastFullSyncAt: null,
      lastError: null,
      lastErrorAt: null,
      failingSince: null,
      lagSeconds: null,
      mode: "delta",
      intervalSeconds: 60,
      modeChangedAt: null,
    },
    selfRotation: selfRotation(),
    appRegistrationCount: 0,
    createdAt: "2026-11-10T09:00:00Z",
  };
}

async function field(name: string) {
  return screen.findByRole("textbox", { name });
}

describe("Organization defaults", () => {
  it("brings Notification timing into view for a link to it, once the form has loaded", async () => {
    useDefaults();
    const scrolled: Element[] = [];
    const spy = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (
      this: Element,
    ) {
      scrolled.push(this);
    });
    renderApp("/o/contoso/defaults#notification-timing");
    expect(await screen.findByRole("heading", { name: "Notification timing" })).toBeInTheDocument();
    await waitFor(() => {
      expect(scrolled.map((el) => el.id)).toContain("notification-timing");
    });
    spy.mockRestore();
  });

  it("is a tab for Organization admins only", async () => {
    useDefaults();
    // The Overviews it opens, with nothing in them.
    server.use(handlers.teams({ teams: [] }), handlers.emptySummary());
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

  it("tells someone who isn't an Organization admin so, and asks the API for nothing", async () => {
    const asked: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({ entraTenants: [] }),
      ...["defaults", "time-zone", "orphan-handling", "defaults/overrides"].map((path) =>
        http.get(`*/api/v1/orgs/fabrikam/${path}`, ({ request }) => {
          asked.push(new URL(request.url).pathname);
          return new HttpResponse(null, { status: 403 });
        }),
      ),
    );
    renderApp("/o/fabrikam/defaults");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Organization defaults" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /^Only Organization admins can see and change Fabrikam’s defaults here\. Ask an Organization admin to change one\./,
      ),
    ).toBeInTheDocument();
    expect(within(screen.getByRole("main")).queryByRole("textbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save defaults" })).not.toBeInTheDocument();
    expect(asked).toEqual([]);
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

  it("checks a changed Lifetime against each Entra tenant's passwordLifetime policy it knows", async () => {
    useDefaults([entraTenant("Contoso production", 365), entraTenant("Fabrikam", null)]);
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    const lifetime = screen.getByRole("combobox", { name: "Lifetime" });
    const allowed = screen.getByRole("group", { name: "Lifetimes a Rotation binding may choose" });
    const save = screen.getByRole("button", { name: "Save defaults" });

    // The saved built-in defaults allow 545 and 730 days, over Contoso's
    // policy. That's a warning, which doesn't block saving anything else.
    await waitFor(() => {
      expect(lifetime).toHaveAccessibleDescription(
        /Warning: The app management policy of Entra tenant "Contoso production" limits client secrets to 365 days .*the allowed Lifetimes of 545 and 730 days/,
      );
    });
    expect(lifetime).not.toHaveAccessibleDescription(/Fabrikam/);
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    const interval = await field("Sync interval (seconds)");
    await userEvent.clear(interval);
    await userEvent.type(interval, "90");
    expect(save).toBeEnabled();

    // A changed Lifetime must meet the policy.
    await userEvent.selectOptions(lifetime, "545");
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    expect(lifetime).toHaveAccessibleDescription(/a Lifetime of 545 days would be refused/);
    expect(save).toBeDisabled();
    await userEvent.selectOptions(lifetime, "180");
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    expect(save).toBeEnabled();

    await userEvent.click(within(allowed).getByRole("checkbox", { name: "545 days" }));
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    expect(lifetime).toHaveAccessibleDescription(/refuse the allowed Lifetime of 730 days/);
    expect(lifetime).not.toHaveAccessibleDescription(/Warning/);
    expect(save).toBeDisabled();
    await userEvent.click(within(allowed).getByRole("checkbox", { name: "730 days" }));
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    expect(lifetime).not.toHaveAccessibleDescription(/Contoso production/);
    expect(save).toBeEnabled();
  });

  it("sets the sync interval, from 30 seconds to an hour", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const interval = await field("Sync interval (seconds)");
    expect(interval).toHaveValue("60");
    const save = screen.getByRole("button", { name: "Save defaults" });

    for (const bad of ["29", "3601", "abc"]) {
      await userEvent.clear(interval);
      await userEvent.type(interval, bad);
      expect(interval).toHaveAttribute("aria-invalid", "true");
      expect(interval).toHaveAccessibleDescription(/from 30 to 3600/);
      expect(save).toBeDisabled();
    }
    await userEvent.clear(interval);
    await userEvent.type(interval, "120");
    expect(interval).toHaveAttribute("aria-invalid", "false");
    await userEvent.click(save);

    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
    await waitFor(() => {
      expect(sent).toEqual([{ ...builtinDefaults(), syncIntervalSeconds: 120 }]);
    });
  });

  it("sets the list sync interval, from 5 minutes to an hour, apart from the sync interval", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const list = await field("List sync interval (seconds)");
    expect(list).toHaveValue("300");
    expect(list).toHaveAccessibleDescription(/apart from the sync interval/);
    const save = screen.getByRole("button", { name: "Save defaults" });

    // The sync interval's bounds aren't its own.
    for (const bad of ["30", "299", "3601", "abc"]) {
      await userEvent.clear(list);
      await userEvent.type(list, bad);
      expect(list).toHaveAttribute("aria-invalid", "true");
      expect(list).toHaveAccessibleDescription(/from 300 to 3600 \(5 minutes to an hour\)/);
      expect(save).toBeDisabled();
    }
    // Neither limits the other: an hour's sync interval with 10 minutes'
    // list sync interval saves.
    const interval = await field("Sync interval (seconds)");
    // The sync interval is for tenants with delta queries only.
    expect(interval).toHaveAccessibleDescription(/each Entra tenant that has delta queries/);
    expect(interval).toHaveAccessibleDescription(/without them follows the list sync interval/);
    await userEvent.clear(interval);
    await userEvent.type(interval, "3600");
    await userEvent.clear(list);
    await userEvent.type(list, "600");
    expect(list).toHaveAttribute("aria-invalid", "false");
    expect(interval).toHaveAttribute("aria-invalid", "false");
    await userEvent.click(save);

    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
    await waitFor(() => {
      expect(sent).toEqual([
        { ...builtinDefaults(), syncIntervalSeconds: 3600, listSyncIntervalSeconds: 600 },
      ]);
    });
  });

  it("saves the defaults and the time zone together, from one save bar", async () => {
    const sent: { defaults: unknown[]; timeZone: unknown[] } = { defaults: [], timeZone: [] };
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.defaults.push(body);
      }),
      handlers.setOrgTimeZone((body) => {
        sent.timeZone.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const threshold = await field("Rotation threshold (days)");
    expect(screen.getAllByRole("button", { name: /^Save/ })).toHaveLength(1);
    const save = screen.getByRole("button", { name: "Save defaults" });

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "25");
    await userEvent.selectOptions(
      await screen.findByRole("combobox", { name: "Organization time zone" }),
      "Europe/London",
    );
    await userEvent.click(save);

    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
    expect(sent).toEqual({
      defaults: [{ ...builtinDefaults(), rotationThreshold: { days: 25, locked: false } }],
      timeZone: [{ timeZone: "Europe/London" }],
    });
    expect(save).toBeDisabled();
  });

  it("saves the Orphan handling with the save bar, and says what each choice does", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrphanHandling((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const handling = await screen.findByRole("combobox", { name: "Orphan handling" });
    expect(handling).toHaveValue("delete");
    expect(handling).toHaveAccessibleDescription(/Delete removes each orphaned client secret/);

    await userEvent.selectOptions(handling, "report_only");
    expect(handling).toHaveAccessibleDescription(/emails its app registration’s Recipients/);
    expect(screen.getByText("You have unsaved changes.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));

    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
    expect(sent).toEqual([{ handling: "report_only" }]);
    expect(handling).toHaveValue("report_only");
  });

  it("says which parts saved when the Orphan handling doesn’t", async () => {
    useDefaults();
    server.use(
      handlers.setOrgTimeZone(),
      http.put("*/api/v1/orgs/:orgSlug/orphan-handling", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    renderApp("/o/contoso/defaults");
    await userEvent.selectOptions(
      await screen.findByRole("combobox", { name: "Organization time zone" }),
      "Europe/London",
    );
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Orphan handling" }),
      "report_only",
    );
    await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Time zone saved; the Orphan handling didn’t save: Lookout couldn’t reach its database. Try again.",
    );
  });

  describe("when one half of a save fails", () => {
    const unavailable = () =>
      HttpResponse.json(
        { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
        { status: 503 },
      );

    /** Changes the rotation threshold to 25 and the time zone to Europe/London, and saves. */
    async function changeBothAndSave() {
      renderApp("/o/contoso/defaults");
      const threshold = await field("Rotation threshold (days)");
      await userEvent.clear(threshold);
      await userEvent.type(threshold, "25");
      const timeZone = await screen.findByRole("combobox", { name: "Organization time zone" });
      await userEvent.selectOptions(timeZone, "Europe/London");
      await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));
      return { threshold, timeZone };
    }

    it("says the time zone saved, and keeps only the defaults unsaved", async () => {
      const sentTimeZone: unknown[] = [];
      useDefaults();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/defaults", unavailable),
        handlers.setOrgTimeZone((body) => {
          sentTimeZone.push(body);
        }),
      );
      const { threshold, timeZone } = await changeBothAndSave();

      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Time zone saved; the defaults didn’t save: Lookout couldn’t reach its database. Try again.",
      );
      expect(sentTimeZone).toEqual([{ timeZone: "Europe/London" }]);
      expect(screen.queryByRole("status")).not.toBeInTheDocument();
      expect(threshold).toHaveValue("25");
      expect(timeZone).toHaveValue("Europe/London");
      expect(screen.getByText("You have unsaved changes.")).toBeInTheDocument();

      // Saving again sends only the defaults.
      const sentDefaults: unknown[] = [];
      server.use(
        handlers.setOrgDefaults((body) => {
          sentDefaults.push(body);
        }),
      );
      await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));
      expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
      expect(sentDefaults).toHaveLength(1);
      expect(sentTimeZone).toHaveLength(1);
    });

    it("says the defaults saved, and keeps only the time zone unsaved", async () => {
      const sentDefaults: unknown[] = [];
      useDefaults();
      server.use(
        handlers.setOrgDefaults((body) => {
          sentDefaults.push(body);
        }),
        http.put("*/api/v1/orgs/:orgSlug/time-zone", unavailable),
      );
      const { threshold, timeZone } = await changeBothAndSave();

      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Defaults saved; the time zone didn’t save: Lookout couldn’t reach its database. Try again.",
      );
      expect(sentDefaults).toEqual([
        { ...builtinDefaults(), rotationThreshold: { days: 25, locked: false } },
      ]);
      expect(threshold).toHaveValue("25");
      expect(timeZone).toHaveValue("Europe/London");
      expect(screen.getByText("You have unsaved changes.")).toBeInTheDocument();

      // Saving again sends only the time zone.
      const sentTimeZone: unknown[] = [];
      server.use(
        handlers.setOrgTimeZone((body) => {
          sentTimeZone.push(body);
        }),
      );
      await userEvent.click(screen.getByRole("button", { name: "Save defaults" }));
      expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
      expect(sentTimeZone).toEqual([{ timeZone: "Europe/London" }]);
      expect(sentDefaults).toHaveLength(1);
    });
  });

  it("names the Teams that set their own, and lists their values a Lock clears", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({
        overrides: [
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000001",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
            appRegistration: "Contoso HR Sync",
            keyVaultSecretName: "hr-sync-secret",
            field: "rotationThresholdDays",
            days: 14,
          },
        ],
        teamDefaults: [
          {
            teamId: "a0a0a0a0-0000-4000-8000-000000000001",
            team: "Identity",
            field: "rotationThresholdDays",
            days: 20,
            locked: false,
          },
          {
            teamId: "a0a0a0a0-0000-4000-8000-000000000002",
            team: "Payments",
            field: "rotationThresholdDays",
            days: 45,
            locked: true,
          },
          {
            teamId: "a0a0a0a0-0000-4000-8000-000000000002",
            team: "Payments",
            field: "lifetimeDays",
            days: 365,
            locked: false,
          },
        ],
      }),
    );
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    expect(
      await screen.findByText(
        "2 Teams set their own: Identity (20 days) and Payments (45 days, Locked).",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("1 Team sets its own: Payments (365 days).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the rotation threshold" }));
    expect(
      await screen.findByText("Locking clears 2 Team defaults and 1 override:"),
    ).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Team defaults and overrides the Lock clears" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "rotation threshold 20 days, the Team default of Identity",
      "rotation threshold 45 days, the Team default of Payments, Locked",
      "rotation threshold 14 days on the Rotation binding hr-sync-secret of Contoso HR Sync",
    ]);
    expect(
      screen.getByText(/Every Team and every Rotation binding then uses the Locked value/),
    ).toBeInTheDocument();
    // Locked, the setting no longer names the Teams: the Lock clears them.
    expect(screen.queryByText(/2 Teams set their own/)).toBeNull();
  });

  it("says which overrides a Lock clears, before saving", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({
        overrides: [
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000001",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
            appRegistration: "Contoso Payroll API",
            keyVaultSecretName: "payroll-client-secret",
            field: "rotationThresholdDays",
            days: 21,
          },
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000002",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000002",
            appRegistration: "Contoso HR Sync",
            keyVaultSecretName: "hr-sync-secret",
            field: "rotationThresholdDays",
            days: 14,
          },
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000001",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
            appRegistration: "Contoso Payroll API",
            keyVaultSecretName: "payroll-client-secret",
            field: "headsUpOffsetDays",
            days: 45,
          },
        ],
        teamDefaults: [],
      }),
    );
    renderApp("/o/contoso/defaults");
    await field("Rotation threshold (days)");
    expect(screen.queryByText(/Locking clears/)).not.toBeInTheDocument();

    const lock = screen.getByRole("checkbox", { name: "Lock the rotation threshold" });
    await userEvent.click(lock);
    expect(await screen.findByText("Locking clears 2 overrides:")).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Overrides the Lock clears" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "rotation threshold 21 days on the Rotation binding payroll-client-secret of Contoso Payroll API",
      "rotation threshold 14 days on the Rotation binding hr-sync-secret of Contoso HR Sync",
    ]);

    await userEvent.click(lock);
    expect(screen.queryByText(/Locking clears/)).not.toBeInTheDocument();
  });
});
