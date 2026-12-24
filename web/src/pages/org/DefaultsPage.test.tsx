import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it, vi } from "vitest";

import { CSRF_HEADER, type EntraTenant, type TeamDefaultOverride } from "../../api/client";
import {
  entraTenantsQuery,
  orgDefaultsQuery,
  orgQuery,
  rotationOverridesQuery,
} from "../../api/queries";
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

/** The form, once it has loaded. */
function theForm() {
  return screen.getByRole("form", { name: "Organization defaults" });
}

/** The save bar, which is there only while something isn't saved. */
function bar() {
  return screen.queryByRole("region", { name: "Unsaved changes" });
}

/** The save bar, which must be showing. */
function theBar() {
  return screen.getByRole("region", { name: "Unsaved changes" });
}

/** The save bar's Save. */
function saveButton() {
  const region = bar();
  if (!region) throw new Error("The save bar isn't showing: change a setting first.");
  return within(region).getByRole("button", { name: "Save" });
}

/** The form's status line, which says what's unsaved, saving, saved or discarded. */
function formStatus() {
  return within(theForm()).getByRole("status");
}

/** Presses Save with a setting that can't be saved: nothing is sent, and the bar says what to fix. */
async function expectSaveRefused(fix: RegExp) {
  const sent: string[] = [];
  const record = ({ request }: { request: Request }) => {
    if (request.method !== "GET") sent.push(`${request.method} ${request.url}`);
  };
  server.events.on("request:start", record);
  try {
    await userEvent.click(saveButton());
    const alert = within(theBar()).getByRole("alert");
    expect(alert).toHaveTextContent(/needs? fixing before this can save/);
    expect(within(alert).getByRole("link", { name: fix })).toBeInTheDocument();
    // A turn of the event loop, for a request the click started to reach MSW.
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(sent).toEqual([]);
  } finally {
    server.events.removeListener("request:start", record);
  }
}

/** Types text in a box, over what's in it. */
async function retype(box: HTMLElement, text: string) {
  await userEvent.clear(box);
  await userEvent.type(box, text);
}

/** Once the defaults have loaded, types to days, 25 by default, for the rotation. */
async function changeThreshold(to = "25") {
  const threshold = await field("Rotation");
  await retype(threshold, to);
  return threshold;
}

/** The box for the longest Lifetime, once the defaults have loaded. */
function longestLifetime() {
  return field("Longest Lifetime a Team or Rotation binding may choose");
}

describe("Organization defaults", () => {
  it("brings the Rotation schedule into view for a link to notification timing, once the form has loaded", async () => {
    useDefaults();
    const scrolled: Element[] = [];
    const spy = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (
      this: Element,
    ) {
      scrolled.push(this);
    });
    renderApp("/o/contoso/defaults#notification-timing");
    expect(await screen.findByRole("heading", { name: "Rotation schedule" })).toBeInTheDocument();
    await waitFor(() => {
      expect(scrolled.map((el) => el.id)).toContain("notification-timing");
    });
    expect(
      within(document.getElementById("notification-timing") as HTMLElement).getByRole("heading"),
    ).toHaveTextContent("Rotation schedule");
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
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(asked).toEqual([]);
  });

  it("checks the rules as you type", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const threshold = await field("Rotation");
    expect(threshold).toHaveValue("30");
    // Nothing has changed yet, so there's no Save at all, rather than one greyed out.
    expect(bar()).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "200");
    expect(threshold).toHaveAttribute("aria-invalid", "true");
    expect(threshold).toHaveAccessibleDescription(
      /must come after the client secret is created: fewer than 180 days before expiry, its Lifetime/,
    );
    // The Heads-up email is now after the rotation too.
    expect(await field("Heads-up email")).toHaveAccessibleDescription(
      /must go out before the rotation: more than 200 days before expiry/,
    );
    await expectSaveRefused(/^Rotation$/);

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "abc");
    expect(threshold).toHaveAccessibleDescription(/Enter a whole number of days/);
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "30");
    expect(threshold).toHaveAttribute("aria-invalid", "false");

    const second = await field("Expiry warning email 2");
    await userEvent.clear(second);
    await userEvent.type(second, "30");
    expect(second).toHaveAccessibleDescription(/Two Expiry warning emails are on the same day/);
    expect(second).toHaveAttribute("aria-invalid", "true");
    expect(await field("Expiry warning email 1")).toHaveAttribute("aria-invalid", "false");
    await expectSaveRefused(/^Expiry warning email 2$/);
    await userEvent.type(second, "x");
    expect(second).toHaveAccessibleDescription(/Enter a whole number of days in each box/);
  });

  it("sets the longest Lifetime a Team or Rotation binding may choose, unless the Lifetime is Locked", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const longest = await longestLifetime();
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    expect(longest).toHaveValue("730");
    expect(longest).toHaveAccessibleDescription(
      /A Team or a Rotation binding can set its own Lifetime in place of the default, but never longer than this\./,
    );
    await retype(longest, "179");
    expect(longest).toHaveAccessibleDescription(
      /The longest Lifetime \(179 days\) is shorter than the default \(180 days\)/,
    );
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    await expectSaveRefused(/^Longest Lifetime/);

    // Locked, every Team and Rotation binding uses the default, so the
    // longest goes back to what's saved, and can't be changed.
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the Lifetime" }));
    expect(longest).toBeDisabled();
    expect(longest).toHaveValue("730");
    expect(longest).toHaveAccessibleDescription(
      /Not used while the Lifetime is Locked: every Team and Rotation binding uses the default\./,
    );
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([
      { ...builtinDefaults(), lifetime: { days: 180, locked: true, maxDays: 730 } },
    ]);
  });

  it("takes any whole number of days for the Lifetime, typed or picked", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    await retype(lifetime, "227");
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    await userEvent.clear(lifetime);
    expect(lifetime).toHaveAccessibleDescription(/Enter a whole number of days\./);
    await userEvent.type(lifetime, "6");
    expect(lifetime).toHaveAccessibleDescription(
      /A Lifetime must be 7 to 730 days\. Choose 7 days or more\./,
    );

    const picks = screen.getByRole("group", { name: "Common Lifetimes" });
    expect(
      within(picks)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["90", "180", "365", "730"]);
    await userEvent.click(within(picks).getByRole("button", { name: "365 days" }));
    expect(lifetime).toHaveValue("365");
    // Back to what's saved, nothing is left to save.
    await userEvent.click(within(picks).getByRole("button", { name: "180 days" }));
    expect(bar()).not.toBeInTheDocument();
  });

  it("has no lock for the Expiry warning emails", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    await field("Rotation");
    expect(screen.getAllByRole("checkbox", { name: /^Lock the / })).toHaveLength(5);
    expect(
      screen.queryByRole("checkbox", { name: /Lock the Expiry warning/ }),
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
    const headsUp = await field("Heads-up email");
    await userEvent.clear(headsUp);
    await userEvent.type(headsUp, "45");
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the rotation" }));
    await retype(await longestLifetime(), "400");
    await userEvent.click(saveButton());

    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 3 changes.");
    });
    const want = builtinDefaults();
    want.lifetime = { days: 180, locked: false, maxDays: 400 };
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
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    await retype(lifetime, "365");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(lifetime).toHaveAccessibleDescription(/limits client secrets to 100 days/);
    });
    // The bar names the setting, and doesn't repeat the reason under it.
    const alert = within(theForm()).getByRole("alert");
    expect(alert).toHaveTextContent("1 setting needs fixing before this can save.");
    expect(alert).not.toHaveTextContent(/100 days/);
    expect(within(alert).getByRole("link", { name: "Lifetime" })).toBeInTheDocument();
    expect(lifetime).toHaveFocus();
    // Still changed, and still counted.
    expect(lifetime).toHaveAccessibleName("Lifetime not saved");
    expect(within(theBar()).getByText("1 unsaved change")).toBeInTheDocument();
  });

  it("says in the bar what the API refused about a setting the page doesn't show", async () => {
    useDefaults();
    // A rule about a field the page has no control for.
    const message = "A Lock needs a value. Choose one, then save again.";
    server.use(
      handlers.setOrgDefaultsInvalid({
        code: "invalid_organization_defaults",
        message: "The Organization defaults aren’t valid.",
        violations: [{ field: "lifetime.locked", rule: "lock_needs_value", message }],
      }),
    );
    renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold();
    await userEvent.click(saveButton());
    const alert = await within(theForm()).findByRole("alert");
    expect(alert).toHaveTextContent(
      `Nothing was saved.The defaults didn’t save: ${message}Your changes are still here.`,
    );
    expect(alert).not.toHaveTextContent(/0 settings/);
    expect(within(alert).queryByRole("link")).not.toBeInTheDocument();
    expect(threshold).toHaveValue("25");
  });

  it("checks a changed Lifetime against each Entra tenant's passwordLifetime policy it knows", async () => {
    useDefaults([entraTenant("Contoso production", 365), entraTenant("Fabrikam", null)]);
    renderApp("/o/contoso/defaults");
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    const longest = await longestLifetime();
    const sent: unknown[] = [];
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    /** Whether Save would send: no setting is marked as one that can't be saved. */
    const canSave = () => {
      expect(theForm().querySelectorAll('[aria-invalid="true"]')).toHaveLength(0);
    };

    // The saved built-in defaults allow up to 730 days, over Contoso's
    // policy. That's a warning, which doesn't block saving anything else.
    await waitFor(() => {
      expect(longest).toHaveAccessibleDescription(
        /Warning: The app management policy of Entra tenant "Contoso production" limits client secrets to 365 days .*the longest Lifetime of 730 days/,
      );
    });
    expect(longest).not.toHaveAccessibleDescription(/Fabrikam/);
    expect(longest).toHaveAttribute("aria-invalid", "false");
    expect(lifetime).not.toHaveAccessibleDescription(/Warning/);
    const interval = await field("Sync interval (seconds)");
    await userEvent.clear(interval);
    await userEvent.type(interval, "90");
    canSave();

    // A changed Lifetime must meet the policy.
    await retype(lifetime, "545");
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    expect(lifetime).toHaveAccessibleDescription(/a Lifetime of 545 days would be refused/);
    await expectSaveRefused(/^Lifetime$/);
    expect(lifetime).toHaveFocus();
    await retype(lifetime, "180");
    expect(lifetime).toHaveAttribute("aria-invalid", "false");
    canSave();

    await retype(longest, "366");
    expect(longest).toHaveAttribute("aria-invalid", "true");
    expect(longest).toHaveAccessibleDescription(/refuse the longest Lifetime of 366 days/);
    expect(longest).not.toHaveAccessibleDescription(/Warning/);
    await expectSaveRefused(/^Longest Lifetime/);
    await retype(longest, "365");
    expect(longest).toHaveAttribute("aria-invalid", "false");
    expect(longest).not.toHaveAccessibleDescription(/Contoso production/);
    canSave();
    // Refused, nothing was sent; now it saves.
    expect(sent).toEqual([]);
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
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

    for (const bad of ["29", "3601", "abc"]) {
      await userEvent.clear(interval);
      await userEvent.type(interval, bad);
      expect(interval).toHaveAttribute("aria-invalid", "true");
      expect(interval).toHaveAccessibleDescription(/from 30 to 3600/);
      await expectSaveRefused(/^Sync interval \(seconds\)$/);
    }
    expect(sent).toEqual([]);
    await userEvent.clear(interval);
    await userEvent.type(interval, "120");
    expect(interval).toHaveAttribute("aria-invalid", "false");
    await userEvent.click(saveButton());

    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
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

    // The sync interval's bounds aren't its own.
    for (const bad of ["30", "299", "3601", "abc"]) {
      await userEvent.clear(list);
      await userEvent.type(list, bad);
      expect(list).toHaveAttribute("aria-invalid", "true");
      expect(list).toHaveAccessibleDescription(/from 300 to 3600 \(5 minutes to an hour\)/);
      await expectSaveRefused(/^List sync interval \(seconds\)$/);
    }
    expect(sent).toEqual([]);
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
    await userEvent.click(saveButton());

    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 2 changes.");
    });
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
    const threshold = await field("Rotation");

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "25");
    await userEvent.selectOptions(
      await screen.findByRole("combobox", { name: "Organization time zone" }),
      "Europe/London",
    );
    // One Save for the page, in its one bar.
    expect(screen.getAllByRole("button", { name: /^Save/ })).toHaveLength(1);
    await userEvent.click(saveButton());

    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 2 changes.");
    });
    expect(sent).toEqual({
      defaults: [{ ...builtinDefaults(), rotationThreshold: { days: 25, locked: false } }],
      timeZone: [{ timeZone: "Europe/London" }],
    });
    // Saved, the bar has no buttons, and the settings no dots.
    expect(within(theBar()).queryByRole("button")).not.toBeInTheDocument();
    expect(theForm().querySelector("[data-changed]")).toBeNull();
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
    expect(within(theBar()).getByText("1 unsaved change")).toBeInTheDocument();
    await userEvent.click(saveButton());

    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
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
    await userEvent.click(saveButton());
    const alert = await within(theForm()).findByRole("alert");
    expect(alert).toHaveTextContent(
      "Saved 1 of 2 changes.The Orphan handling didn’t save: Lookout couldn’t reach its database. Try again.",
    );
    // What didn't save keeps its dot, and says why under itself.
    const handling = screen.getByRole("combobox", { name: "Orphan handling not saved" });
    expect(handling).toHaveAccessibleDescription(/couldn’t reach its database/);
    expect(screen.getByRole("combobox", { name: "Organization time zone" })).toHaveAccessibleName(
      "Organization time zone",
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
      const threshold = await field("Rotation");
      await userEvent.clear(threshold);
      await userEvent.type(threshold, "25");
      const timeZone = await screen.findByRole("combobox", { name: "Organization time zone" });
      await userEvent.selectOptions(timeZone, "Europe/London");
      await userEvent.click(saveButton());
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

      expect(await within(theForm()).findByRole("alert")).toHaveTextContent(
        "Saved 1 of 2 changes.The defaults didn’t save: Lookout couldn’t reach its database. Try again.",
      );
      expect(sentTimeZone).toEqual([{ timeZone: "Europe/London" }]);
      expect(formStatus()).toHaveTextContent("1 unsaved change");
      expect(threshold).toHaveValue("25");
      expect(threshold).toHaveAccessibleName("Rotation not saved");
      expect(timeZone).toHaveValue("Europe/London");
      expect(timeZone).toHaveAccessibleName("Organization time zone");

      // Saving again sends only the defaults.
      const sentDefaults: unknown[] = [];
      server.use(
        handlers.setOrgDefaults((body) => {
          sentDefaults.push(body);
        }),
      );
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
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

      expect(await within(theForm()).findByRole("alert")).toHaveTextContent(
        "Saved 1 of 2 changes.The time zone didn’t save: Lookout couldn’t reach its database. Try again.",
      );
      expect(sentDefaults).toEqual([
        { ...builtinDefaults(), rotationThreshold: { days: 25, locked: false } },
      ]);
      expect(threshold).toHaveValue("25");
      expect(timeZone).toHaveValue("Europe/London");
      expect(timeZone).toHaveAccessibleName("Organization time zone not saved");
      expect(threshold).toHaveAccessibleName("Rotation");
      expect(formStatus()).toHaveTextContent("1 unsaved change");

      // Saving again sends only the time zone.
      const sentTimeZone: unknown[] = [];
      server.use(
        handlers.setOrgTimeZone((body) => {
          sentTimeZone.push(body);
        }),
      );
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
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
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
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
    await field("Rotation");
    const twoTeams = await screen.findByText(/^2 Teams set their own:/);
    expect(twoTeams).toHaveTextContent(
      "2 Teams set their own: Identity (20 days) and Payments (45 days, Locked).",
    );
    expect(screen.getByText(/^1 Team sets its own:/)).toHaveTextContent(
      "1 Team sets its own: Payments (365 days).",
    );

    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the rotation" }));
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
      "rotation threshold 14 days on the Rotation binding contoso-prod / hr-sync-secret of Contoso HR Sync",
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
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
            field: "rotationThresholdDays",
            days: 21,
          },
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000002",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000002",
            appRegistration: "Contoso HR Sync",
            keyVaultSecretName: "hr-sync-secret",
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
            field: "rotationThresholdDays",
            days: 14,
          },
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000001",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
            appRegistration: "Contoso Payroll API",
            keyVaultSecretName: "payroll-client-secret",
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
            field: "headsUpOffsetDays",
            days: 45,
          },
        ],
        teamDefaults: [],
      }),
    );
    renderApp("/o/contoso/defaults");
    await field("Rotation");
    expect(screen.queryByText(/Locking clears/)).not.toBeInTheDocument();

    const lock = screen.getByRole("checkbox", { name: "Lock the rotation" });
    await userEvent.click(lock);
    expect(await screen.findByText("Locking clears 2 overrides:")).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Overrides the Lock clears" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "rotation threshold 21 days on the Rotation binding contoso-prod / payroll-client-secret of Contoso Payroll API",
      "rotation threshold 14 days on the Rotation binding contoso-prod / hr-sync-secret of Contoso HR Sync",
    ]);

    await userEvent.click(lock);
    expect(screen.queryByText(/Locking clears/)).not.toBeInTheDocument();
  });
});

/** Teams that set their own value of field, the first locked of them Locked. */
function teamDefaults(
  names: string[],
  field: TeamDefaultOverride["field"] = "lifetimeDays",
  locked = 0,
  days = 90,
): TeamDefaultOverride[] {
  return names.map((team, i) => ({
    teamId: `a0a0a0a0-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
    team,
    field,
    days,
    locked: i < locked,
  }));
}

/** n Teams' names: "Payments Platform 01 Operations" and on. */
function manyTeams(n: number) {
  return Array.from(
    { length: n },
    (_, i) => `Payments Platform ${String(i + 1).padStart(2, "0")} Operations`,
  );
}

/** The rows of a table, but its heading's. */
function bodyRows(table: HTMLElement) {
  return within(table).getAllByRole("row").slice(1);
}

/** A point's name and days under the schedule's line, which screen readers don't get. */
function underLine(point: string) {
  return document.querySelector(`[data-point-name="${point}"]`);
}

describe("Organization defaults' Rotation schedule", () => {
  it("has the rows in time order, and a line that follows what's typed", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const rotation = await field("Rotation");
    const card = document.getElementById("notification-timing") as HTMLElement;
    expect(
      [...card.querySelectorAll("select, input[type=text]")].map(
        (el) => (el as HTMLInputElement).labels?.[0]?.textContent,
      ),
    ).toEqual([
      "Lifetime",
      "Longest Lifetime a Team or Rotation binding may choose",
      "Heads-up email",
      "Rotation",
      "Deletion warning email",
      "Grace period",
    ]);
    expect(rotation).toHaveAccessibleDescription(/^days before expiry Lookout creates a new/);

    expect(underLine("rotation")).toHaveTextContent("30 days");
    await changeThreshold("21");
    expect(underLine("rotation")).toHaveTextContent("21 days");
    expect(card).toHaveTextContent(/Applications have 21 days to pick up the new client secret/);
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    await retype(lifetime, "365");
    expect(underLine("created")).toHaveTextContent("365 days");
    await userEvent.clear(lifetime);
    expect(underLine("created")).toHaveTextContent(/^Created$/);

    // With no number there's no point.
    await userEvent.clear(rotation);
    expect(underLine("rotation")).toBeNull();
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(underLine("rotation")).toHaveTextContent("30 days");
  });

  it("shows a value Locked here as a lock, and one out of order in red, as its row says", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const headsUp = await field("Heads-up email");
    const point = (key: string) => document.querySelector(`[data-point="${key}"]`);
    expect(point("rotation")?.querySelector("svg")).toBeNull();
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the rotation" }));
    expect(point("rotation")?.querySelector("svg")).not.toBeNull();

    expect(point("headsUp")).not.toHaveClass("text-danger");
    await userEvent.clear(headsUp);
    await userEvent.type(headsUp, "20");
    expect(point("headsUp")).toHaveClass("text-danger");
    expect(point("rotation")).not.toHaveClass("text-danger");
    expect(headsUp).toHaveAccessibleDescription(
      /The Heads-up email must go out before the rotation: more than 30 days before expiry\./,
    );
  });
});

describe("Organization defaults' Unmanaged client secrets", () => {
  /** The boxes for the Expiry warnings. */
  const boxes = () =>
    within(screen.getByRole("group", { name: /^Expiry warning emails/ })).getAllByRole("textbox");
  const typed = () => boxes().map((el) => (el as HTMLInputElement).value);

  it("sends one fewer for an empty box", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    await userEvent.clear(await field("Expiry warning email 2"));
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([
      { ...builtinDefaults(), unmanagedExpiryWarningOffsets: { days: [30, 7] } },
    ]);
    expect(typed()).toEqual(["30", "7", ""]);
  });

  it("marks only the boxes that aren't numbers, while there are any", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const first = await field("Expiry warning email 1");
    const third = await field("Expiry warning email 3");
    const marked = () => boxes().map((el) => el.getAttribute("aria-invalid"));
    await userEvent.clear(third);
    await userEvent.type(third, "14");
    expect(marked()).toEqual(["false", "false", "true"]);
    await userEvent.clear(first);
    await userEvent.type(first, "x");
    expect(third).toHaveAccessibleDescription(/Enter a whole number of days in each box/);
    expect(marked()).toEqual(["true", "false", "false"]);
  });

  it("has a box for each when more than three were saved, until those emptied are saved", async () => {
    useDefaults();
    server.use(
      handlers.orgDefaults({
        ...builtinDefaults(),
        unmanagedExpiryWarningOffsets: { days: [60, 30, 14, 7, 1] },
      }),
      handlers.setOrgDefaults(),
    );
    renderApp("/o/contoso/defaults");
    const first = await field("Expiry warning email 1");
    expect(typed()).toEqual(["60", "30", "14", "7", "1"]);
    await userEvent.clear(first);
    await userEvent.clear(await field("Expiry warning email 5"));
    expect(typed()).toEqual(["", "30", "14", "7", ""]);
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(typed()).toEqual(["30", "14", "7"]);
    });
  });
});

describe("Organization defaults, when many Teams set their own (#397)", () => {
  it("names up to three Teams, as links to their Defaults tabs, and counts four", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({
        overrides: [],
        teamDefaults: [
          ...teamDefaults(["Analytics", "Identity", "Payments Platform"], "lifetimeDays", 1),
          ...teamDefaults(
            ["Analytics", "Identity", "Payments", "Search"],
            "rotationThresholdDays",
            1,
            20,
          ),
        ],
      }),
    );
    renderApp("/o/contoso/defaults");
    const three = await screen.findByText(/^3 Teams set their own:/);
    expect(three).toHaveTextContent(
      "3 Teams set their own: Analytics (90 days, Locked), Identity (90 days) and Payments Platform (90 days).",
    );
    expect(
      within(three)
        .getAllByRole("link")
        .map((a) => [a.textContent, a.getAttribute("href")]),
    ).toEqual([
      ["Analytics", "/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000001?tab=defaults"],
      ["Identity", "/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000002?tab=defaults"],
      ["Payments Platform", "/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000003?tab=defaults"],
    ]);

    // Four are a count, which names none of them.
    const four = screen.getByText(/set their own, 1 of them Locked\.$/);
    expect(four).toHaveTextContent(/^4 Teams set their own, 1 of them Locked\.$/);
    expect(within(four).queryByRole("link")).not.toBeInTheDocument();
    expect(
      within(four).getByRole("button", { name: "4 Teams that set their own rotation" }),
    ).toHaveAttribute("aria-haspopup", "dialog");
    expect(screen.queryByText(/Search \(20 days\)/)).not.toBeInTheDocument();
  });

  it("opens the Teams from the count in a dialog that filters as you type, and Escape gives focus back to the count", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({
        overrides: [],
        teamDefaults: teamDefaults(
          [...manyTeams(61), "Commerce", "Commerce EMEA", "Commerce Squad"],
          "lifetimeDays",
          6,
        ).map((t) => (t.team === "Commerce Squad" ? { ...t, locked: true, days: 365 } : t)),
      }),
    );
    renderApp("/o/contoso/defaults");
    const count = await screen.findByRole("button", {
      name: "64 Teams that set their own Lifetime",
    });
    expect(count.parentElement).toHaveTextContent("64 Teams set their own, 7 of them Locked.");
    await userEvent.click(count);

    const dialog = screen.getByRole("dialog", { name: "Teams that set their own Lifetime" });
    expect(dialog).toHaveAccessibleDescription("The Organization default is 180 days.");
    const search = within(dialog).getByRole("searchbox", { name: "Search Teams" });
    expect(search).toHaveFocus();
    expect(search).toHaveAttribute("placeholder", "Team name contains…");
    const status = within(dialog).getByRole("status");
    expect(status).toHaveTextContent("64 Teams · 7 Locked");
    const table = within(dialog).getByRole("table", { name: "Teams that set their own Lifetime" });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Team", "Lifetime", "Lock"]);
    expect(bodyRows(table)).toHaveLength(64);
    const first = within(table).getByRole("link", { name: "Payments Platform 01 Operations" });
    expect(first).toHaveAttribute(
      "href",
      "/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000001?tab=defaults",
    );
    expect(
      within(dialog)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Close"]);

    // The rows narrow as it's typed. The count follows once typing stops,
    // so it isn't read out at every key.
    await userEvent.type(search, "commerce");
    expect(bodyRows(table)).toHaveLength(3);
    expect(status).toHaveTextContent("64 Teams · 7 Locked");
    await waitFor(() => {
      expect(status).toHaveTextContent("3 of 64 Teams · “commerce”");
    });
    expect(bodyRows(table).map((r) => r.textContent)).toEqual([
      "Commerce90 days",
      "Commerce EMEA90 days",
      // Locked, under the name on a phone, and in its column.
      "Commerce SquadLocked365 daysLocked",
    ]);
    await userEvent.type(search, " qzx");
    await waitFor(() => {
      expect(status).toHaveTextContent("0 of 64 Teams · “commerce qzx”");
    });
    expect(bodyRows(table).map((r) => r.textContent)).toEqual(["No Team matches “commerce qzx”."]);

    // Escape first empties the search, then closes, with focus on the count.
    await userEvent.keyboard("{Escape}");
    expect(search).toHaveValue("");
    expect(status).toHaveTextContent("64 Teams · 7 Locked");
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(count).toHaveFocus();

    // It opens again with its search empty.
    await userEvent.click(count);
    expect(screen.getByRole("searchbox", { name: "Search Teams" })).toHaveValue("");
  });

  it("only reads: the save bar keeps its changes, and opening it adds none", async () => {
    useDefaults();
    const sent: string[] = [];
    server.use(
      handlers.rotationOverrides({ overrides: [], teamDefaults: teamDefaults(manyTeams(12)) }),
    );
    server.events.on("request:start", ({ request }) => {
      if (request.method !== "GET") sent.push(`${request.method} ${request.url}`);
    });
    renderApp("/o/contoso/defaults");
    const count = await screen.findByRole("button", {
      name: "12 Teams that set their own Lifetime",
    });

    // Nothing changed: it opens and closes with no save bar.
    await userEvent.click(count);
    await userEvent.type(screen.getByRole("searchbox", { name: "Search Teams" }), "01");
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(count).toHaveFocus();
    expect(bar()).not.toBeInTheDocument();

    // One change: the bar keeps it through the dialog.
    await changeThreshold();
    expect(within(theBar()).getByText("1 unsaved change")).toBeInTheDocument();
    await userEvent.click(count);
    await userEvent.type(screen.getByRole("searchbox", { name: "Search Teams" }), "02{Enter}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(within(theBar()).getByText("1 unsaved change")).toBeInTheDocument();
    expect(sent).toEqual([]);
    server.events.removeAllListeners("request:start");
  });

  it("lists five of what a Lock clears, then the rest in a dialog", async () => {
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
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
            field: "lifetimeDays",
            days: 365,
          },
          {
            kind: "rotation_binding",
            id: "b1b1b1b1-0000-4000-8000-000000000002",
            appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000002",
            appRegistration: "Contoso Payroll API",
            keyVaultSecretName: null,
            vaultUri: "https://kv-contoso-prod.vault.azure.net/",
            registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
            field: "lifetimeDays",
            days: 180,
          },
        ],
        teamDefaults: teamDefaults(manyTeams(7), "lifetimeDays", 2),
      }),
    );
    renderApp("/o/contoso/defaults");
    await screen.findByRole("button", { name: "7 Teams that set their own Lifetime" });
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the Lifetime" }));

    expect(
      await screen.findByText("Locking clears 7 Team defaults and 2 overrides:"),
    ).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Team defaults and overrides the Lock clears" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "Lifetime 90 days, the Team default of Payments Platform 01 Operations, Locked",
      "Lifetime 90 days, the Team default of Payments Platform 02 Operations, Locked",
      "Lifetime 90 days, the Team default of Payments Platform 03 Operations",
      "Lifetime 90 days, the Team default of Payments Platform 04 Operations",
      "Lifetime 90 days, the Team default of Payments Platform 05 Operations",
    ]);
    const more = screen.getByRole("button", { name: "and 4 more" });
    await userEvent.click(more);

    const dialog = screen.getByRole("dialog", {
      name: "Team defaults and overrides the Lock clears",
    });
    expect(within(dialog).getByRole("status")).toHaveTextContent(
      "9 Team defaults and overrides · 2 Locked",
    );
    const table = within(dialog).getByRole("table");
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Team or Rotation binding", "Lifetime", "Lock"]);
    expect(bodyRows(table)).toHaveLength(9);
    // A binding without a Key Vault secret's name is named once.
    expect(
      bodyRows(table)
        .map((r) => r.textContent)
        .filter((t) => t.includes("Contoso Payroll API")),
    ).toEqual(["contoso-prodRotation binding of Contoso Payroll API180 days"]);
    // Named by what's seen, then the vault above it.
    expect(
      within(table).getByRole("link", { name: "hr-sync-secret, contoso-prod" }),
    ).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations/c1c1c1c1-0000-4000-8000-000000000001/bindings/b1b1b1b1-0000-4000-8000-000000000001",
    );
    await userEvent.type(
      within(dialog).getByRole("searchbox", {
        name: "Search Teams, Key Vault secrets and app registrations",
      }),
      "hr sync",
    );
    await waitFor(() => {
      expect(within(dialog).getByRole("status")).toHaveTextContent(
        "1 of 9 Team defaults and overrides · “hr sync”",
      );
    });
    // And by the vault above a binding's name: both overrides are on it.
    const search = within(dialog).getByRole("searchbox", {
      name: "Search Teams, Key Vault secrets and app registrations",
    });
    await userEvent.clear(search);
    await userEvent.type(search, "contoso-prod");
    await waitFor(() => {
      expect(within(dialog).getByRole("status")).toHaveTextContent(
        "2 of 9 Team defaults and overrides · “contoso-prod”",
      );
    });
    await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(more).toHaveFocus();
  });

  it("lists all five a Lock clears, with no more", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({ overrides: [], teamDefaults: teamDefaults(manyTeams(5)) }),
    );
    renderApp("/o/contoso/defaults");
    await screen.findByRole("button", { name: "5 Teams that set their own Lifetime" });
    await userEvent.click(screen.getByRole("checkbox", { name: "Lock the Lifetime" }));
    const list = await screen.findByRole("list", {
      name: "Team defaults and overrides the Lock clears",
    });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    expect(screen.queryByRole("button", { name: /more$/ })).not.toBeInTheDocument();
  });

  it("warns once for the Entra tenants that share a passwordLifetime limit", async () => {
    useDefaults([
      entraTenant("Contoso", 365),
      entraTenant("Fabrikam", 545),
      entraTenant("Northwind Traders", 365),
    ]);
    renderApp("/o/contoso/defaults");
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    const longest = await longestLifetime();
    await waitFor(() => {
      expect(longest).toHaveAccessibleDescription(/Northwind/);
    });
    const errorsOf = (box: HTMLElement) =>
      document.getElementById(box.getAttribute("aria-describedby")?.split(" ")[2] ?? "");
    expect([...(errorsOf(longest)?.children ?? [])].map((p) => p.textContent)).toEqual([
      "Warning: The app management policies of 2 Entra tenants, Contoso and Northwind Traders, limit client secrets to 365 days, so they would refuse the longest Lifetime of 730 days. Allow only Lifetimes of 365 days or less or ask an Entra admin to relax the policies. Until then, Rotation bindings in those Entra tenants can’t use the longer Lifetimes.",
      'Warning: The app management policy of Entra tenant "Fabrikam" limits client secrets to 545 days (passwordLifetime), so it would refuse the longest Lifetime of 730 days. Allow only Lifetimes of 365 days or less or ask an Entra admin to relax the policy. Until then, Rotation bindings in that Entra tenant can’t use the longer Lifetimes.',
    ]);

    // A changed Lifetime over the limit is one error for the two.
    await retype(lifetime, "545");
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    expect(lifetime).toHaveAccessibleDescription(
      /The app management policies of 2 Entra tenants, Contoso and Northwind Traders, limit client secrets to 365 days, so they would refuse a Lifetime of 545 days\. Choose a Lifetime of 365 days or less or ask an Entra admin to relax the policies\./,
    );
    expect(errorsOf(lifetime)?.textContent.match(/a Lifetime of 545 days/g)).toHaveLength(1);
  });

  it("counts more than three Entra tenants in the warning, and the count lists them", async () => {
    const names = ["Contoso", "Fabrikam", "Litware", "Northwind Traders"];
    useDefaults(names.map((n) => entraTenant(n, 365)));
    renderApp("/o/contoso/defaults");
    const count = await screen.findByRole("button", {
      name: "4 Entra tenants: Contoso, Fabrikam, Litware, Northwind Traders",
    });
    expect(count.closest("p")).toHaveTextContent(
      "Warning: The app management policies of 4 Entra tenants limit client secrets to 365 days, so they would refuse the longest Lifetime of 730 days.",
    );
    await userEvent.click(count);
    const popover = screen.getByRole("dialog", {
      name: "The Entra tenants whose policies limit client secrets to 365 days",
    });
    expect(popover).toHaveTextContent("ContosoFabrikamLitwareNorthwind Traders");
  });

  it("names each setting's count, and its list, for its setting", async () => {
    useDefaults();
    server.use(
      handlers.rotationOverrides({
        overrides: [],
        teamDefaults: [
          ...teamDefaults(manyTeams(4), "lifetimeDays"),
          ...teamDefaults(manyTeams(4), "headsUpOffsetDays", 0, 45),
        ],
      }),
    );
    renderApp("/o/contoso/defaults");
    const lifetime = await screen.findByRole("button", {
      name: "4 Teams that set their own Lifetime",
    });
    const headsUp = screen.getByRole("button", {
      name: "4 Teams that set their own Heads-up email",
    });
    // Each name starts with what it shows.
    expect(lifetime).toHaveTextContent(/^4 Teams$/);
    expect(headsUp).toHaveTextContent(/^4 Teams$/);

    await userEvent.click(headsUp);
    const dialog = screen.getByRole("dialog", { name: "Teams that set their own Heads-up email" });
    expect(dialog).toHaveAccessibleDescription(
      "The Organization default is 40 days before expiry.",
    );
    expect(within(dialog).getByRole("columnheader", { name: "Heads-up email" })).toBeVisible();
    expect(within(dialog).getAllByText("45 days before expiry")).toHaveLength(4);
  });

  it("opens more than ten Entra tenants of a warning in a dialog, and an error for them blocks Save", async () => {
    const names = Array.from({ length: 12 }, (_, i) => `Contoso ${String(i + 1).padStart(2, "0")}`);
    useDefaults(names.map((n) => entraTenant(n, 365)));
    renderApp("/o/contoso/defaults");
    const count = await screen.findByRole("button", {
      name: "12 Entra tenants whose policies limit client secrets to 365 days",
    });
    expect(count).toHaveTextContent(/^12 Entra tenants$/);
    expect(count.closest("p")).toHaveTextContent(
      "Warning: The app management policies of 12 Entra tenants limit client secrets to 365 days, so they would refuse the longest Lifetime of 730 days.",
    );
    await userEvent.click(count);
    const dialog = screen.getByRole("dialog", {
      name: "Entra tenants whose policies limit client secrets to 365 days",
    });
    expect(within(dialog).getByRole("status")).toHaveTextContent("12 Entra tenants");
    expect(bodyRows(within(dialog).getByRole("table")).map((r) => r.textContent)).toEqual(names);
    expect(within(dialog).getByRole("searchbox", { name: "Search Entra tenants" })).toHaveFocus();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(count).toHaveFocus();

    // A Lifetime over their limit is an error, which Save names and doesn't send.
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    await retype(lifetime, "545");
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    expect(lifetime).toHaveAccessibleDescription(
      /The app management policies of 12 Entra tenants limit client secrets to 365 days, so they would refuse a Lifetime of 545 days\./,
    );
    expect(lifetime).not.toHaveAccessibleDescription(/Warning/);
    await expectSaveRefused(/^Lifetime$/);
  });

  it("keeps what the API refused for an Entra tenant the page doesn't know yet", async () => {
    useDefaults();
    const perTenant = (tenant: string, limit: number) =>
      `The app management policy of Entra tenant "${tenant}" limits client secrets to ${String(limit)} days (passwordLifetime), so a Lifetime of 730 days would be refused. Choose a Lifetime of 365 days or less or ask an Entra admin to relax the policy.`;
    server.use(
      handlers.setOrgDefaultsInvalid({
        code: "invalid_organization_defaults",
        message: "The Organization defaults break a rule.",
        violations: [
          ["Contoso", 365],
          ["Fabrikam", 545],
        ].map(([t, limit]) => ({
          field: "lifetime.days",
          rule: "lifetime_policy_cap" as const,
          message: perTenant(String(t), Number(limit)),
        })),
      }),
    );
    const { queryClient } = renderApp("/o/contoso/defaults");
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    await retype(lifetime, "730");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(lifetime).toHaveAccessibleDescription(/Entra tenant "Fabrikam"/);
    });

    // It knows Contoso's policy now, and says it itself; Fabrikam's, which
    // only the API knows, stays.
    server.use(handlers.entraTenants({ entraTenants: [entraTenant("Contoso", 365)] }));
    await queryClient.refetchQueries({ queryKey: entraTenantsQuery("contoso").queryKey });
    await waitFor(() => {
      expect(screen.getByText(/so it would refuse the longest Lifetime/)).toBeInTheDocument();
    });
    const description = lifetime.getAttribute("aria-describedby")?.split(" ")[2] ?? "";
    const messages = [...(document.getElementById(description)?.children ?? [])].map(
      (p) => p.textContent,
    );
    expect(messages.filter((m) => m === perTenant("Contoso", 365))).toHaveLength(1);
    expect(messages).toContain(perTenant("Fabrikam", 545));
  });

  it("doesn't repeat what the API refused for each Entra tenant, where the page says it once", async () => {
    useDefaults();
    const perTenant = (tenant: string) =>
      `The app management policy of Entra tenant "${tenant}" limits client secrets to 365 days (passwordLifetime), so a Lifetime of 545 days would be refused. Choose a Lifetime of 365 days or less or ask an Entra admin to relax the policy.`;
    server.use(
      handlers.setOrgDefaultsInvalid({
        code: "invalid_organization_defaults",
        message: "The Organization defaults break a rule.",
        violations: ["Contoso", "Northwind Traders"].map((t) => ({
          field: "lifetime.days",
          rule: "lifetime_policy_cap" as const,
          message: perTenant(t),
        })),
      }),
    );
    const { queryClient } = renderApp("/o/contoso/defaults");
    await field("Rotation");
    const lifetime = screen.getByRole("textbox", { name: "Lifetime" });
    // Lookout doesn't know the policies yet, so the API says why, for each.
    await retype(lifetime, "545");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(lifetime).toHaveAccessibleDescription(/Entra tenant "Northwind Traders"/);
    });
    expect(lifetime).toHaveAccessibleDescription(/Entra tenant "Contoso"/);

    // Now it knows them, and says it once for both.
    server.use(
      handlers.entraTenants({
        entraTenants: [entraTenant("Contoso", 365), entraTenant("Northwind Traders", 365)],
      }),
    );
    await queryClient.refetchQueries({ queryKey: entraTenantsQuery("contoso").queryKey });
    await waitFor(() => {
      expect(lifetime).toHaveAccessibleDescription(
        /The app management policies of 2 Entra tenants, Contoso and Northwind Traders, limit client secrets to 365 days, so they would refuse a Lifetime of 545 days\./,
      );
    });
    expect(lifetime).not.toHaveAccessibleDescription(/Entra tenant "/);
  });
});

describe("Organization defaults' one save bar", () => {
  /** The Overview the sidebar's link opens, with nothing in it. */
  function useOverview() {
    server.use(handlers.teams({ teams: [] }), handlers.emptySummary());
  }

  /** Whether the browser would ask before the tab closed or reloaded. */
  function asksOnUnload() {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  }

  it("isn't there until something changes, and counts the settings that differ", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const threshold = await field("Rotation");
    expect(bar()).not.toBeInTheDocument();
    // The status line is in the page already, saying nothing, so the first change is heard.
    expect(formStatus()).toHaveTextContent(/^$/);
    expect(theForm().querySelector("[data-changed]")).toBeNull();

    await userEvent.clear(threshold);
    await userEvent.type(threshold, "25");
    // The bar comes, and focus stays in the setting.
    expect(threshold).toHaveFocus();
    expect(bar()).toHaveTextContent("1 unsaved change");
    expect(formStatus()).toHaveTextContent("1 unsaved change");
    expect(threshold).toHaveAccessibleName("Rotation not saved");
    expect(saveButton()).toHaveAccessibleDescription("1 unsaved change");
    expect(saveButton()).toBeEnabled();

    // A Lock is a setting of its own.
    const lock = screen.getByRole("checkbox", { name: "Lock the rotation" });
    await userEvent.click(lock);
    expect(lock).toHaveAccessibleName("Lock the rotation not saved");
    expect(bar()).toHaveTextContent("2 unsaved changes");
    expect(theForm().querySelectorAll("[data-changed]")).toHaveLength(2);

    // Put back, a setting isn't a change.
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "30");
    expect(threshold).toHaveAccessibleName("Rotation");
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(lock);
    expect(bar()).not.toBeInTheDocument();
    expect(formStatus()).toHaveTextContent(/^$/);
  });

  it("keeps the form and its changes when a reload of the Organization fails, but not when it's gone", async () => {
    useDefaults();
    const { queryClient } = renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold();
    const form = theForm();
    const failWith = (status: number, code: string, message: string) => {
      server.use(
        http.get("*/api/v1/orgs/:orgSlug", () => HttpResponse.json({ code, message }, { status })),
      );
      return queryClient
        .refetchQueries({ queryKey: orgQuery("contoso").queryKey, exact: true })
        .catch(() => undefined);
    };
    await failWith(503, "internal", "Lookout couldn’t reach its database. Try again.");
    // Said once, inside the page, under its title.
    const why = await screen.findByText(/couldn’t reach its database/);
    expect(screen.getAllByText(/couldn’t reach its database/)).toHaveLength(1);
    const main = screen.getByRole("main");
    expect(main).toContainElement(why);
    expect(
      within(main)
        .getByRole("heading", { level: 1, name: "Organization defaults" })
        .compareDocumentPosition(why) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(theForm()).toBe(form);
    expect(threshold).toHaveValue("25");
    expect(bar()).toHaveTextContent("1 unsaved change");

    // Gone, the Organization says so, in place of the page.
    await failWith(
      404,
      "organization_not_found",
      "There's no Organization contoso that you're a member of.",
    );
    expect(
      await screen.findByRole("heading", { name: "Organization not found" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("form", { name: "Organization defaults" })).toBeNull();
  });

  it("compares numbers as numbers: 030 days is no change from 30", async () => {
    useDefaults();
    renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold("030");
    // As typed, but not a change.
    expect(threshold).toHaveValue("030");
    expect(threshold).toHaveAccessibleName("Rotation");
    expect(bar()).not.toBeInTheDocument();
    const warning = await field("Expiry warning email 3");
    await userEvent.clear(warning);
    await userEvent.type(warning, "07");
    expect(bar()).not.toBeInTheDocument();
    await userEvent.type(warning, "1");
    expect(theBar()).toHaveTextContent("1 unsaved change");
  });

  it("discards every change without asking, and sends nothing", async () => {
    // No handler for any PUT: a request would fail the test.
    useDefaults();
    renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold();
    const timeZone = await screen.findByRole("combobox", { name: "Organization time zone" });
    await userEvent.selectOptions(timeZone, "Europe/London");
    const handling = screen.getByRole("combobox", { name: "Orphan handling" });
    await userEvent.selectOptions(handling, "report_only");
    expect(bar()).toHaveTextContent("3 unsaved changes");

    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(bar()).not.toBeInTheDocument();
    expect(threshold).toHaveValue("30");
    expect(timeZone).toHaveValue("UTC");
    expect(handling).toHaveValue("delete");
    expect(theForm().querySelector("[data-changed]")).toBeNull();
    expect(formStatus()).toHaveTextContent("Discarded 3 changes.");
    // Focus goes back to the setting that last had it.
    await waitFor(() => {
      expect(handling).toHaveFocus();
    });
    // Nothing is left to lose.
    expect(asksOnUnload()).toBe(false);
  });

  it("while it saves, disables the settings, keeps focus on Save, and starts no second save", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/defaults", async ({ request }) => {
        const body = (await request.json()) as object;
        sent.push(body);
        await held;
        return HttpResponse.json(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold();
    const save = saveButton();
    await userEvent.click(save);

    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saving 1 change…");
    });
    expect(formStatus()).toHaveTextContent("Saving 1 change…");
    expect(save).toHaveFocus();
    expect(save).toHaveAttribute("aria-disabled", "true");
    expect(save).toHaveAttribute("aria-busy", "true");
    expect(within(theBar()).getByRole("button", { name: "Discard" })).toBeDisabled();
    expect(threshold).toBeDisabled();
    expect(screen.getByRole("combobox", { name: "Orphan handling" })).toBeDisabled();
    // A second press, and Enter, send nothing more.
    await userEvent.click(save);
    fireEvent.submit(theForm());
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });

    release();
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 1 change.");
    });
    expect(threshold).toBeEnabled();
    expect(threshold).toHaveValue("25");
    expect(sent).toHaveLength(1);
    // Save has gone with the change, so focus goes back to the setting.
    await waitFor(() => {
      expect(threshold).toHaveFocus();
    });
  });

  describe("with a reload of the defaults out as it saves", () => {
    /**
     * Answers the page's first GET of the defaults at once, with the built-in
     * defaults, and holds each later one, a reload, until release; it then
     * answers what was saved before the save, as a reload that read the
     * database first would.
     */
    function holdReloads() {
      let release = () => {};
      const held = new Promise<void>((resolve) => {
        release = resolve;
      });
      let gets = 0;
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/defaults", async () => {
          gets++;
          if (gets > 1) await held;
          return HttpResponse.json(builtinDefaults());
        }),
      );
      return {
        release,
        get reloads() {
          return gets - 1;
        },
      };
    }

    it("doesn't let a reload that started before Save put back the old value", async () => {
      useDefaults();
      server.use(handlers.setOrgDefaults());
      const reload = holdReloads();
      const { queryClient } = renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold();
      // As the window regains focus, as the person comes back to press Save.
      void queryClient.refetchQueries({ queryKey: orgDefaultsQuery("contoso").queryKey });
      await waitFor(() => {
        expect(reload.reloads).toBe(1);
      });
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      reload.release();
      // The old answer arrives, and changes nothing.
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(threshold).toHaveValue("25");
      expect(threshold).toHaveAccessibleName("Rotation");
      expect(
        queryClient.getQueryData(orgDefaultsQuery("contoso").queryKey)?.rotationThreshold.days,
      ).toBe(25);
    });

    it("cancels only the parts' own queries, not those their keys begin, such as the overrides", async () => {
      useDefaults();
      server.use(handlers.setOrgDefaults());
      const { queryClient } = renderApp("/o/contoso/defaults");
      await changeThreshold();
      const cancelled: unknown[] = [];
      const cancel = vi.spyOn(queryClient, "cancelQueries").mockImplementation((filters) => {
        cancelled.push(filters);
        return Promise.resolve();
      });
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      cancel.mockRestore();
      expect(cancelled).toEqual([
        { queryKey: orgDefaultsQuery("contoso").queryKey, exact: true },
        { queryKey: orgDefaultsQuery("contoso").queryKey, exact: true },
      ]);
      // The overrides' key begins with the defaults'.
      expect(
        queryClient
          .getQueryCache()
          .findAll({ queryKey: orgDefaultsQuery("contoso").queryKey })
          .map((q) => q.queryKey),
      ).toContainEqual(rotationOverridesQuery("contoso").queryKey);
    });

    it("doesn't let a reload that started during the save put back the old value", async () => {
      let answerPut = () => {};
      const putHeld = new Promise<void>((resolve) => {
        answerPut = resolve;
      });
      useDefaults();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/defaults", async ({ request }) => {
          const body = (await request.json()) as object;
          await putHeld;
          return HttpResponse.json(body);
        }),
      );
      const reload = holdReloads();
      const { queryClient } = renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold();
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("Saving 1 change…");
      });
      // The window regains focus while the save is out.
      void queryClient.refetchQueries({ queryKey: orgDefaultsQuery("contoso").queryKey });
      await waitFor(() => {
        expect(reload.reloads).toBe(1);
      });
      answerPut();
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      reload.release();
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(threshold).toHaveValue("25");
      expect(
        queryClient.getQueryData(orgDefaultsQuery("contoso").queryKey)?.rotationThreshold.days,
      ).toBe(25);
    });
  });

  it("says it saved for 4 seconds, then goes, or goes at the next change", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      useDefaults();
      server.use(handlers.setOrgDefaults());
      renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold();
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(bar()).toHaveTextContent("Saved 1 change.");
      });
      expect(within(theBar()).queryByRole("button")).not.toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(3900);
      });
      expect(bar()).toHaveTextContent("Saved 1 change.");
      act(() => {
        vi.advanceTimersByTime(200);
      });
      expect(bar()).not.toBeInTheDocument();

      await changeThreshold("20");
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(bar()).toHaveTextContent("Saved 1 change.");
      });
      await userEvent.type(threshold, "1");
      expect(bar()).toHaveTextContent("1 unsaved change");
      expect(bar()).not.toHaveTextContent("Saved");
    } finally {
      vi.useRealTimers();
    }
  });

  it("says nothing was saved when no part saves, and keeps every change", async () => {
    const unreachable = () =>
      HttpResponse.json(
        { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
        { status: 503 },
      );
    useDefaults();
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/defaults", unreachable),
      http.put("*/api/v1/orgs/:orgSlug/time-zone", unreachable),
    );
    renderApp("/o/contoso/defaults");
    const threshold = await changeThreshold();
    await userEvent.selectOptions(
      await screen.findByRole("combobox", { name: "Organization time zone" }),
      "Europe/London",
    );
    await userEvent.click(saveButton());
    const alert = await within(theForm()).findByRole("alert");
    expect(alert).toHaveTextContent(/^Nothing was saved\./);
    expect(alert).toHaveTextContent(
      "The defaults didn’t save: Lookout couldn’t reach its database.",
    );
    expect(alert).toHaveTextContent(
      "The time zone didn’t save: Lookout couldn’t reach its database.",
    );
    expect(alert).toHaveTextContent("Your changes are still here.");
    expect(bar()).toHaveTextContent("2 unsaved changes");
    expect(threshold).toHaveValue("25");
  });

  it("saves with Enter in a text field, and the keyboard reaches Discard, then Save, after the settings", async () => {
    const sent: unknown[] = [];
    useDefaults();
    server.use(
      handlers.setOrgDefaults((body) => {
        sent.push(body);
      }),
    );
    renderApp("/o/contoso/defaults");
    await changeThreshold();
    // From the last setting, Tab goes on to the bar.
    screen.getByRole("combobox", { name: "Orphan handling" }).focus();
    await userEvent.tab();
    expect(within(theBar()).getByRole("button", { name: "Discard" })).toHaveFocus();
    await userEvent.tab();
    expect(saveButton()).toHaveFocus();
    // Escape doesn't discard.
    await userEvent.keyboard("{Escape}");
    expect(bar()).toHaveTextContent("1 unsaved change");

    const headsUp = await field("Heads-up email");
    await userEvent.clear(headsUp);
    await userEvent.type(headsUp, "45{Enter}");
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 2 changes.");
    });
    expect(sent).toEqual([
      {
        ...builtinDefaults(),
        rotationThreshold: { days: 25, locked: false },
        headsUpOffset: { days: 45, locked: false },
      },
    ]);
  });

  describe("on leaving with changes unsaved", () => {
    const dialog = () => screen.getByRole("dialog", { name: "Leave without saving?" });
    const overview = () =>
      within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
        name: "Overview",
      });

    it("asks, and Keep editing stays with the changes", async () => {
      useDefaults();
      useOverview();
      renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold();
      await userEvent.click(overview());

      expect(dialog()).toHaveAccessibleDescription(
        "You have 1 unsaved change on Organization defaults. If you leave, they’re discarded.",
      );
      expect(within(dialog()).getByRole("button", { name: "Keep editing" })).toHaveFocus();
      expect(
        within(dialog())
          .getAllByRole("button")
          .map((b) => b.textContent),
      ).toEqual(["Discard changes", "Keep editing", expect.stringMatching(/^Save and leave/)]);
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(window.location.pathname).toBe("/o/contoso/defaults");
      expect(threshold).toHaveValue("25");
      expect(bar()).toHaveTextContent("1 unsaved change");

      // Escape stays too.
      await userEvent.click(overview());
      await userEvent.keyboard("{Escape}");
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(window.location.pathname).toBe("/o/contoso/defaults");
      expect(threshold).toHaveValue("25");
    });

    it("goes with Discard changes, and coming back shows what's saved", async () => {
      useDefaults();
      useOverview();
      renderApp("/o/contoso/defaults");
      await changeThreshold();
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(window.location.pathname).toBe("/o/contoso");

      await userEvent.click(
        within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Defaults",
        }),
      );
      expect(await field("Rotation")).toHaveValue("30");
      expect(bar()).not.toBeInTheDocument();
      // Clean, nothing asks.
      await userEvent.click(overview());
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    it("saves, then goes, with Save and leave", async () => {
      const sent: unknown[] = [];
      useDefaults();
      useOverview();
      server.use(
        handlers.setOrgDefaults((body) => {
          sent.push(body);
        }),
      );
      renderApp("/o/contoso/defaults");
      await changeThreshold();
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(sent).toEqual([
        { ...builtinDefaults(), rotationThreshold: { days: 25, locked: false } },
      ]);
    });

    it("stays, with focus on the setting, when Save and leave can't save it", async () => {
      useDefaults();
      useOverview();
      renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold("abc");
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      });
      expect(window.location.pathname).toBe("/o/contoso/defaults");
      await waitFor(() => {
        expect(threshold).toHaveFocus();
      });
      expect(within(theForm()).getByRole("alert")).toHaveTextContent(
        "1 setting needs fixing before this can save.",
      );
    });

    it("gives focus to the box of a number out of order, not to its point on the line", async () => {
      useDefaults();
      useOverview();
      renderApp("/o/contoso/defaults");
      await changeThreshold("50");
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      await waitFor(() => {
        expect(screen.getByRole("textbox", { name: "Heads-up email" })).toHaveFocus();
      });
      expect(screen.getByRole("slider", { name: "Heads-up email" })).toBeInvalid();
    });

    it("stays, and the bar says why, when Save and leave fails", async () => {
      useDefaults();
      useOverview();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/defaults", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
            { status: 503 },
          ),
        ),
      );
      renderApp("/o/contoso/defaults");
      const threshold = await changeThreshold();
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      // The question closes once the save's end has rendered.
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      });
      expect(within(theForm()).getByRole("alert")).toHaveTextContent(
        "Nothing was saved.The defaults didn’t save: Lookout couldn’t reach its database.",
      );
      expect(window.location.pathname).toBe("/o/contoso/defaults");
      expect(threshold).toHaveValue("25");
    });

    it("asks on Back, and Keep editing leaves the person where they were", async () => {
      useDefaults();
      useOverview();
      renderApp("/o/contoso");
      await userEvent.click(
        within(await screen.findByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Defaults",
        }),
      );
      const threshold = await changeThreshold();
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(window.location.pathname).toBe("/o/contoso/defaults");
      });
      expect(threshold).toHaveValue("25");

      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      // Forward brings back what's saved, never the draft.
      act(() => {
        window.history.forward();
      });
      expect(await field("Rotation")).toHaveValue("30");
      expect(bar()).not.toBeInTheDocument();
    });

    // jsdom doesn't reproduce the history's relative undo that a second
    // Back under the question broke (#388): this passes with that bug back.
    // Only web/e2e/settings-save.spec.ts's "Back twice" tests guard it.
    it("comes back to the form's entry on Keep editing, after Back twice, and asks on the next Back", async () => {
      useDefaults();
      useOverview();
      server.use(handlers.myTeams());
      renderApp("/o/contoso");
      // Three entries: the Overview, Teams, then Defaults.
      const nav = await screen.findByRole("navigation", { name: "Organization" });
      await userEvent.click(within(nav).getByRole("link", { name: "Teams" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Teams" })).toBeInTheDocument();
      await userEvent.click(within(nav).getByRole("link", { name: "Defaults" }));
      const threshold = await changeThreshold();
      const entry = () => (window.history.state as { __TSR_index?: number }).__TSR_index;
      const at = entry();
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(entry()).toBe((at ?? 0) - 2);
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(entry()).toBe(at);
      });
      expect(window.location.pathname).toBe("/o/contoso/defaults");
      expect(threshold).toHaveValue("25");

      // Not swallowed: the next Back asks again.
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(entry()).toBe(at);
      });
      expect(threshold).toHaveValue("25");
    });

    it("asks before Sign out ends the session", async () => {
      const signedOut: Request[] = [];
      useDefaults();
      server.use(
        handlers.signOut((request) => {
          signedOut.push(request);
        }),
        handlers.getMeta(),
      );
      renderApp("/o/contoso/defaults");
      await changeThreshold();
      const signOut = async () => {
        await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
        await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
      };
      await signOut();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      expect(signedOut).toEqual([]);
      expect(bar()).toHaveTextContent("1 unsaved change");

      await signOut();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
      expect(signedOut).toHaveLength(1);
    });

    it("asks at once when Sign out is pressed while it saves, and signs out once, after the save", async () => {
      let release = () => {};
      const putHeld = new Promise<void>((resolve) => {
        release = resolve;
      });
      const signedOut: Request[] = [];
      useDefaults();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/defaults", async ({ request }) => {
          const body = (await request.json()) as object;
          await putHeld;
          return HttpResponse.json(body);
        }),
        handlers.signOut((request) => {
          signedOut.push(request);
        }),
        handlers.getMeta(),
      );
      renderApp("/o/contoso/defaults");
      await changeThreshold();
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("Saving 1 change…");
      });
      await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
      await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
      // The press is answered at once, by the question, which says it's
      // saving, and nothing signs out yet (#417).
      const leave = await screen.findByRole("dialog", { name: "Leave without saving?" });
      expect(within(leave).getByRole("status")).toHaveTextContent("Saving your change…");
      expect(signedOut).toEqual([]);
      release();
      expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
      expect(signedOut).toHaveLength(1);
    });

    it("has the browser ask before the tab closes, only while something isn't saved", async () => {
      useDefaults();
      server.use(handlers.setOrgDefaults());
      renderApp("/o/contoso/defaults");
      await field("Rotation");
      expect(asksOnUnload()).toBe(false);
      await changeThreshold();
      expect(asksOnUnload()).toBe(true);
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(asksOnUnload()).toBe(false);
    });
  });
});
