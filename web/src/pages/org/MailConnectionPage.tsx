import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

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
import { Button, ErrorAlert, Loading, Time, inputStyles, pageWidth } from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <label className="flex flex-col gap-1 text-sm text-stone-700">
      {label}
      {children}
      {hint !== undefined && <span className="text-xs text-stone-500">{hint}</span>}
    </label>
  );
}

/**
 * The Organization's Mail connection, for its Organization admins: the app
 * registration and shared mailbox Lookout sends notification email through.
 */
export function MailConnectionPage() {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const connection = useQuery(mailConnectionQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <h2 className="text-lg font-semibold text-stone-900">Mail connection</h2>
      <p className="mt-1 text-sm text-stone-600">
        Lookout sends notification email, such as Invitations, as a shared mailbox, through an app
        registration that has <code>Mail.Send</code> for that mailbox only. Keep it separate from
        every Entra connection. The setup guide is <code>docs/setup/mail-connection.md</code>.
      </p>
      {connection.isPending && <Loading />}
      <ErrorAlert error={connection.error} />
      {connection.data && (
        <ClientSecretUnreadableAlert
          unreadable={connection.data.clientSecretUnreadable}
          label="the Mail connection"
        />
      )}
      {connection.isSuccess && (
        // Remount when the saved connection changes, so the form starts from it.
        <ConnectionForm key={connection.data?.updatedAt ?? "new"} current={connection.data} />
      )}
      {connection.data && (
        <div className="mt-8 max-w-xl text-sm">
          <h2 className="text-lg font-semibold text-stone-900">Client secret rotation</h2>
          <p className="mt-1 text-stone-600">
            Lookout rotates the Mail connection’s client secret through the Entra connection of the
            same Entra tenant, when that connection may write to the mail app registration.
            Otherwise it emails Organization admins Expiry warnings before it expires.
          </p>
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
        </div>
      )}
      {connection.data && <TestEmail />}
    </main>
  );
}

function ConnectionForm({ current }: { current: MailConnection | null }) {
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
      className="mt-6 grid max-w-xl gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <Field label="Tenant ID" hint="The Entra tenant of the mail app registration.">
        <input
          required
          value={tenantId}
          onChange={(e) => {
            setTenantId(e.target.value);
          }}
          placeholder="00000000-0000-0000-0000-000000000000"
          className={`${inputStyles} font-mono`}
        />
      </Field>
      <Field label="Client ID" hint="The application (client) ID of the mail app registration.">
        <input
          required
          value={clientId}
          onChange={(e) => {
            setClientId(e.target.value);
          }}
          placeholder="00000000-0000-0000-0000-000000000000"
          className={`${inputStyles} font-mono`}
        />
      </Field>
      <Field label="Sender mailbox" hint="The shared mailbox Lookout sends as.">
        <input
          type="email"
          required
          value={senderMailbox}
          onChange={(e) => {
            setSenderMailbox(e.target.value);
          }}
          placeholder="lookout@contoso.example"
          className={inputStyles}
        />
      </Field>
      <Field
        label="Client secret"
        hint={
          current ? (
            <>
              Set <Time at={current.clientSecretSetAt} />. Lookout never shows it again; leave this
              empty to keep it, or enter a new one to replace it.
            </>
          ) : (
            "Lookout encrypts it and never shows it again."
          )
        }
      >
        <input
          type="password"
          autoComplete="new-password"
          required={!current}
          value={clientSecret}
          onChange={(e) => {
            setClientSecret(e.target.value);
          }}
          className={`${inputStyles} font-mono`}
        />
      </Field>
      <div className="flex items-center gap-3">
        <Button type="submit" variant="primary" disabled={save.isPending}>
          {current ? "Save changes" : "Set up Mail connection"}
        </Button>
        {save.isSuccess && (
          <span role="status" className="text-sm text-green-700">
            Saved.
          </span>
        )}
      </div>
      {current && (
        <p className="text-xs text-stone-500">
          Last changed <Time at={current.updatedAt} /> by {current.updatedBy.displayName}.
        </p>
      )}
      <ErrorAlert error={save.error} />
    </form>
  );
}

function TestEmail() {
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
    <section className="mt-10">
      <h2 className="text-lg font-semibold text-stone-900">Send a test email</h2>
      <p className="mt-1 text-sm text-stone-600">
        Sends an email through the Mail connection now, so you can check that it works.
      </p>
      <form
        className="mt-3 flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          send.mutate();
        }}
      >
        <Field label="Send to">
          <input
            type="email"
            required
            value={address}
            onChange={(e) => {
              setTo(e.target.value);
            }}
            className={`${inputStyles} w-80`}
          />
        </Field>
        <Button type="submit" disabled={send.isPending}>
          {send.isPending ? "Sending…" : "Send test email"}
        </Button>
      </form>
      <ErrorAlert error={send.error} />
      {send.data && <TestResult delivery={send.data} />}
    </section>
  );
}

function TestResult({ delivery }: { delivery: NotificationDelivery }) {
  if (delivery.status === "sent") {
    return (
      <p
        role="status"
        className="mt-4 rounded-md border border-green-200 bg-green-50 px-4 py-3 text-sm text-green-800"
      >
        Sent to {delivery.recipient}. Check that it arrived.
      </p>
    );
  }
  return (
    <p
      role="alert"
      className="mt-4 rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800"
    >
      The test email to {delivery.recipient} failed: {delivery.lastError ?? "no reason given"}
    </p>
  );
}
