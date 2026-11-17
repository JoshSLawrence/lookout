import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import {
  createInvitation,
  invitationsQuery,
  resendInvitation,
  revokeInvitation,
} from "../../api/queries";
import {
  Button,
  Cell,
  ConfirmDialog,
  ErrorAlert,
  Loading,
  Notice,
  Table,
  Time,
  inputStyles,
  pageWidth,
} from "../../components/ui";
import { invitationStatusLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** An Organization's Invitations, for its Organization admins. */
export function InvitationsPage() {
  const orgSlug = useOrgSlug();
  const invitations = useQuery(invitationsQuery(orgSlug));
  const queryClient = useQueryClient();
  const [email, setEmail] = useState("");

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "invitations"] });
  const invite = useMutation({
    mutationFn: (address: string) => createInvitation(orgSlug, address),
    onSuccess: async () => {
      setEmail("");
      await refresh();
    },
  });
  const resend = useMutation({
    mutationFn: (id: string) => resendInvitation(orgSlug, id),
    onSuccess: refresh,
  });
  const revoke = useMutation({
    mutationFn: (id: string) => revokeInvitation(orgSlug, id),
    onSuccess: refresh,
  });

  return (
    <main className={`${pageWidth} py-8`}>
      <h1 className="text-title">Invitations</h1>
      <h2 className="mt-6 text-lg font-semibold text-stone-900">Invite someone</h2>
      <form
        className="mt-3 flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          invite.mutate(email);
        }}
      >
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Email address
          <input
            type="email"
            required
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
            placeholder="someone@contoso.example"
            className={`${inputStyles} w-80`}
          />
        </label>
        <Button type="submit" variant="primary" disabled={invite.isPending}>
          Send Invitation
        </Button>
      </form>
      <Notice>
        Lookout emails the Invitation through this Organization’s Mail connection, and the Email
        deliveries tab shows whether it was sent. The person signs in with the Entra account whose
        UPN (user principal name) is this address, then accepts the Invitation from their Account
        page. Invitations expire after 14 days.
      </Notice>
      <ErrorAlert error={invite.error ?? resend.error ?? revoke.error} />

      <h2 className="mt-8 text-lg font-semibold text-stone-900">Sent Invitations</h2>
      {invitations.isPending && <Loading />}
      <ErrorAlert error={invitations.error} />
      {invitations.data?.length === 0 && (
        <p className="mt-2 text-sm text-stone-500">No Invitations yet.</p>
      )}
      {invitations.data && invitations.data.length > 0 && (
        <div className="mt-4">
          <Table head={["Email", "Status", "Invited by", "Expires", ""]}>
            {invitations.data.map((inv) => {
              const open = inv.status === "pending" || inv.status === "expired";
              return (
                <tr key={inv.id}>
                  <Cell className="font-medium">{inv.email}</Cell>
                  <Cell>{invitationStatusLabel[inv.status]}</Cell>
                  <Cell>{inv.invitedBy.displayName}</Cell>
                  <Cell className="whitespace-nowrap text-stone-600">
                    {open ? <Time at={inv.expiresAt} /> : "—"}
                  </Cell>
                  <Cell className="whitespace-nowrap text-right">
                    {open && (
                      <span className="inline-flex gap-2">
                        <Button
                          disabled={resend.isPending}
                          aria-label={`Resend the Invitation to ${inv.email}`}
                          onClick={() => {
                            resend.mutate(inv.id);
                          }}
                        >
                          Resend
                        </Button>
                        <ConfirmDialog
                          label="Revoke"
                          confirmLabel={`Revoke the Invitation to ${inv.email}`}
                          description={`Its link stops working, so ${inv.email} can’t use it to join. You can send a new Invitation later.`}
                          disabled={revoke.isPending}
                          onConfirm={() => {
                            revoke.mutate(inv.id);
                          }}
                        />
                      </span>
                    )}
                  </Cell>
                </tr>
              );
            })}
          </Table>
        </div>
      )}
    </main>
  );
}
