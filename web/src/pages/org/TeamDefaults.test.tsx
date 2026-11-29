import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
import { renderApp } from "../../test/render";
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
  renderApp(`/o/${organization.slug}/teams/${team.id}?tab=defaults`);
  return screen.findByRole("tabpanel", { name: "Defaults" });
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
    const threshold = within(form).getByLabelText("Rotation threshold (days)");
    expect(threshold).toHaveValue("");
    expect(threshold).toHaveAttribute("placeholder", "Organization default: 30");
    expect(within(form).getByLabelText("Lifetime")).toHaveDisplayValue(
      "Organization default (180 days)",
    );
    const save = within(form).getByRole("button", { name: "Save Team defaults" });
    expect(save).toBeDisabled();

    await userEvent.type(threshold, "45");
    // With the Organization's heads-up offset of 40, that breaks a rule.
    expect(form).toHaveTextContent(
      /heads-up offset \(40 days\) must be more than the rotation threshold \(45 days\)/,
    );
    expect(save).toBeDisabled();
    await userEvent.clear(threshold);
    await userEvent.type(threshold, "21");
    expect(form).toHaveTextContent("Not saved yet.");
    await userEvent.click(save);
    expect(await within(form).findByRole("status")).toHaveTextContent("Saved.");
    expect(sent).toEqual([
      {
        own: {
          lifetimeDays: null,
          rotationThresholdDays: 21,
          headsUpOffsetDays: null,
          deletionWarningOffsetDays: null,
        },
        locked: noLocks(),
        vault: null,
        vaultLocked: false,
        version: 0,
      },
    ]);
    expect(threshold).toHaveValue("21");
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
    const headsUp = within(form).getByLabelText("Heads-up offset (days)");
    expect(headsUp).toBeDisabled();
    expect(headsUp).toHaveValue("60");
    expect(form).toHaveTextContent("Locked by the Organization defaults. Every Team uses 60 days.");
    expect(within(form).getByLabelText("Rotation threshold (days)")).toHaveValue("21");
    expect(form).toHaveTextContent("Last changed by Alex Kim");

    await userEvent.selectOptions(within(form).getByLabelText("Lifetime"), "365");
    await userEvent.click(within(form).getByRole("button", { name: "Save Team defaults" }));
    await within(form).findByRole("status");
    expect(sent[0]?.own).toEqual({
      lifetimeDays: 365,
      rotationThresholdDays: 21,
      headsUpOffsetDays: null,
      deletionWarningOffsetDays: null,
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
          field: "rotationThresholdDays",
          days: 20,
        },
        {
          kind: "rotation_binding",
          id: "e0e0e0e0-0000-4000-8000-000000000002",
          appRegistrationId: "e1e1e1e1-0000-4000-8000-000000000002",
          appRegistration: "ledger-export",
          keyVaultSecretName: "ledger-export-secret",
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
    expect(within(form).queryByRole("checkbox", { name: "Lock the heads-up offset" })).toBeNull();
    expect(within(form).getByRole("checkbox", { name: "Lock the Lifetime" })).not.toBeChecked();

    // Locking a blank value Locks the one in force.
    const threshold = within(form).getByLabelText("Rotation threshold (days)");
    await userEvent.click(
      within(form).getByRole("checkbox", { name: "Lock the rotation threshold" }),
    );
    expect(threshold).toHaveValue("30");
    const clears = await within(form).findByRole("list", { name: "Overrides the Lock clears" });
    expect(
      within(clears)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "rotation threshold 20 days on the Rotation binding billing-api-client-secret of billing-api",
    ]);
    expect(form).toHaveTextContent("Locking clears 1 override:");
    expect(form).toHaveTextContent(
      "Every Rotation binding of Payments then uses the Locked value.",
    );

    // A Lock needs a value to hold.
    await userEvent.clear(threshold);
    expect(form).toHaveTextContent(/set the rotation threshold to Lock it/);
    const save = within(form).getByRole("button", { name: "Save Team defaults" });
    expect(save).toBeDisabled();
    await userEvent.type(threshold, "21");
    await userEvent.click(save);
    expect(await within(form).findByRole("status")).toHaveTextContent("Saved.");
    expect(sent).toEqual([
      {
        own: {
          lifetimeDays: 365,
          rotationThresholdDays: 21,
          headsUpOffsetDays: null,
          deletionWarningOffsetDays: null,
        },
        locked: { ...noLocks(), rotationThresholdDays: true },
        vault: null,
        vaultLocked: false,
        version: 0,
      },
    ]);
    // Saved, the Lock clears nothing more.
    expect(
      within(form).getByRole("checkbox", { name: "Lock the rotation threshold" }),
    ).toBeChecked();
    expect(within(form).queryByRole("list", { name: "Overrides the Lock clears" })).toBeNull();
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

    // A Lock needs a vault.
    await userEvent.click(within(form).getByRole("checkbox", { name: "Lock the Key Vault" }));
    expect(form).toHaveTextContent("Choose a Key Vault to Lock it");
    expect(within(form).getByRole("button", { name: "Save Team defaults" })).toBeDisabled();

    await userEvent.click(within(picker).getByRole("radio", { name: /Payments production/ }));
    expect(
      await within(form).findByText("3 Rotation bindings write to another vault."),
    ).toBeInTheDocument();
    expect(form).toHaveTextContent("Moving one will need Payments production.");
    await userEvent.click(within(form).getByRole("button", { name: "Save Team defaults" }));
    await within(form).findByRole("status");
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
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://kv-contoso-x.vault.azure.net/",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Save Team defaults" }));
    expect(await within(form).findByText(/can’t bind to this vault/)).toBeInTheDocument();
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
    await userEvent.selectOptions(within(form).getByLabelText("Lifetime"), "365");
    await userEvent.click(within(form).getByRole("button", { name: "Save Team defaults" }));
    expect(await within(form).findByText(/limits client secrets to 180 days/)).toBeInTheDocument();
    expect(within(form).getByLabelText("Lifetime")).toHaveAttribute("aria-invalid", "true");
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
      "Rotation threshold": "30 days· Organization default",
      "Heads-up offset": "60 daysLocked by the Organization",
      "Deletion-warning offset": "15 days· Organization default",
    });
    expect(panel).toHaveTextContent("Team owners and Organization admins change these.");
  });
});
