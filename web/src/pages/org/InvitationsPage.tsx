import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { MailPlus, Send } from "lucide-react";
import { useId, useState } from "react";

import type { Invitation } from "../../api/client";
import {
  createInvitation,
  invitationsQuery,
  resendInvitation,
  revokeInvitation,
} from "../../api/queries";
import {
  ActionGroup,
  Button,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  pageWidth,
  type PillTone,
} from "../../components/ui";
import { invitationStatusLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

const statusTones: Record<Invitation["status"], PillTone> = {
  pending: "warning",
  expired: "neutral",
  accepted: "success",
  declined: "neutral",
  revoked: "danger",
};

const head = [
  "Email",
  "Status",
  "Invited by",
  "Expires",
  { label: "Actions", kind: "actions" as const, hidden: true },
];

/** An Organization's Invitations, for its Organization admins. */
export function InvitationsPage() {
  const orgSlug = useOrgSlug();
  const invitations = useQuery(invitationsQuery(orgSlug));
  const queryClient = useQueryClient();
  const [inviting, setInviting] = useState(false);

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "invitations"] });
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
      <PageHeader
        title="Invitations"
        description="Lookout emails the Invitation through this Organization’s Mail connection, and the Email deliveries tab shows whether it was sent. The person signs in with the Entra account whose UPN (user principal name) is this address, then accepts the Invitation from their Account page. Invitations expire after 14 days."
        actions={
          <InviteDialog
            orgSlug={orgSlug}
            open={inviting}
            onOpenChange={setInviting}
            onSent={refresh}
          />
        }
      />
      <ErrorAlert error={resend.error ?? revoke.error} />
      {invitations.isPending && (
        <Table head={head} label="Invitations">
          <SkeletonRows columns={head.length} />
        </Table>
      )}
      <ErrorAlert error={invitations.error} />
      {invitations.data?.length === 0 && (
        <EmptyState icon={MailPlus} title="No Invitations yet">
          Invite someone to let them join this Organization.
        </EmptyState>
      )}
      {invitations.data && invitations.data.length > 0 && (
        <Table head={head} label="Invitations">
          {invitations.data.map((inv) => {
            const open = inv.status === "pending" || inv.status === "expired";
            return (
              <tr key={inv.id}>
                <Cell className="min-w-48 font-medium [overflow-wrap:anywhere]">{inv.email}</Cell>
                <Cell>
                  <Pill tone={statusTones[inv.status]} dot>
                    {invitationStatusLabel[inv.status]}
                  </Pill>
                </Cell>
                <Cell>{inv.invitedBy.displayName}</Cell>
                <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
                  {open ? <Time at={inv.expiresAt} /> : "—"}
                </Cell>
                <Cell actions>
                  {open && (
                    <ActionGroup>
                      <Button
                        size="sm"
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
                        size="sm"
                        confirmLabel={`Revoke the Invitation to ${inv.email}`}
                        description={`Its link stops working, so ${inv.email} can’t use it to join. You can send a new Invitation later.`}
                        disabled={revoke.isPending}
                        onConfirm={() => {
                          revoke.mutate(inv.id);
                        }}
                      />
                    </ActionGroup>
                  )}
                </Cell>
              </tr>
            );
          })}
        </Table>
      )}
    </main>
  );
}

/** Invite opens it: the address to invite, and Send Invitation. */
function InviteDialog({
  orgSlug,
  open,
  onOpenChange,
  onSent,
}: {
  orgSlug: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSent: () => Promise<void>;
}) {
  const formId = useId();
  const [email, setEmail] = useState("");
  const invite = useMutation({
    mutationFn: (address: string) => createInvitation(orgSlug, address),
    onSuccess: async () => {
      setEmail("");
      onOpenChange(false);
      await onSent();
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) invite.reset();
        onOpenChange(next);
      }}
      trigger={
        <Button variant="primary" icon={MailPlus}>
          Invite
        </Button>
      }
      title="Invite someone"
      description="Lookout emails them an Invitation to this Organization. It expires after 14 days."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            icon={Send}
            loading={invite.isPending}
            loadingLabel="Sending…"
          >
            Send Invitation
          </Button>
        </>
      }
    >
      <form
        id={formId}
        aria-label="Invite someone"
        onSubmit={(e) => {
          e.preventDefault();
          invite.mutate(email);
        }}
      >
        <Field
          label="Email address"
          help="Their UPN (user principal name): the address they sign in to Entra with."
        >
          <Input
            type="email"
            required
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
            placeholder="someone@contoso.example"
          />
        </Field>
        <ErrorAlert error={invite.error} />
      </form>
    </Dialog>
  );
}
