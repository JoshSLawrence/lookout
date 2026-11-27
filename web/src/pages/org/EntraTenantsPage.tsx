import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Building2, Copy, Plus } from "lucide-react";
import { useState } from "react";

import type { EntraTenant, SignInApproval } from "../../api/client";
import {
  entraTenantsQuery,
  orgQuery,
  registerEntraTenant,
  setEntraSelfRotation,
} from "../../api/queries";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import {
  EditEntraTenantDialog,
  RemoveEntraTenantDialog,
  SignInCheckbox,
  SyncFailure,
  SyncStatus,
  TestResult,
} from "../../components/EntraTenants";
import { SelfRotationStatus } from "../../components/SelfRotation";
import {
  passwordLifetime,
  signInApprovalHelp,
  signInApprovalPill,
  useCopyAdminConsentLink,
  useTestConnection,
} from "../../entraTenants";
import {
  Button,
  Card,
  DefinitionList,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  PageHeader,
  Pill,
  Skeleton,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  pageWidth,
} from "../../components/ui";
import { writeModeHelp, writeModeLabel, writeModeTone } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** How often the page reloads sync status while it's open. */
const REFRESH_MS = 10_000;

/** The Organization's Entra tenants and their Entra connections, for its admins. */
export function EntraTenantsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const tenants = useQuery({ ...entraTenantsQuery(orgSlug), refetchInterval: REFRESH_MS });
  const isAdmin = org.data?.role === "admin";

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Entra tenants"
        description="Lookout reads each Entra tenant through its Entra connection, a single-tenant app registration there, and keeps its own copy of the app registrations, refreshed every minute. Removing an Entra tenant here changes nothing in Entra."
        actions={isAdmin ? <RegisterDialog orgSlug={orgSlug} /> : undefined}
      />
      {tenants.isPending && <TenantSkeleton />}
      <ErrorAlert error={tenants.error} />
      {tenants.data?.length === 0 && (
        <EmptyState icon={Building2} title="No Entra tenants yet">
          {isAdmin
            ? "Register one, with its Entra connection, and Lookout syncs its app registrations within a minute."
            : "An Organization admin registers them."}
        </EmptyState>
      )}
      {tenants.data && tenants.data.length > 0 && (
        <ul className="flex flex-col gap-4">
          {tenants.data.map((t) => (
            <li key={t.tenantId}>
              <TenantCard orgSlug={orgSlug} tenant={t} isAdmin={isAdmin} />
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}

function TenantSkeleton() {
  return (
    <div className="rounded-lg border border-border bg-surface p-[18px] shadow-sm">
      <span className="sr-only">Loading Entra tenants…</span>
      <Skeleton className="h-5 w-1/3" />
      <Skeleton className="mt-4 h-4 w-full max-w-xl" />
      <Skeleton className="mt-2 h-4 w-2/3 max-w-md" />
      <Skeleton className="mt-2 h-4 w-1/2 max-w-sm" />
    </div>
  );
}

interface Registration {
  tenantId: string;
  displayName: string;
  clientId: string;
  clientSecret: string;
  usersMaySignIn: boolean;
}

const noRegistration: Registration = {
  tenantId: "",
  displayName: "",
  clientId: "",
  clientSecret: "",
  usersMaySignIn: false,
};

/** The page's primary action, and the dialog it opens. */
function RegisterDialog({ orgSlug }: { orgSlug: string }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(noRegistration);
  const set = (change: Partial<Registration>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const register = useMutation({
    mutationFn: () =>
      registerEntraTenant(orgSlug, {
        tenantId: draft.tenantId.trim(),
        displayName: draft.displayName,
        clientId: draft.clientId.trim(),
        clientSecret: draft.clientSecret,
        usersMaySignIn: draft.usersMaySignIn,
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
      setOpen(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts empty.
        if (o) {
          setDraft(noRegistration);
          register.reset();
        }
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Register an Entra tenant
        </Button>
      }
      title="Register an Entra tenant"
      description="Lookout connects to it through its Entra connection: a single-tenant app registration there, with Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy."
      form={{
        label: "Register an Entra tenant",
        onSubmit: () => {
          register.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            variant="primary"
            loading={register.isPending}
            loadingLabel="Registering…"
          >
            Register
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field label="Tenant ID">
          <Input
            required
            value={draft.tenantId}
            onChange={(e) => {
              set({ tenantId: e.target.value });
            }}
            placeholder="00000000-0000-0000-0000-000000000000"
            className="font-mono"
          />
        </Field>
        <Field label="Display name">
          <Input
            required
            maxLength={100}
            value={draft.displayName}
            onChange={(e) => {
              set({ displayName: e.target.value });
            }}
            placeholder="Contoso production"
          />
        </Field>
        <Field label="Client ID">
          <Input
            required
            value={draft.clientId}
            onChange={(e) => {
              set({ clientId: e.target.value });
            }}
            placeholder="The connection’s application (client) ID"
            className="font-mono"
          />
        </Field>
        <Field
          label="Client secret"
          help="Lookout stores the client secret encrypted and never shows it again."
        >
          <Input
            required
            type="password"
            autoComplete="off"
            value={draft.clientSecret}
            onChange={(e) => {
              set({ clientSecret: e.target.value });
            }}
          />
        </Field>
        <SignInCheckbox
          checked={draft.usersMaySignIn}
          onChange={(usersMaySignIn) => {
            set({ usersMaySignIn });
          }}
        />
        <ErrorAlert error={register.error} />
      </div>
    </Dialog>
  );
}

function TenantCard({
  orgSlug,
  tenant,
  isAdmin,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  isAdmin: boolean;
}) {
  const queryClient = useQueryClient();
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
  const test = useTestConnection(orgSlug, tenant.tenantId);
  const writeMode = tenant.writeMode.mode;

  return (
    <Card
      region
      title={
        isAdmin ? (
          <Link
            to="/o/$orgSlug/entra-tenants/$tenantId"
            params={{ orgSlug, tenantId: tenant.tenantId }}
            className={dataLinkStyles}
          >
            {tenant.displayName}
          </Link>
        ) : (
          tenant.displayName
        )
      }
      pills={
        <>
          {writeMode ? (
            <Pill tone={writeModeTone[writeMode]}>{writeModeLabel[writeMode]}</Pill>
          ) : (
            <Pill tone="outline">Write mode not checked yet</Pill>
          )}
          {tenant.usersMaySignIn && <Pill>Users may sign in</Pill>}
        </>
      }
      actions={
        isAdmin ? (
          <>
            <Button
              size="sm"
              loading={test.isPending}
              loadingLabel="Testing…"
              onClick={() => {
                test.mutate();
              }}
              aria-label={`Test the connection to ${tenant.displayName}`}
            >
              Test the connection
            </Button>
            <EditEntraTenantDialog
              orgSlug={orgSlug}
              tenant={tenant}
              size="sm"
              onOpen={() => {
                test.reset();
              }}
            />
            <RemoveEntraTenantDialog orgSlug={orgSlug} tenant={tenant} />
          </>
        ) : undefined
      }
      description={writeMode ? writeModeHelp[writeMode] : undefined}
    >
      <DefinitionList
        className="max-[480px]:grid-cols-1 max-[480px]:gap-y-0.5 max-[480px]:[&>dd]:mb-2"
        items={[
          { term: "Tenant ID", detail: <code>{tenant.tenantId}</code> },
          { term: "Connection client ID", detail: <code>{tenant.connection.clientId}</code> },
          {
            term: "Client secret",
            detail: (
              <>
                Set <Time at={tenant.connection.clientSecretSetAt} />
              </>
            ),
          },
          {
            term: "App registrations",
            detail: <span className="tabular-nums">{String(tenant.appRegistrationCount)}</span>,
          },
          { term: "Client secret lifetime limit", detail: passwordLifetime(tenant) },
          { term: "Last sync", detail: <SyncStatus tenant={tenant} /> },
        ]}
      />
      <ClientSecretUnreadableAlert
        unreadable={tenant.connection.clientSecretUnreadable}
        label={`the Entra connection of ${tenant.displayName}`}
        className="mt-4"
      />
      <SyncFailure tenant={tenant} role="alert" className="mt-4" />
      {test.data && <TestResult result={test.data} />}
      <ErrorAlert error={test.error} />

      {isAdmin && tenant.signInApproval && (
        <SignInApprovalStatus approval={tenant.signInApproval} tenantName={tenant.displayName} />
      )}

      <div className="mt-4 border-t border-border pt-1">
        <SelfRotationStatus
          selfRotation={tenant.selfRotation}
          label={`the Entra connection of ${tenant.displayName}`}
          onToggle={
            isAdmin
              ? async (enabled) => {
                  await setEntraSelfRotation(orgSlug, tenant.tenantId, enabled);
                  await refresh();
                }
              : undefined
          }
        />
      </div>
    </Card>
  );
}

/**
 * Whether the Entra tenant has approved the deployment's sign-in app
 * registration, and the admin-consent link that approves it, for
 * Organization admins.
 */
function SignInApprovalStatus({
  approval,
  tenantName,
}: {
  approval: SignInApproval;
  tenantName: string;
}) {
  const copyLink = useCopyAdminConsentLink();
  const pill = signInApprovalPill[approval.status];
  const copy = () => copyLink(approval.adminConsentUrl);
  return (
    <div
      role="group"
      aria-label={`Sign-in approval of ${tenantName}`}
      className="mt-4 border-t border-border pt-4"
    >
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-subheading">Sign-in approval</h3>
        <Pill tone={pill.tone} dot>
          {pill.label}
        </Pill>
      </div>
      <p className="mt-1.5 text-sm text-fg-2">
        People from this tenant may need an admin to approve Lookout’s sign-in first.{" "}
        {signInApprovalHelp[approval.status]}
      </p>
      <dl className="mt-2 grid gap-x-5 gap-y-1.5 text-[13.5px] sm:grid-cols-[max-content_minmax(0,1fr)]">
        <dt className="text-fg-3">Admin-consent link</dt>
        <dd className="min-w-0">
          <a
            href={approval.adminConsentUrl}
            target="_blank"
            rel="noreferrer"
            className={cx(linkStyles, "font-mono text-[0.86em] [overflow-wrap:anywhere]")}
          >
            {approval.adminConsentUrl}
          </a>
        </dd>
        <dt className="text-fg-3">Sign-in client ID</dt>
        <dd className="min-w-0">
          <code>{approval.signInClientId}</code>
        </dd>
        <dt className="text-fg-3">Last checked</dt>
        <dd className="min-w-0">
          {approval.checkedAt ? <Time at={approval.checkedAt} /> : "Not checked yet"}
        </dd>
      </dl>
      <div className="mt-2">
        <Button
          size="sm"
          icon={Copy}
          onClick={() => {
            void copy();
          }}
          aria-label={`Copy the admin-consent link for ${tenantName}`}
        >
          Copy the admin-consent link
        </Button>
      </div>
    </div>
  );
}
