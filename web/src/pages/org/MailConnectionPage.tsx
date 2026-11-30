import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

import { ApiError, type MailConnection, type NotificationDelivery } from "../../api/client";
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
  Pill,
  SettingsForm,
  Skeleton,
  Time,
  useSettingsForm,
} from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's Mail connection, for its Organization admins: the app
 * registration and shared mailbox Lookout sends notification email through,
 * the Email page's first tab. Three cards: the connection, its client
 * secret's rotation, and a test email.
 */
export function MailConnectionPage() {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const connection = useQuery(mailConnectionQuery(orgSlug));

  return (
    <>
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
        {/* A reload that fails keeps what had loaded, and the form with it. */}
        {connection.data !== undefined && (
          <ConnectionCard current={connection.data}>
            {(unsaved) =>
              connection.data && (
                <>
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
                  <TestEmailCard unsaved={unsaved} />
                </>
              )
            }
          </ConnectionCard>
        )}
      </div>
    </>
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

/** The Mail connection's settings, as they're shown: what's saved, with the changes laid over it. */
type Values = {
  tenantId: string;
  clientId: string;
  senderMailbox: string;
  /** Write-only: what's saved is always empty, as it's never read back. */
  clientSecret: string;
};

const KEYS = ["tenantId", "clientId", "senderMailbox", "clientSecret"] as const;

function valuesOf(current: MailConnection | null): Values {
  return {
    tenantId: current?.tenantId ?? "",
    clientId: current?.clientId ?? "",
    senderMailbox: current?.senderMailbox ?? "",
    clientSecret: "",
  };
}

/** Whether two values typed as text are the same once trimmed, as they're sent. */
function sameTrimmed(a: string, b: string): boolean {
  return a.trim() === b.trim();
}

/** The setting each of the API's codes is about, which shows its message under itself. */
const refusedSetting: Record<string, keyof Values> = {
  client_secret_required: "clientSecret",
  invalid_client_secret: "clientSecret",
  invalid_sender_mailbox: "senderMailbox",
  app_registration_claimed: "clientId",
  client_id_in_use: "clientId",
};

/** Why each setting can't be saved as it is, by its key. */
function check(values: Values, isNew: boolean): Partial<Record<keyof Values, string>> {
  const errors: Partial<Record<keyof Values, string>> = {};
  if (values.tenantId.trim() === "") {
    errors.tenantId = "Enter the tenant ID of the mail app registration’s Entra tenant.";
  }
  if (values.clientId.trim() === "") {
    errors.clientId = "Enter the application (client) ID of the mail app registration.";
  }
  if (values.senderMailbox.trim() === "") {
    errors.senderMailbox = "Enter the shared mailbox’s address, such as lookout@contoso.example.";
  }
  if (isNew && values.clientSecret.trim() === "") {
    errors.clientSecret =
      "Enter a client secret of the app registration: a new Mail connection needs one.";
  }
  return errors;
}

/** The part's name, in the bar's "The Mail connection didn’t save: …". */
const PART = "Mail connection";

/**
 * The connection's settings: one form, with one save bar. The first setup
 * is the same form, empty, and its bar comes with the first change.
 */
function ConnectionCard({
  current,
  children,
}: {
  current: MailConnection | null;
  /** What follows the form, told whether it has unsaved changes. */
  children: (unsaved: boolean) => ReactNode;
}) {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const isNew = current === null;

  const form = useSettingsForm<Values>({
    saved: valuesOf(current),
    parts: [
      {
        name: PART,
        keys: KEYS,
        queryKey: mailConnectionQuery(orgSlug).queryKey,
        save: ({ tenantId, clientId, senderMailbox, clientSecret }) =>
          setMailConnection(orgSlug, {
            tenantId: tenantId.trim(),
            clientId: clientId.trim(),
            senderMailbox: senderMailbox.trim(),
            // One of only spaces is none, as the API trims it.
            ...(clientSecret.trim() ? { clientSecret } : {}),
          }),
      },
    ],
    invalid: (values) => Object.keys(check(values, isNew)).length > 0,
    refusal: (error) =>
      error instanceof ApiError && error.code in refusedSetting ? [error.message] : null,
    sameValue: {
      tenantId: sameTrimmed,
      clientId: sameTrimmed,
      senderMailbox: sameTrimmed,
      clientSecret: sameTrimmed,
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "audit"] }),
  });
  const values = form.values;
  // Shown while something is unsaved, so a Save names each setting it
  // can't save; never on an empty first setup that nobody has touched.
  const errors = form.count > 0 ? check(values, isNew) : {};
  // What the API refused about a setting goes under it, until it changes.
  const refused = form.errorOf(PART);
  if (refused instanceof ApiError) {
    const key = refusedSetting[refused.code];
    if (key) errors[key] ??= refused.message;
  }
  const field = (key: keyof Values) => ({ changed: form.isChanged(key), error: errors[key] });

  return (
    <>
      <SettingsForm form={form} label="Mail connection" place="the Mail connection">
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
            current ? (
              <p className="text-xs text-fg-3">
                Last changed <Time at={current.updatedAt} /> by {current.updatedBy.displayName}.
              </p>
            ) : undefined
          }
        >
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label="Tenant ID"
              help="The Entra tenant of the mail app registration."
              {...field("tenantId")}
            >
              <Input
                required
                value={values.tenantId}
                onChange={(e) => {
                  form.set("tenantId", e.target.value);
                }}
                placeholder="00000000-0000-0000-0000-000000000000"
                className="font-mono"
              />
            </Field>
            <Field
              label="Client ID"
              help="The application (client) ID of the mail app registration: one that has Mail.Send for the shared mailbox only, and isn’t an Entra connection’s."
              {...field("clientId")}
            >
              <Input
                required
                value={values.clientId}
                onChange={(e) => {
                  form.set("clientId", e.target.value);
                }}
                placeholder="00000000-0000-0000-0000-000000000000"
                className="font-mono"
              />
            </Field>
            <Field
              label="Sender mailbox"
              help="The shared mailbox Lookout sends as."
              {...field("senderMailbox")}
            >
              <Input
                type="email"
                required
                value={values.senderMailbox}
                onChange={(e) => {
                  form.set("senderMailbox", e.target.value);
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
              {...field("clientSecret")}
            >
              <Input
                type="password"
                autoComplete="new-password"
                required={isNew}
                value={values.clientSecret}
                onChange={(e) => {
                  form.set("clientSecret", e.target.value);
                }}
                className="font-mono"
              />
            </Field>
          </div>
        </Card>
      </SettingsForm>
      {children(form.count > 0)}
    </>
  );
}

/**
 * Sends a test email through the saved Mail connection. While the form
 * above has unsaved changes, it says they aren't what it sends through.
 */
function TestEmailCard({ unsaved }: { unsaved: boolean }) {
  const orgSlug = useOrgSlug();
  const me = useQuery(meQuery);
  const queryClient = useQueryClient();
  const throughSavedId = useId();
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
        <Button
          type="submit"
          icon={Send}
          loading={send.isPending}
          loadingLabel="Sending…"
          aria-describedby={unsaved ? throughSavedId : undefined}
        >
          Send test email
        </Button>
      </form>
      {unsaved && (
        <p id={throughSavedId} className="mt-2 text-xs text-fg-3">
          Sends through the saved Mail connection, not your unsaved changes.
        </p>
      )}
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
