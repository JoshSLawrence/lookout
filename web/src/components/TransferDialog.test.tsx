import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import {
  setCsrfToken,
  type AppRegistration,
  type TransferPreview,
  type TransferRequest,
} from "../api/client";
import { contoso, handlers, manyTeams } from "../test/handlers";
import { trackQueryClient } from "../test/queryClients";
import { server } from "../test/server";
import { AcceptTransferDialog, TransferDialog } from "./Claims";
import { ToastProvider } from "./ui";

/** One of the fixture Teams, by its place, named and owned. */
function ownedTeam(i: number, name: string) {
  const t = manyTeams(2)[i];
  if (!t) throw new Error(`no Team ${String(i)}`);
  return { ...t, name, myRole: "owner" as const, canManage: true };
}
const payments = ownedTeam(0, "Payments");
const operations = ownedTeam(1, "Operations");

const app = {
  id: "a1a1a1a1-0000-4000-8000-000000000001",
  displayName: "payments-api-prod",
  teamId: payments.id,
  teamName: payments.name,
} as AppRegistration;

const previewPath = "*/api/v1/orgs/contoso/app-registrations/:id/transfer-preview";
const transferPath = "*/api/v1/orgs/contoso/app-registrations/:id/transfer";

function preview(over: Partial<TransferPreview> = {}): TransferPreview {
  return {
    fromTeam: { id: payments.id, name: "Payments" },
    toTeam: { id: operations.id, name: "Operations" },
    immediate: true,
    settingsShown: true,
    fingerprint: "fp1",
    exemptions: 1,
    blocked: [],
    bindings: [
      {
        id: "b1b1b1b1-0000-4000-8000-000000000001",
        registeredVault: {
          id: "v1v1v1v1-0000-4000-8000-000000000001",
          name: "Payments production",
        },
        vaultUri: "https://contoso-payments.vault.azure.net/",
        keyVaultSecretName: "payments-api-client-secret",
        state: "failing",
        vaultShared: false,
        changes: [
          {
            value: "heads_up_offset",
            from: { days: 14, source: "binding", lockedBy: null },
            to: { days: 21, source: "team", lockedBy: "team" },
            ownValueCleared: true,
          },
        ],
      },
    ],
    ...over,
  };
}

function renderDialog() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  setCsrfToken("csrf");
  return render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <TransferDialog orgSlug="contoso" app={app} open onOpenChange={() => undefined} />
      </ToastProvider>
    </QueryClientProvider>,
  );
}

async function chooseOperations() {
  await userEvent.type(screen.getByRole("combobox", { name: "Team" }), "oper");
  await userEvent.click(await screen.findByRole("option", { name: "Operations" }));
}

describe("TransferDialog", () => {
  it("offers the other Teams, lists what changes, and transfers with the preview's fingerprint", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [payments, operations] }),
      http.get(previewPath, () => HttpResponse.json(preview())),
      http.post(transferPath, async ({ request }) => {
        sent.push(await request.json());
        return HttpResponse.json({
          outcome: "transferred",
          appRegistration: { appRegistration: app },
          bindings: 1,
        });
      }),
    );
    renderDialog();
    const dialog = screen.getByRole("dialog", { name: /Transfer the app registration/ });
    const transfer = within(dialog).getByRole("button", { name: "Transfer" });
    expect(transfer).toBeDisabled();

    await userEvent.type(screen.getByRole("combobox", { name: "Team" }), "pay");
    expect(screen.queryByRole("option", { name: "Payments" })).not.toBeInTheDocument();
    await userEvent.clear(screen.getByRole("combobox", { name: "Team" }));
    await chooseOperations();

    expect(
      await within(dialog).findByText(
        /Transfer it from the Payments Team to the Operations Team\?/,
      ),
    ).toHaveTextContent(
      "Its 1 Rotation binding, 1 exemption and its Notes go with it, and the Operations Team gets its email from now on.",
    );
    const table = within(dialog).getByRole("table", { name: "Rotation bindings that move" });
    expect(within(table).getByText("Not shared with Operations")).toBeInTheDocument();
    expect(within(table).getByText("Failing")).toBeInTheDocument();
    expect(within(table).getByRole("term")).toHaveTextContent("Heads-up email");
    const changes = within(table).getByRole("definition");
    expect(changes).toHaveTextContent("21 days before expiry · Locked by Operations");
    expect(changes).toHaveTextContent(
      "was 14 days before expiry · this binding’s own, which is cleared",
    );

    await waitFor(() => {
      expect(transfer).toBeEnabled();
    });
    await userEvent.click(transfer);
    await waitFor(() => {
      expect(sent).toEqual([{ teamId: operations.id, fingerprint: "fp1" }]);
    });
  });

  it("names a binding that stops the transfer, and the fix, and won't transfer", async () => {
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [payments, operations] }),
      http.get(previewPath, () =>
        HttpResponse.json(
          preview({
            blocked: [
              {
                bindingId: "b1b1b1b1-0000-4000-8000-000000000001",
                message: "The rotation threshold must be less than the Lifetime.",
              },
            ],
          }),
        ),
      ),
    );
    renderDialog();
    await chooseOperations();
    const dialog = screen.getByRole("dialog");
    expect(
      await within(dialog).findByText("It can’t go to the Operations Team as it is."),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        /1 Rotation binding wouldn’t be able to rotate under the Operations Team’s defaults/,
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(/must be less than the Lifetime/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Transfer" })).toBeDisabled();
  });

  it("shows the transfer as it is now when it changed meanwhile", async () => {
    let fingerprint = "fp1";
    const sent: unknown[] = [];
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [payments, operations] }),
      http.get(previewPath, () => HttpResponse.json(preview({ fingerprint }))),
      http.post(transferPath, async ({ request }) => {
        sent.push(await request.json());
        fingerprint = "fp2";
        return HttpResponse.json(
          {
            code: "transfer_changed",
            message: "What this transfer does changed since you opened it.",
          },
          { status: 409 },
        );
      }),
    );
    renderDialog();
    await chooseOperations();
    const dialog = screen.getByRole("dialog");
    const transfer = within(dialog).getByRole("button", { name: "Transfer" });
    await waitFor(() => {
      expect(transfer).toBeEnabled();
    });
    await userEvent.click(transfer);
    expect(await within(dialog).findByText(/changed since you opened it/)).toBeInTheDocument();
    await waitFor(() => {
      expect(transfer).toBeEnabled();
    });
    await userEvent.click(transfer);
    await waitFor(() => {
      expect(sent).toEqual([
        { teamId: operations.id, fingerprint: "fp1" },
        { teamId: operations.id, fingerprint: "fp2" },
      ]);
    });
  });

  it("sends a Transfer request, with a note, to a Team the person can't manage, showing none of its settings", async () => {
    const sent: unknown[] = [];
    const sender = preview({
      immediate: false,
      settingsShown: false,
      fingerprint: "fp-sender",
    });
    sender.bindings = sender.bindings.map((b) => ({ ...b, changes: [], vaultShared: null }));
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [payments, { ...operations, myRole: null, canManage: false }] }),
      http.get(previewPath, () => HttpResponse.json(sender)),
      http.post(transferPath, async ({ request }) => {
        sent.push(await request.json());
        return HttpResponse.json({
          outcome: "requested",
          appRegistration: { appRegistration: app },
          bindings: 1,
          transferRequest: { id: "t1" },
        });
      }),
    );
    renderDialog();
    await chooseOperations();
    const dialog = screen.getByRole("dialog", { name: /Transfer the app registration/ });
    expect(
      await within(dialog).findByText(
        /Ask the Operations Team to take it from the Payments Team\?/,
      ),
    ).toHaveTextContent("Its 1 Rotation binding, 1 exemption and its Notes would go with it.");
    const table = within(dialog).getByRole("table", { name: "Rotation bindings that move" });
    expect(within(table).queryByRole("columnheader", { name: /Under Operations/ })).toBeNull();
    expect(within(table).queryByText("Not shared with Operations")).toBeNull();
    expect(
      within(dialog).getByText(/Their settings may change under the Operations Team’s defaults/),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(/You aren’t a Team owner of the Operations Team/),
    ).toBeInTheDocument();
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Note for the Operations Team (optional)" }),
      "Operations runs it now.",
    );
    const send = within(dialog).getByRole("button", { name: "Send request" });
    await waitFor(() => {
      expect(send).toBeEnabled();
    });
    await userEvent.click(send);
    await waitFor(() => {
      expect(sent).toEqual([
        { teamId: operations.id, fingerprint: "fp-sender", note: "Operations runs it now." },
      ]);
    });
    expect(
      await screen.findByText("Asked the Operations Team to take payments-api-prod."),
    ).toBeInTheDocument();
  });
});

describe("AcceptTransferDialog", () => {
  const request: TransferRequest = {
    id: "t1t1t1t1-0000-4000-8000-000000000001",
    appRegistration: {
      id: app.id,
      displayName: app.displayName,
      appId: app.id,
      entraTenantId: app.id,
    },
    fromTeam: { id: payments.id, name: "Payments" },
    toTeam: { id: operations.id, name: "Operations" },
    requestedBy: { id: "s1", displayName: "Sam Rivera" },
    note: "Operations runs it now.",
    status: "pending",
    createdAt: "2026-12-02T10:14:00Z",
    decidedAt: null,
    decidedBy: null,
    reason: null,
    automatic: false,
    canDecide: true,
    canCancel: false,
  };

  it("shows the note and every setting that changes, and accepts with the preview's fingerprint", async () => {
    const sent: unknown[] = [];
    server.use(
      http.get("*/api/v1/orgs/contoso/transfer-requests/:id/preview", () =>
        HttpResponse.json(preview()),
      ),
      http.post("*/api/v1/orgs/contoso/transfer-requests/:id/accept", async ({ request: req }) => {
        sent.push(await req.json());
        return HttpResponse.json({
          outcome: "transferred",
          appRegistration: { appRegistration: app },
          bindings: 1,
        });
      }),
    );
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    trackQueryClient(queryClient);
    setCsrfToken("csrf");
    render(
      <QueryClientProvider client={queryClient}>
        <ToastProvider>
          <AcceptTransferDialog
            orgSlug="contoso"
            request={request}
            open
            onOpenChange={() => undefined}
          />
        </ToastProvider>
      </QueryClientProvider>,
    );
    const dialog = screen.getByRole("dialog", { name: /Accept the app registration/ });
    expect(within(dialog).getByText("Operations runs it now.")).toBeInTheDocument();
    expect(
      await within(dialog).findByText(
        /Its 1 Rotation binding, 1 exemption and its Notes come with it/,
      ),
    ).toHaveTextContent("Take it from the Payments Team for the Operations Team?");
    const table = within(dialog).getByRole("table", { name: "Rotation bindings that move" });
    expect(within(table).getByRole("definition")).toHaveTextContent(
      "21 days before expiry · Locked by Operations",
    );
    const accept = within(dialog).getByRole("button", { name: "Accept" });
    await waitFor(() => {
      expect(accept).toBeEnabled();
    });
    await userEvent.click(accept);
    await waitFor(() => {
      expect(sent).toEqual([{ fingerprint: "fp1" }]);
    });
  });
});
