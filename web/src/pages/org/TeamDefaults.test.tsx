import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import type { Team, TeamRotationDefaults } from "../../api/client";
import { builtinDefaults, type OrganizationDefaults } from "../../rotationPolicy";
import {
  contoso,
  fabrikam,
  handlers,
  noLocks,
  organizationSources,
  summary,
  testMeWithOrgs,
} from "../../test/handlers";
import { orgQuery, teamQuery, teamRotationDefaultsQuery } from "../../api/queries";
import { renderApp } from "../../test/render";
import { scheduleColour, scheduleShapes } from "../../test/schedule";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const blake = { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" };

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 2,
  owners: [avery],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

/** A Team's defaults that set nothing, version 0. */
function nothingSet(over: Partial<TeamRotationDefaults> = {}): TeamRotationDefaults {
  return {
    teamId: payments.id,
    own: {},
    locked: noLocks(),
    vault: null,
    vaultLocked: false,
    effective: organizationSources(),
    version: 0,
    updatedAt: null,
    updatedBy: null,
    canManage: true,
    ...over,
  };
}

/** The query client of the app openDefaults last rendered. */
let lastQueryClient: ReturnType<typeof renderApp>["queryClient"] | undefined;

/** Renders the Team page's Defaults tab, for a Team with these defaults. */
async function openDefaults(
  team: Team,
  defaults: TeamRotationDefaults,
  org: OrganizationDefaults = builtinDefaults(),
  organization = contoso,
) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(organization),
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    handlers.appRegistrationSummary(summary()),
    handlers.teamDigest({
      cadence: "weekly",
      time: "08:00",
      weekday: "monday",
      monthDay: 1,
      timeZone: "Europe/London",
      nextDigestAt: "2026-11-23T08:00:00Z",
      canManage: true,
      canSendToSelf: true,
      recipients: 3,
      members: 3,
      membersReceiving: 3,
      extraAddresses: 0,
      sendsToRecipientsLeft: 3,
    }),
    handlers.orgDefaults(org),
    handlers.teamRotationDefaults(defaults),
    handlers.teamRotationOverrides(),
    handlers.teamKeyVaults([]),
  );
  const { queryClient } = renderApp(`/o/${organization.slug}/teams/${team.id}?tab=defaults`);
  lastQueryClient = queryClient;
  return screen.findByRole("tabpanel", { name: "Defaults" });
}

/** The Defaults tab's form, once it has loaded. */
function theForm() {
  return screen.getByRole("form", { name: "Team defaults of Payments" });
}

/** The save bar, which is there only while something isn't saved. */
function bar() {
  return screen.queryByRole("region", { name: "Unsaved changes" });
}

/** The save bar's Save. */
function saveButton() {
  const region = bar();
  if (!region) throw new Error("The save bar isn't showing: change a setting first.");
  return within(region).getByRole("button", { name: "Save" });
}

/** Presses Save, and waits for the bar to say it saved. */
async function saveAll(changes: string) {
  await userEvent.click(saveButton());
  await waitFor(() => {
    expect(bar()).toHaveTextContent(`Saved ${changes}.`);
  });
}

/** Records every request but a GET, as "PUT /api/v1/…". */
function recordWrites() {
  const sent: string[] = [];
  server.events.on("request:start", ({ request }) => {
    if (request.method !== "GET") sent.push(`${request.method} ${new URL(request.url).pathname}`);
  });
  return sent;
}

/** Types text in a box, over what's in it. */
async function retype(box: HTMLElement, text: string) {
  await userEvent.clear(box);
  await userEvent.type(box, text);
}

describe("A Team's Defaults tab", () => {
  it("comes before Activity, for the Team's members", async () => {
    await openDefaults(payments, nothingSet());
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs.slice(-2)).toEqual(["Defaults", "Activity"]);
  });

  it("isn't there for someone outside the Team", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team({ ...payments, owners: [blake], myRole: null, canManage: false }),
      handlers.appRegistrationSummary(summary()),
      handlers.teamDigest({
        cadence: "weekly",
        time: "08:00",
        weekday: "monday",
        monthDay: 1,
        timeZone: "Europe/London",
        nextDigestAt: "2026-11-23T08:00:00Z",
        canManage: false,
        canSendToSelf: false,
        recipients: 3,
        members: 3,
        membersReceiving: 3,
        extraAddresses: 0,
        sendsToRecipientsLeft: 3,
      }),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=defaults`);
    expect(await screen.findByRole("tab", { name: "Members, 2" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.queryByRole("tab", { name: "Defaults" })).toBeNull();
  });

  it("lets a Team owner set the Team's own values, blank following the Organization", async () => {
    const sent: unknown[] = [];
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.setTeamRotationDefaults(
        (body) =>
          nothingSet({
            own: body.own,
            version: 1,
            updatedAt: "2026-11-28T10:14:00Z",
            updatedBy: avery,
            effective: {
              ...organizationSources(),
              rotationThresholdDays: { days: 21, source: "team", lockedBy: null },
            },
          }),
        (b) => sent.push(b),
      ),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    expect(threshold).toHaveValue("");
    expect(threshold).toHaveAttribute("placeholder", "Organization default: 30");
    const lifetime = within(form).getByLabelText("Lifetime");
    expect(lifetime).toHaveValue("");
    expect(lifetime).toHaveAttribute("placeholder", "Organization default: 180");
    expect(lifetime).toHaveAccessibleDescription(
      /from the day it’s created: 7 to 730 days\. Organization default: 180\./,
    );
    // No Save until something changes.
    expect(bar()).toBeNull();

    await userEvent.type(threshold, "45");
    // With the Organization's Heads-up email at 40, that breaks a rule,
    // which the Heads-up email shows, so Save sends nothing, and goes there.
    const headsUp = within(form).getByRole("textbox", { name: "Heads-up email" });
    expect(headsUp).toHaveAccessibleDescription(
      /Heads-up email must go out before the rotation: more than 45 days before expiry/,
    );
    await userEvent.click(saveButton());
    const alert = within(bar() ?? form).getByRole("alert");
    expect(alert).toHaveTextContent("1 setting needs fixing before this can save.");
    expect(within(alert).getByRole("link", { name: "Heads-up email" })).toBeVisible();
    expect(headsUp).toHaveFocus();
    expect(sent).toEqual([]);
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "21");
    expect(form).toHaveTextContent("Not saved yet.");
    expect(threshold).toHaveAccessibleName("Rotation not saved");
    const grace = within(form).getByRole("textbox", { name: "Grace period" });
    await userEvent.type(grace, "8");
    expect(grace).toHaveAccessibleDescription(/must be 0 to 7 days after expiry\./);
    await userEvent.clear(grace);
    await userEvent.type(grace, "3");
    await saveAll("2 changes");
    expect(sent).toEqual([
      {
        own: {
          lifetimeDays: null,
          rotationThresholdDays: 21,
          headsUpOffsetDays: null,
          deletionWarningOffsetDays: null,
          gracePeriodDays: 3,
        },
        locked: noLocks(),
        vault: null,
        vaultLocked: false,
        version: 0,
      },
    ]);
    expect(threshold).toHaveValue("21");
    expect(form).not.toHaveTextContent("Not saved yet.");
    expect(form).toHaveTextContent("Last changed by Avery Operator");
    expect(threshold).toHaveAccessibleName("Rotation");
    // Numbers are compared as numbers: "021" is no change from 21.
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "021");
    expect(threshold).toHaveValue("021");
    expect(bar()).toBeNull();
  });

  it("draws what follows the Organization, the Team's own and each Lock, and a link goes back to the default", async () => {
    const sent: { own: Record<string, unknown> }[] = [];
    const org = builtinDefaults();
    org.deletionWarningOffset = { days: 15, locked: true };
    const panel = await openDefaults(
      payments,
      nothingSet({
        own: { rotationThresholdDays: 21, headsUpOffsetDays: 45 },
        locked: { ...noLocks(), headsUpOffsetDays: true },
      }),
      org,
    );
    server.use(
      handlers.setTeamRotationDefaults(
        (body) => nothingSet({ own: body.own, locked: body.locked ?? noLocks(), version: 1 }),
        (b) => sent.push(b as { own: Record<string, unknown> }),
      ),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    expect(scheduleShapes(form)).toEqual({
      created: "hollow",
      headsUp: "lock",
      rotation: "filled",
      deletionWarning: "lock",
      gracePeriod: "hollow",
    });

    // Only the Team's own, unlocked, has a link: a Lock needs a value to hold.
    const links = () => within(form).queryAllByRole("button", { name: /^Follow the/ });
    expect(links().map((b) => [b.textContent, b.getAttribute("aria-label")])).toEqual([
      ["Follow the Organization default", "Follow the Organization default for the rotation"],
    ]);
    // The Organization's is seen once: under a box that has the Team's own,
    // and in one that's blank. A screen reader gets it either way.
    const rotation = within(form).getByRole("textbox", { name: /^Rotation/ });
    const inherited = within(form).getByText("Organization default: 30.");
    expect(inherited).not.toHaveClass("sr-only");
    expect(rotation).toHaveAccessibleDescription(/Organization default: 30\./);
    expect(within(form).getByText("Organization default: 180.")).toHaveClass("sr-only");
    await userEvent.click(links()[0] as HTMLElement);
    expect(rotation).toHaveValue("");
    expect(rotation).toHaveAttribute("placeholder", "Organization default: 30");
    expect(inherited).toHaveClass("sr-only");
    expect(rotation).toHaveAccessibleDescription(/Organization default: 30\./);
    expect(rotation).toHaveFocus();
    expect(links()).toEqual([]);
    expect(scheduleShapes(form)).toMatchObject({ rotation: "hollow" });
    await saveAll("1 change");
    expect(sent[0]?.own).toMatchObject({ rotationThresholdDays: null, headsUpOffsetDays: 45 });

    // Not a number: its point goes, and the link clears it.
    await userEvent.type(rotation, "x");
    expect(scheduleShapes(form)).not.toHaveProperty("rotation");
    // The Team's own Lock isn't grey, as one above is, though its box is
    // empty and nothing says so until the rotation is a number.
    const headsUp = within(form).getByRole("textbox", { name: /^Heads-up email/ });
    await userEvent.clear(headsUp);
    expect(scheduleShapes(form)).toMatchObject({ headsUp: "lock" });
    expect(scheduleColour("headsUp", form)).toBe("text-fg-3");
    expect(scheduleColour("deletionWarning", form)).toBe("text-fg-2");
    await userEvent.type(headsUp, "45");
    await userEvent.click(links()[0] as HTMLElement);
    expect(bar()).toBeNull();
  });

  it("shows a value the Organization Locks, and doesn't send it", async () => {
    const sent: { own: Record<string, unknown> }[] = [];
    const org = builtinDefaults();
    org.headsUpOffset = { days: 60, locked: true };
    const panel = await openDefaults(
      payments,
      nothingSet({
        own: { rotationThresholdDays: 21 },
        version: 3,
        updatedAt: "2026-11-21T09:00:00Z",
        updatedBy: { id: blake.id, displayName: "Alex Kim" },
      }),
      org,
    );
    server.use(
      handlers.setTeamRotationDefaults(
        (body) => nothingSet({ own: body.own, version: 4 }),
        (b) => sent.push(b as { own: Record<string, unknown> }),
      ),
    );
    const form = await within(panel).findByRole("form");
    const headsUp = within(form).getByRole("textbox", { name: "Heads-up email" });
    expect(headsUp).toBeDisabled();
    expect(headsUp).toHaveValue("60");
    expect(form).toHaveTextContent("Locked by the Organization defaults. Every Team uses 60 days.");
    expect(within(form).getByRole("textbox", { name: "Rotation" })).toHaveValue("21");
    expect(form).toHaveTextContent("Last changed by Alex Kim");

    await retype(within(form).getByLabelText("Lifetime"), "365");
    await saveAll("1 change");
    // From the version it opened.
    expect(sent[0]).toMatchObject({ version: 3 });
    expect(sent[0]?.own).toEqual({
      lifetimeDays: 365,
      rotationThresholdDays: 21,
      headsUpOffsetDays: null,
      deletionWarningOffsetDays: null,
      gracePeriodDays: null,
    });
  });

  it("Locks a value, listing the overrides the Lock clears before saving", async () => {
    const sent: { own: Record<string, unknown>; locked?: Record<string, boolean> }[] = [];
    const org = builtinDefaults();
    org.headsUpOffset = { days: 60, locked: true };
    const panel = await openDefaults(payments, nothingSet({ own: { lifetimeDays: 365 } }), org);
    server.use(
      handlers.teamRotationOverrides([
        {
          kind: "rotation_binding",
          id: "e0e0e0e0-0000-4000-8000-000000000001",
          appRegistrationId: "e1e1e1e1-0000-4000-8000-000000000001",
          appRegistration: "billing-api",
          keyVaultSecretName: "billing-api-client-secret",
          vaultUri: "https://kv-payments.vault.azure.net/",
          registeredVault: null,
          field: "rotationThresholdDays",
          days: 20,
        },
        {
          kind: "rotation_binding",
          id: "e0e0e0e0-0000-4000-8000-000000000002",
          appRegistrationId: "e1e1e1e1-0000-4000-8000-000000000002",
          appRegistration: "ledger-export",
          keyVaultSecretName: "ledger-export-secret",
          vaultUri: "https://kv-payments.vault.azure.net/",
          registeredVault: null,
          field: "deletionWarningOffsetDays",
          days: 10,
        },
      ]),
      handlers.setTeamRotationDefaults(
        (body) => nothingSet({ own: body.own, locked: body.locked ?? noLocks(), version: 1 }),
        (b) => sent.push(b as (typeof sent)[number]),
      ),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    // What the Organization Locks has no Lock of the Team's.
    expect(within(form).queryByRole("checkbox", { name: "Lock the Heads-up email" })).toBeNull();
    expect(within(form).getByRole("checkbox", { name: "Lock the Lifetime" })).not.toBeChecked();

    // Locking a blank value Locks the one in force.
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    await userEvent.click(within(form).getByRole("checkbox", { name: "Lock the rotation" }));
    expect(threshold).toHaveValue("30");
    const clears = await within(form).findByRole("list", { name: "Overrides the Lock clears" });
    expect(
      within(clears)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "Rotation 20 days on the Rotation binding kv-payments.vault.azure.net / billing-api-client-secret of billing-api",
    ]);
    expect(form).toHaveTextContent("Locking clears 1 override:");
    expect(form).toHaveTextContent(
      "Every Rotation binding of Payments then uses the Locked value.",
    );

    // The Lock and the value it fills in are a change each.
    expect(bar()).toHaveTextContent("2 unsaved changes");
    expect(
      within(form).getByRole("checkbox", { name: "Lock the rotation not saved" }),
    ).toBeChecked();

    // A Lock needs a value to hold.
    await userEvent.clear(threshold);
    expect(form).toHaveTextContent(/set the rotation to Lock it/);
    await userEvent.click(saveButton());
    expect(within(bar() ?? form).getByRole("alert")).toHaveTextContent(
      "1 setting needs fixing before this can save.",
    );
    expect(sent).toEqual([]);
    await userEvent.type(threshold, "21");
    await saveAll("2 changes");
    expect(sent).toEqual([
      {
        own: {
          lifetimeDays: 365,
          rotationThresholdDays: 21,
          headsUpOffsetDays: null,
          deletionWarningOffsetDays: null,
          gracePeriodDays: null,
        },
        locked: { ...noLocks(), rotationThresholdDays: true },
        vault: null,
        vaultLocked: false,
        version: 0,
      },
    ]);
    // Saved, the Lock clears nothing more.
    expect(within(form).getByRole("checkbox", { name: "Lock the rotation" })).toBeChecked();
    expect(within(form).queryByRole("list", { name: "Overrides the Lock clears" })).toBeNull();
  });

  it("takes back the value a Lock filled in when it's unticked, but not one typed over it", async () => {
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.setTeamRotationDefaults((body) => nothingSet({ own: body.own, version: 1 })),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    const lockOf = () => within(form).getByRole("checkbox", { name: /^Lock the rotation/ });

    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("30");
    expect(bar()).toHaveTextContent("2 unsaved changes");
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("");
    expect(bar()).toBeNull();

    // Typed over, the value is the person's, and stays.
    await userEvent.click(lockOf());
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "30");
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("30");
    expect(bar()).toHaveTextContent("1 unsaved change");
    // A value the person had cleared, filled by the Lock, is cleared again
    // on unticking it, not put back to what's saved.
    await userEvent.click(within(bar() ?? form).getByRole("button", { name: "Discard" }));
    await userEvent.type(threshold, "21");
    await saveAll("1 change");
    await userEvent.clear(threshold);
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("30");
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("");
    expect(bar()).toHaveTextContent("1 unsaved change");
  });

  it("forgets what a Lock filled in once nothing is unsaved, so a value saved since isn't taken back", async () => {
    const panel = await openDefaults(payments, nothingSet());
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    const lockOf = () => within(form).getByRole("checkbox", { name: /^Lock the rotation/ });
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("30");
    await userEvent.click(within(bar() ?? form).getByRole("button", { name: "Discard" }));
    // Someone saves the Organization's 30 as the Team's own, unlocked.
    server.use(
      handlers.teamRotationDefaults(nothingSet({ own: { rotationThresholdDays: 30 }, version: 1 })),
    );
    await lastQueryClient?.refetchQueries({
      queryKey: teamRotationDefaultsQuery("contoso", payments.id).queryKey,
    });
    await waitFor(() => {
      expect(threshold).toHaveValue("30");
    });
    await userEvent.click(lockOf());
    await userEvent.click(lockOf());
    // Found again, so a form that has gone can't pass.
    expect(within(theForm()).getByRole("textbox", { name: "Rotation" })).toHaveValue("30");
    expect(lockOf()).not.toBeChecked();
    expect(bar()).toBeNull();
  });

  it("forgets what a Lock filled in when a reload brings a new version, so the value saved since stays (#430)", async () => {
    const panel = await openDefaults(payments, nothingSet());
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    const lockOf = () => within(form).getByRole("checkbox", { name: /^Lock the rotation/ });
    // The blank threshold, Locked, is filled with the Organization's 30.
    await userEvent.click(lockOf());
    expect(threshold).toHaveValue("30");
    expect(bar()).toHaveTextContent("2 unsaved changes");
    // Meanwhile, someone saves 30 as the Team's own, unlocked, and a reload
    // brings their version.
    server.use(
      handlers.teamRotationDefaults(nothingSet({ own: { rotationThresholdDays: 30 }, version: 1 })),
    );
    await lastQueryClient?.refetchQueries({
      queryKey: teamRotationDefaultsQuery("contoso", payments.id).queryKey,
    });
    await waitFor(() => {
      expect(bar()).toHaveTextContent("1 unsaved change");
    });
    // Unticked, the Lock leaves their 30, with nothing unsaved.
    await userEvent.click(lockOf());
    expect(within(theForm()).getByRole("textbox", { name: "Rotation" })).toHaveValue("30");
    expect(bar()).toBeNull();
  });

  it("chooses and Locks the Team's default Key Vault, counting the bindings a Lock leaves elsewhere", async () => {
    const sent: Record<string, unknown>[] = [];
    const production = {
      id: "f0f0f0f0-0000-4000-8000-000000000001",
      name: "Payments production",
      vaultUri: "https://kv-payments-prod.vault.azure.net/",
      allTeams: true,
    };
    const staging = {
      id: "f0f0f0f0-0000-4000-8000-000000000002",
      name: "Payments staging",
      vaultUri: "https://kv-payments-stg.vault.azure.net/",
      allTeams: false,
    };
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.teamKeyVaults([production, staging], false),
      handlers.teamRotationOverrides(
        [],
        [
          { registeredVaultId: staging.id, vaultUri: staging.vaultUri, bindings: 3 },
          { registeredVaultId: production.id, vaultUri: production.vaultUri, bindings: 2 },
        ],
      ),
      handlers.setTeamRotationDefaults(
        (body) => nothingSet({ own: body.own, version: 1 }),
        (b) => sent.push(b as Record<string, unknown>),
      ),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const picker = await within(form).findByRole("radiogroup", {
      name: "Key Vault for new Rotation bindings",
    });
    expect(within(picker).getByRole("radio", { name: /No default/ })).toBeChecked();
    // Only Registered vaults, so no vault URI to enter.
    expect(within(picker).queryByRole("radio", { name: /Another vault/ })).toBeNull();
    expect(form).toHaveTextContent(
      "only allows Registered vaults, so there’s no vault URI to enter.",
    );

    // A Lock needs a vault: Save goes to the list of them.
    await userEvent.click(within(form).getByRole("checkbox", { name: "Lock the Key Vault" }));
    expect(form).toHaveTextContent("Choose a Key Vault to Lock it");
    await userEvent.click(saveButton());
    const alert = within(bar() ?? form).getByRole("alert");
    expect(
      within(alert).getByRole("link", { name: "Key Vault for new Rotation bindings" }),
    ).toBeVisible();
    expect(picker).toHaveFocus();
    expect(sent).toEqual([]);

    await userEvent.click(within(picker).getByRole("radio", { name: /Payments production/ }));
    expect(
      await within(form).findByText("3 Rotation bindings write to another vault."),
    ).toBeInTheDocument();
    expect(form).toHaveTextContent("Moving one will need Payments production.");
    expect(picker).toHaveAccessibleName("Key Vault for new Rotation bindings not saved");
    await saveAll("2 changes");
    expect(sent[0]).toMatchObject({
      vault: { registeredVaultId: production.id },
      vaultLocked: true,
    });
  });

  it("shows the API's refusal of a default Key Vault under it", async () => {
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.setTeamRotationDefaultsFails(403, {
        code: "vault_not_available",
        message: "Payments can’t bind to this vault. Ask an Organization admin.",
      }),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const picker = within(form).getByRole("radiogroup", {
      name: "Key Vault for new Rotation bindings",
    });
    await userEvent.click(within(picker).getByRole("radio", { name: /Another vault/ }));
    const uri = within(form).getByLabelText("Vault URI");
    await userEvent.type(uri, "https://kv-contoso-x.vault.azure.net/");
    // Choosing another vault and typing its URI is one change, of one setting.
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(saveButton());
    expect(await within(form).findByText(/can’t bind to this vault/)).toBeInTheDocument();
    expect(uri).toHaveAttribute("aria-invalid", "true");
    // The bar links to it, and doesn't say it twice.
    const alert = within(bar() ?? form).getByRole("alert");
    expect(alert).toHaveTextContent("1 setting needs fixing before this can save.Vault URI");
    expect(within(alert).getByRole("link", { name: "Vault URI" })).toBeVisible();
    expect(uri).toHaveFocus();
    expect(bar()).toHaveTextContent("1 unsaved change");
  });

  it("shows a Team member the Team's Locked default Key Vault", async () => {
    const panel = await openDefaults(
      { ...payments, myRole: "member", canManage: false },
      nothingSet({
        canManage: false,
        vault: {
          registeredVault: {
            id: "f0f0f0f0-0000-4000-8000-000000000001",
            name: "Payments production",
          },
          vaultUri: "https://kv-payments-prod.vault.azure.net/",
        },
        vaultLocked: true,
      }),
    );
    const terms = await within(panel).findAllByRole("term");
    const vault = terms.find((dt) => dt.textContent === "Key Vault for new bindings");
    expect(vault?.nextElementSibling).toHaveTextContent("Payments productionLocked by this Team");
  });

  it("says why a save was refused, against the value", async () => {
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.setTeamRotationDefaultsFails(422, {
        code: "invalid_team_defaults",
        message: "Too long.",
        violations: [
          {
            field: "lifetimeDays",
            rule: "lifetime_policy_cap",
            message:
              'The app management policy of Entra tenant "Contoso" limits client secrets to 180 days (passwordLifetime), so a Lifetime of 365 days would be refused.',
          },
        ],
      }),
    );
    const form = await within(panel).findByRole("form");
    const lifetime = within(form).getByLabelText("Lifetime");
    await retype(lifetime, "365");
    await userEvent.click(saveButton());
    expect(await within(form).findByText(/limits client secrets to 180 days/)).toBeInTheDocument();
    expect(lifetime).toHaveAttribute("aria-invalid", "true");
    // The bar links to the setting, which has focus, and keeps the change.
    const alert = within(bar() ?? form).getByRole("alert");
    expect(alert).toHaveTextContent("1 setting needs fixing before this can save.");
    await waitFor(() => {
      expect(lifetime).toHaveFocus();
    });
    within(form).getByRole("textbox", { name: "Rotation" }).focus();
    await userEvent.click(within(alert).getByRole("link", { name: "Lifetime" }));
    expect(lifetime).toHaveFocus();
    expect(lifetime).toHaveValue("365");
  });

  it("saves several settings with one Save, as one request, and Discard puts them back, sending nothing", async () => {
    const sent: unknown[] = [];
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      handlers.setTeamRotationDefaults(
        (body) => nothingSet({ own: body.own, locked: body.locked ?? noLocks(), version: 1 }),
        (b) => sent.push(b),
      ),
    );
    const writes = recordWrites();
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const lifetime = within(form).getByLabelText("Lifetime");
    const deletion = within(form).getByRole("textbox", { name: "Deletion warning email" });
    const lockLifetime = within(form).getByRole("checkbox", { name: "Lock the Lifetime" });

    // Three changes, then Discard: nothing is sent, and every setting is back.
    await retype(lifetime, "365");
    await userEvent.type(deletion, "10");
    await userEvent.click(lockLifetime);
    expect(bar()).toHaveTextContent("3 unsaved changes");
    await userEvent.click(within(bar() ?? form).getByRole("button", { name: "Discard" }));
    expect(bar()).toBeNull();
    expect(lifetime).toHaveValue("");
    expect(deletion).toHaveValue("");
    expect(lockLifetime).not.toBeChecked();
    expect(within(form).getByRole("status")).toHaveTextContent("Discarded 3 changes.");
    expect(writes).toEqual([]);

    // Blank again is no change.
    await userEvent.type(deletion, "5");
    await userEvent.clear(deletion);
    expect(bar()).toBeNull();

    // Three again, then Save: one request, with all three.
    await retype(lifetime, "365");
    await userEvent.type(deletion, "10");
    await userEvent.click(lockLifetime);
    await saveAll("3 changes");
    expect(writes).toEqual([`PUT /api/v1/orgs/contoso/teams/${payments.id}/rotation-defaults`]);
    expect(sent).toEqual([
      {
        own: {
          lifetimeDays: 365,
          rotationThresholdDays: null,
          headsUpOffsetDays: null,
          deletionWarningOffsetDays: 10,
          gracePeriodDays: null,
        },
        locked: { ...noLocks(), lifetimeDays: true },
        vault: null,
        vaultLocked: false,
        version: 0,
      },
    ]);
    expect(lifetime).toHaveValue("365");
    expect(lockLifetime).toBeChecked();
  });

  it("says nothing was saved when the save fails, and keeps every change", async () => {
    const panel = await openDefaults(payments, nothingSet());
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/rotation-defaults", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    await userEvent.type(threshold, "25");
    await userEvent.click(saveButton());
    const alert = await within(form).findByRole("alert");
    expect(alert).toHaveTextContent(
      "Nothing was saved.The Team defaults didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.",
    );
    expect(threshold).toHaveValue("25");
    expect(bar()).toHaveTextContent("1 unsaved change");
  });

  it("says who saved first, keeps what they didn't touch theirs, and shows theirs on Discard mine", async () => {
    const sam = { id: "c0c0c0c0-0000-4000-8000-000000000001", displayName: "Sam Rivera" };
    const theirs = nothingSet({
      own: { rotationThresholdDays: 20, lifetimeDays: 90 },
      version: 4,
      updatedAt: "2026-11-28T10:14:00Z",
      updatedBy: sam,
    });
    const panel = await openDefaults(payments, nothingSet({ version: 3 }));
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    server.use(
      handlers.teamRotationDefaults(theirs),
      handlers.setTeamRotationDefaultsFails(409, {
        code: "version_conflict",
        message:
          "Someone saved this Team's defaults since you opened them, so yours weren't saved. Reload them, check what changed, and save again.",
      }),
    );
    const lifetime = within(form).getByLabelText("Lifetime");
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    await retype(lifetime, "365");
    await userEvent.click(saveButton());

    const alert = await within(form).findByRole("alert");
    await waitFor(() => {
      expect(alert).toHaveTextContent(
        /^Sam Rivera changed the Team defaults at \d{1,2}:\d{2}.*, after you opened them\.Your 1 change wasn’t saved\. Discard yours to see theirs, then change what you still need\.$/,
      );
    });
    // What the person didn't touch is theirs already; what they did, theirs.
    expect(threshold).toHaveValue("20");
    expect(lifetime).toHaveValue("365");
    expect(within(bar() ?? form).queryByRole("button", { name: "Save" })).toBeNull();
    await userEvent.click(
      within(bar() ?? form).getByRole("button", { name: "Discard mine and show theirs" }),
    );
    expect(lifetime).toHaveValue("90");
    expect(bar()).toBeNull();
    expect(form).toHaveTextContent("Last changed by Sam Rivera");
  });

  describe("after someone else saved first", () => {
    const sam = { id: "c0c0c0c0-0000-4000-8000-000000000001", displayName: "Sam Rivera" };

    /**
     * Opens the tab at version 3, then answers as the API does once Sam has
     * saved version 4: a save from any other version is a conflict.
     */
    async function overtaken() {
      const sent: { version: number }[] = [];
      const panel = await openDefaults(payments, nothingSet({ version: 3 }));
      const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
      server.use(
        handlers.teamRotationDefaults(
          nothingSet({
            own: { rotationThresholdDays: 20, lifetimeDays: 90 },
            version: 4,
            updatedAt: "2026-11-28T10:14:00Z",
            updatedBy: sam,
          }),
        ),
        http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/rotation-defaults", async ({ request }) => {
          const body = (await request.json()) as { version: number };
          sent.push(body);
          return body.version === 4
            ? HttpResponse.json(nothingSet({ version: 5 }))
            : HttpResponse.json(
                { code: "version_conflict", message: "Someone saved this Team's defaults." },
                { status: 409 },
              );
        }),
      );
      await retype(within(form).getByLabelText("Lifetime"), "365");
      await userEvent.click(saveButton());
      await within(form).findByText(/^Sam Rivera changed the Team defaults/);
      return { form, sent };
    }

    it("Save and leave sends from the version the changes started at, so the conflict stays", async () => {
      const { form, sent } = await overtaken();
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      const dialog = screen.getByRole("dialog", { name: "Leave without saving?" });
      await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).toBeNull();
      });
      expect(sent.map((b) => b.version)).toEqual([3, 3]);
      expect(window.location.search).toBe("?tab=defaults");
      expect(within(form).getByRole("alert")).toHaveTextContent(
        /^Sam Rivera changed the Team defaults/,
      );
      expect(within(form).getByLabelText(/^Lifetime/)).toHaveValue("365");
    });

    it("a further change, then Save, is refused again, until Discard mine and show theirs", async () => {
      const { form, sent } = await overtaken();
      const deletion = within(form).getByRole("textbox", { name: "Deletion warning email" });
      await userEvent.type(deletion, "10");
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent.map((b) => b.version)).toEqual([3, 3]);
      });
      expect(await within(form).findByRole("alert")).toHaveTextContent(
        /^Sam Rivera changed the Team defaults/,
      );
      await userEvent.click(
        within(bar() ?? form).getByRole("button", { name: "Discard mine and show theirs" }),
      );
      expect(within(form).getByLabelText(/^Lifetime/)).toHaveValue("90");

      // From theirs, a change saves.
      await userEvent.type(deletion, "10");
      await saveAll("1 change");
      expect(sent.map((b) => b.version)).toEqual([3, 3, 4]);
    });
  });

  it("keeps the form and its changes when a reload of the Team fails", async () => {
    const panel = await openDefaults(payments, nothingSet());
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    await userEvent.type(threshold, "25");
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    await lastQueryClient
      ?.refetchQueries({ queryKey: teamQuery("contoso", payments.id).queryKey, exact: true })
      .catch(() => undefined);
    // The page stays, with why between its header and its tabs.
    const why = await screen.findByText(/couldn’t reach its database/);
    expect(screen.getByRole("heading", { level: 1, name: "Payments" })).toBeInTheDocument();
    expect(
      why.compareDocumentPosition(screen.getByRole("tablist", { name: "Team" })) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(theForm()).toBe(form);
    expect(threshold).toHaveValue("25");
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toBeInTheDocument();
  });

  it("says the Organization's failed reload, then the Team's, under the header, once each", async () => {
    const panel = await openDefaults(payments, nothingSet());
    await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    server.use(
      http.get("*/api/v1/orgs/:orgSlug", () =>
        HttpResponse.json(
          { code: "internal", message: "The Organization didn’t load." },
          { status: 503 },
        ),
      ),
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId", () =>
        HttpResponse.json({ code: "internal", message: "The Team didn’t load." }, { status: 503 }),
      ),
    );
    const client = lastQueryClient;
    if (!client) throw new Error("The app hasn't rendered.");
    await Promise.all(
      [orgQuery("contoso").queryKey, teamQuery("contoso", payments.id).queryKey].map((queryKey) =>
        client.refetchQueries({ queryKey, exact: true }).catch(() => undefined),
      ),
    );
    const org = await screen.findByText("The Organization didn’t load.");
    const team = await screen.findByText("The Team didn’t load.");
    expect(screen.getAllByText(/didn’t load\./)).toHaveLength(2);
    const h1 = screen.getByRole("heading", { level: 1, name: "Payments" });
    const follows = (a: Node, b: Node) =>
      Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(h1, org)).toBe(true);
    expect(follows(org, team)).toBe(true);
    expect(follows(team, screen.getByRole("tablist", { name: "Team" }))).toBe(true);
    expect(theForm()).toBeInTheDocument();
  });

  it("keeps the form and its changes when a reload of the defaults fails", async () => {
    const panel = await openDefaults(payments, nothingSet());
    const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    await userEvent.type(threshold, "25");
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/rotation-defaults", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    await lastQueryClient
      ?.refetchQueries({ queryKey: teamRotationDefaultsQuery("contoso", payments.id).queryKey })
      .catch(() => undefined);
    expect(await within(panel).findByText(/couldn’t reach its database/)).toBeInTheDocument();
    expect(theForm()).toBe(form);
    expect(threshold).toHaveValue("25");
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toBeInTheDocument();
  });

  describe("on leaving with changes unsaved", () => {
    const dialog = () => screen.getByRole("dialog", { name: "Leave without saving?" });
    const button = (name: string) => within(dialog()).getByRole("button", { name });

    /** Opens the tab, as an owner of Payments, with the rotation threshold changed to 25. */
    async function changed() {
      const panel = await openDefaults(payments, nothingSet());
      const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
      const threshold = within(form).getByRole("textbox", { name: "Rotation" });
      await userEvent.type(threshold, "25");
      return { panel, threshold };
    }

    it("asks on another tab of the page: Keep editing stays on Defaults, Discard changes opens the tab", async () => {
      const { panel, threshold } = await changed();
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      expect(dialog()).toHaveAccessibleDescription(
        "You have 1 unsaved change on the Payments Team’s Defaults tab. If you leave, they’re discarded.",
      );
      expect(button("Keep editing")).toHaveFocus();
      // Defaults stays open under the question, with the changes.
      expect(panel).toBeVisible();
      expect(panel).toHaveAttribute("data-state", "active");
      await userEvent.click(button("Keep editing"));
      await waitFor(() => {
        expect(screen.getByRole("tab", { name: "Defaults" })).toHaveAttribute(
          "aria-selected",
          "true",
        );
      });
      expect(panel).toBeVisible();
      expect(window.location.search).toBe("?tab=defaults");
      expect(threshold).toHaveValue("25");
      expect(bar()).toHaveTextContent("1 unsaved change");

      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      await userEvent.click(button("Discard changes"));
      await waitFor(() => {
        expect(screen.getByRole("tab", { name: /^Members/ })).toHaveAttribute(
          "aria-selected",
          "true",
        );
      });
      expect(window.location.search).toBe("");
      expect(panel).not.toBeVisible();
      // Back on Defaults, what's saved, and nothing asks.
      await userEvent.click(screen.getByRole("tab", { name: "Defaults" }));
      expect(threshold).toHaveValue("");
      expect(bar()).toBeNull();
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      expect(screen.queryByRole("dialog")).toBeNull();
    });

    it("asks on a link, and Save and leave saves, then goes", async () => {
      const sent: unknown[] = [];
      server.use(
        handlers.setTeamRotationDefaults(
          (body) => nothingSet({ own: body.own, version: 1 }),
          (b) => sent.push(b),
        ),
        handlers.teams({ teams: [] }),
        handlers.emptySummary(),
      );
      await changed();
      await userEvent.click(
        within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Overview",
        }),
      );
      await userEvent.click(button("Save and leave"));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(sent).toMatchObject([{ own: { rotationThresholdDays: 25 }, version: 0 }]);
    });

    it("gives focus back to the setting the API refused, as a link waiting on the save asks, on Keep editing", async () => {
      let release = () => {};
      const held = new Promise<void>((resolve) => {
        release = resolve;
      });
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/rotation-defaults", async () => {
          await held;
          return HttpResponse.json(
            {
              code: "invalid_team_defaults",
              message: "Too long.",
              violations: [
                {
                  field: "lifetimeDays",
                  rule: "lifetime_policy_cap",
                  message:
                    'The app management policy of Entra tenant "Contoso" limits client secrets to 180 days (passwordLifetime), so a Lifetime of 365 days would be refused.',
                },
              ],
            },
            { status: 422 },
          );
        }),
        handlers.teams({ teams: [] }),
        handlers.emptySummary(),
      );
      const panel = await openDefaults(payments, nothingSet());
      const form = await within(panel).findByRole("form", { name: "Team defaults of Payments" });
      const lifetime = within(form).getByLabelText("Lifetime");
      await retype(lifetime, "365");
      await userEvent.click(saveButton());
      // A link while it saves waits for it; the API refuses the Lifetime,
      // which takes focus, and then the question asks.
      await userEvent.click(
        within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Overview",
        }),
      );
      release();
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(button("Keep editing"));
      await waitFor(() => {
        expect(lifetime).toHaveFocus();
      });
      expect(lifetime).toHaveAttribute("aria-invalid", "true");
    });

    it("stays, with focus back on the setting, when Save and leave can't save", async () => {
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/rotation-defaults", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
            { status: 503 },
          ),
        ),
        handlers.teams({ teams: [] }),
        handlers.emptySummary(),
      );
      const { threshold } = await changed();
      await userEvent.click(
        within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Overview",
        }),
      );
      await userEvent.click(button("Save and leave"));
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).toBeNull();
      });
      expect(within(bar() ?? document.body).getByRole("alert")).toHaveTextContent(
        "couldn’t reach its database",
      );
      // Focus is back on the setting, by the bar that says why, not lost.
      await waitFor(() => {
        expect(threshold).toHaveFocus();
      });
    });

    it("asks on Back to the tab before, and Keep editing stays where the person was", async () => {
      await openDefaults(payments, nothingSet());
      // From Members, so Back has a tab to go back to.
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      await userEvent.click(screen.getByRole("tab", { name: "Defaults" }));
      const threshold = await within(theForm()).findByRole("textbox", { name: "Rotation" });
      await userEvent.type(threshold, "25");
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(button("Keep editing"));
      await waitFor(() => {
        expect(window.location.search).toBe("?tab=defaults");
      });
      expect(screen.getByRole("tab", { name: "Defaults" })).toHaveAttribute(
        "aria-selected",
        "true",
      );
      expect(threshold).toHaveValue("25");

      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(button("Discard changes"));
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(screen.getByRole("tab", { name: /^Members/ })).toHaveAttribute(
        "aria-selected",
        "true",
      );
    });

    it("asks before Sign out ends the session", async () => {
      const signedOut: Request[] = [];
      server.use(
        handlers.signOut((request) => {
          signedOut.push(request);
        }),
        handlers.getMeta(),
      );
      await changed();
      await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
      await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
      await userEvent.click(button("Keep editing"));
      expect(signedOut).toEqual([]);
      expect(bar()).toHaveTextContent("1 unsaved change");

      await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
      await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
      await userEvent.click(button("Discard changes"));
      expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
      expect(signedOut).toHaveLength(1);
    });
  });

  it("shows a Team member what's in force and where each value comes from", async () => {
    const panel = await openDefaults(
      { ...payments, myRole: "member", canManage: false },
      nothingSet({
        own: { lifetimeDays: 365 },
        canManage: false,
        effective: {
          ...organizationSources(),
          lifetimeDays: { days: 365, source: "team", lockedBy: null },
          headsUpOffsetDays: { days: 60, source: "organization", lockedBy: "organization" },
        },
      }),
    );
    const terms = await within(panel).findAllByRole("term");
    expect(within(panel).queryByRole("form")).toBeNull();
    const rows = Object.fromEntries(
      terms.map((dt) => [dt.textContent, dt.nextElementSibling?.textContent]),
    );
    expect(rows).toEqual({
      "Key Vault for new bindings": "None: whoever creates a binding chooses.",
      Lifetime: "365 days· Team default",
      "Heads-up email": "60 days before expiryLocked by the Organization",
      Rotation: "30 days before expiry· Organization default",
      "Deletion warning email": "15 days before expiry· Organization default",
      "Grace period": "0 days after expiry· Organization default",
    });
    // In time order, as the line above it is.
    expect(terms.map((dt) => dt.textContent)).toEqual([
      "Key Vault for new bindings",
      "Lifetime",
      "Heads-up email",
      "Rotation",
      "Deletion warning email",
      "Grace period",
    ]);
    expect(scheduleShapes(panel)).toEqual({
      created: "filled",
      headsUp: "lock",
      rotation: "hollow",
      deletionWarning: "hollow",
      gracePeriod: "hollow",
    });
    expect(panel).toHaveTextContent("Team owners and Organization admins change these.");
  });
});
