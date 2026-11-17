import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { useState } from "react";

import type { MailConnection, NotificationDelivery } from "../../api/client";
import {
  mailConnectionQuery,
  meQuery,
  sendTestEmail,
  setMailConnection,
  setMailSelfRotation,
} from "../../api/queries";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import { SelfRotationStatus } from "../../components/SelfRotation";
import {
  Button,
  Callout,
  Card,
  ErrorAlert,
  Field,
  Input,
  PageHeader,
  Pill,
  Skeleton,
  Time,
  pageWidth,
} from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's Mail connection, for its Organization admins: the app
 * registration and shared mailbox Lookout sends notification email through.
 * Three cards: the connection, its client secret's rotation, and a test
 * email.
 */
export function MailConnectionPage() {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const connection = useQuery(mailConnectionQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Mail connection"
        description={
          <>
            Lookout sends notification email, such as Invitations, as a shared mailbox, through an
            app registration that has <code>Mail.Send</code> for that mailbox only. Keep it separate
            from every Entra connection. The setup guide is{" "}
            <code>docs/setup/mail-connection.md</code>.
          </>
        }
      />
      {connection.isPending && <CardSkeleton />}
      <ErrorAlert error={connection.error} />
      {connection.data && (
        <ClientSecretUnreadableAlert
          unreadable={connection.data.clientSecretUnreadable}
          label="the Mail connection"
          className="mb-4"
        />
      )}
      <div className="flex max-w-3xl flex-col gap-4">
        {connection.isSuccess && (
          // Remount when the saved connection changes, so the form starts from it.
          <ConnectionCard key={connection.data?.updatedAt ?? "new"} current={connection.data} />
        )}
        {connection.data && (
          <Card
            title="Client secret rotation"
            description="Lookout rotates the Mail connection’s client secret through the Entra connection of the same Entra tenant, when that connection may write to the mail app registration. Otherwise it emails Organization admins Expiry warnings before it expires."
            bodyClassName="pt-1"
          >
            <SelfRotationStatus
              selfRotation={connection.data.selfRotation}
              label="the Mail connection"
              onToggle={async (enabled) => {
                await setMailSelfRotation(orgSlug, enabled);
                await queryClient.invalidateQueries({
                  queryKey: mailConnectionQuery(orgSlug).queryKey,
                });
              }}
            />
          </Card>
        )}
        {connection.data && <TestEmailCard />}
      </div>
    </main>
  );
}

function CardSkeleton() {
  return (
    <div className="max-w-3xl rounded-lg border border-border bg-surface p-[18px] shadow-sm">
      <span className="sr-only">Loading the Mail connection…</span>
      <Skeleton className="h-5 w-1/3" />
      {[0, 1, 2].map((i) => (
        <Skeleton key={i} className="mt-4 h-[34px] w-full" />
      ))}
    </div>
  );
}

function ConnectionCard({ current }: { current: MailConnection | null }) {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const [tenantId, setTenantId] = useState(current?.tenantId ?? "");
  const [clientId, setClientId] = useState(current?.clientId ?? "");
  const [senderMailbox, setSenderMailbox] = useState(current?.senderMailbox ?? "");
  // Write-only: it starts empty and is never filled from the API.
  const [clientSecret, setClientSecret] = useState("");

  const save = useMutation({
    mutationFn: () =>
      setMailConnection(orgSlug, {
        tenantId: tenantId.trim(),
        clientId: clientId.trim(),
        senderMailbox: senderMailbox.trim(),
        ...(clientSecret ? { clientSecret } : {}),
      }),
    onSuccess: (saved) => {
      setClientSecret("");
      queryClient.setQueryData(mailConnectionQuery(orgSlug).queryKey, saved);
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "audit"] });
    },
  });

  return (
    <form
      aria-label="Mail connection"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <Card
        title="Connection"
        pills={
          current ? (
            <Pill tone="success" dot>
              Set up
            </Pill>
          ) : (
            <Pill dot>Not set up</Pill>
          )
        }
        description="The mail app registration, and the shared mailbox it sends as."
        footer={
          <>
            <Button type="submit" variant="primary" loading={save.isPending} loadingLabel="Saving…">
              {current ? "Save changes" : "Set up Mail connection"}
            </Button>
            {save.isSuccess && (
              <span role="status" className="text-sm text-success-soft-fg">
                Saved.
              </span>
            )}
            {current && (
              <p className="text-xs text-fg-3 sm:ml-auto">
                Last changed <Time at={current.updatedAt} /> by {current.updatedBy.displayName}.
              </p>
            )}
          </>
        }
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Tenant ID" help="The Entra tenant of the mail app registration.">
            <Input
              required
              value={tenantId}
              onChange={(e) => {
                setTenantId(e.target.value);
              }}
              placeholder="00000000-0000-0000-0000-000000000000"
              className="font-mono"
            />
          </Field>
          <Field label="Client ID" help="The application (client) ID of the mail app registration.">
            <Input
              required
              value={clientId}
              onChange={(e) => {
                setClientId(e.target.value);
              }}
              placeholder="00000000-0000-0000-0000-000000000000"
              className="font-mono"
            />
          </Field>
          <Field label="Sender mailbox" help="The shared mailbox Lookout sends as.">
            <Input
              type="email"
              required
              value={senderMailbox}
              onChange={(e) => {
                setSenderMailbox(e.target.value);
              }}
              placeholder="lookout@contoso.example"
            />
          </Field>
          <Field
            label="Client secret"
            help={
              current ? (
                <>
                  Set <Time at={current.clientSecretSetAt} />. Lookout never shows it again; leave
                  this empty to keep it, or enter a new one to replace it.
                </>
              ) : (
                "Lookout encrypts it and never shows it again."
              )
            }
          >
            <Input
              type="password"
              autoComplete="new-password"
              required={!current}
              value={clientSecret}
              onChange={(e) => {
                setClientSecret(e.target.value);
              }}
              className="font-mono"
            />
          </Field>
        </div>
        <ErrorAlert error={save.error} />
      </Card>
    </form>
  );
}

function TestEmailCard() {
  const orgSlug = useOrgSlug();
  const me = useQuery(meQuery);
  const queryClient = useQueryClient();
  const [to, setTo] = useState<string | undefined>(undefined);
  const address = to ?? me.data?.account.upn ?? me.data?.account.email ?? "";
  const send = useMutation({
    mutationFn: () => sendTestEmail(orgSlug, address.trim()),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "notification-deliveries"] }),
  });

  return (
    <Card
      title="Send a test email"
      description="Sends an email through the Mail connection now, so you can check that it works."
    >
      <form
        aria-label="Send a test email"
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          send.mutate();
        }}
      >
        <Field label="Send to" className="min-w-0 flex-[1_1_240px] sm:max-w-sm">
          <Input
            type="email"
            required
            value={address}
            onChange={(e) => {
              setTo(e.target.value);
            }}
          />
        </Field>
        <Button type="submit" icon={Send} loading={send.isPending} loadingLabel="Sending…">
          Send test email
        </Button>
      </form>
      <ErrorAlert error={send.error} />
      {send.data && <TestResult delivery={send.data} />}
    </Card>
  );
}

function TestResult({ delivery }: { delivery: NotificationDelivery }) {
  if (delivery.status === "sent") {
    return (
      <Callout tone="success" role="status" className="mt-4">
        <p>Sent to {delivery.recipient}. Check that it arrived.</p>
      </Callout>
    );
  }
  return (
    <Callout tone="danger" className="mt-4">
      <p>
        The test email to {delivery.recipient} failed: {delivery.lastError ?? "no reason given"}
      </p>
    </Callout>
  );
}
