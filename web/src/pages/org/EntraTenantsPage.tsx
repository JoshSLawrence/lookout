import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Building2, Copy, Pencil, Plus, Trash2 } from "lucide-react";
import { useRef, useState } from "react";

import {
  ApiError,
  type ConnectionTest,
  type EntraTenant,
  type SignInApproval,
} from "../../api/client";
import {
  entraTenantsQuery,
  orgQuery,
  registerEntraTenant,
  removeEntraTenant,
  setEntraSelfRotation,
  testEntraConnection,
  updateEntraTenant,
} from "../../api/queries";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import { SelfRotationStatus } from "../../components/SelfRotation";
import {
  Button,
  Callout,
  Card,
  Checkbox,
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
  linkStyles,
  pageWidth,
  useToast,
  type PillTone,
} from "../../components/ui";
import { formatLag, writeModeHelp, writeModeLabel, writeModeTone } from "../../labels";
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

/** The checkbox for whether people from the Entra tenant may sign in. */
function SignInCheckbox({
  checked,
  onChange,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <Checkbox
      label="Users may sign in"
      help="People whose home Entra tenant this is can sign in to Lookout."
      checked={checked}
      onChange={(e) => {
        onChange(e.target.checked);
      }}
    />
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
  const test = useMutation({
    mutationFn: () => testEntraConnection(orgSlug, tenant.tenantId),
    onSuccess: refresh,
  });
  const writeMode = tenant.writeMode.mode;

  return (
    <Card
      region
      title={tenant.displayName}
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
            <EditDialog
              orgSlug={orgSlug}
              tenant={tenant}
              onOpen={() => {
                test.reset();
              }}
            />
            <RemoveDialog orgSlug={orgSlug} tenant={tenant} />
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
      {tenant.sync.lastError && (
        <Callout tone="danger" className="mt-4">
          <p>
            The last sync failed
            {tenant.sync.lastErrorAt && (
              <>
                {" "}
                at <Time at={tenant.sync.lastErrorAt} />
              </>
            )}
            : {tenant.sync.lastError}
          </p>
        </Callout>
      )}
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

/** Each sign-in approval's pill: its tone and what it says. */
const signInApprovalPill: Record<SignInApproval["status"], { tone: PillTone; label: string }> = {
  approved: { tone: "success", label: "Sign-in approved" },
  not_approved: { tone: "warning", label: "Not yet approved" },
  unknown: { tone: "neutral", label: "Unknown" },
};

/** What each sign-in approval means, after the note every one shows. */
const signInApprovalHelp: Record<SignInApproval["status"], string> = {
  approved: "This Entra tenant has approved it, so its people can sign in without asking an admin.",
  not_approved:
    "This Entra tenant hasn’t approved it yet. If its people see “Need admin approval” when they sign in, send one of its admins the admin-consent link.",
  unknown:
    "Lookout can’t tell whether this Entra tenant has approved it: the Entra connection can’t read its service principals, or Lookout hasn’t checked yet. If its people see “Need admin approval”, send one of its admins the admin-consent link.",
};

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
  const toast = useToast();
  const pill = signInApprovalPill[approval.status];
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(approval.adminConsentUrl);
      toast.show({ title: "Copied the admin-consent link.", tone: "success" });
    } catch {
      toast.show({
        title: "Couldn’t copy the link.",
        description: "Select the link and copy it yourself.",
        tone: "warning",
      });
    }
  };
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

function passwordLifetime(t: EntraTenant): string {
  const p = t.passwordLifetime;
  switch (p.status) {
    case "set":
      return `${String(p.days)} days (app management policy)`;
    case "not_set":
      return "None set";
    case "unreadable":
      return "Unknown: grant the connection Policy.Read.ApplicationConfiguration to read it";
    default:
      return "Not checked yet";
  }
}

function SyncStatus({ tenant }: { tenant: EntraTenant }) {
  const s = tenant.sync;
  if (!s.lastSucceededAt) {
    return <span>{s.inProgress ? "Syncing for the first time…" : "Not synced yet"}</span>;
  }
  return (
    <span>
      <Time at={s.lastSucceededAt} />
      {s.lagSeconds !== null && <> ({formatLag(s.lagSeconds)} ago)</>}
      {s.inProgress && " · syncing now"}
      {s.lastFullSyncAt && (
        <span className="block text-xs text-fg-3">
          Last full sync <Time at={s.lastFullSyncAt} />
        </span>
      )}
    </span>
  );
}

function TestResult({ result }: { result: ConnectionTest }) {
  // Not a failure to fix: calls go on with the previous client secret.
  const propagating = result.problem === "secret_propagating";
  return (
    <Callout
      tone={result.ok ? "success" : propagating ? "warning" : "danger"}
      role="status"
      className="mt-4"
    >
      <p>
        {/* What the API says of a connection that works already says so. */}
        {!result.ok && !propagating && "Connection failed. "}
        {result.message}
      </p>
    </Callout>
  );
}

interface Edit {
  displayName: string;
  usersMaySignIn: boolean;
  clientId: string;
  clientSecret: string;
}

function editOf(tenant: EntraTenant): Edit {
  return {
    displayName: tenant.displayName,
    usersMaySignIn: tenant.usersMaySignIn,
    clientId: tenant.connection.clientId,
    clientSecret: "",
  };
}

function EditDialog({
  orgSlug,
  tenant,
  onOpen,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  onOpen: () => void;
}) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(() => editOf(tenant));
  const set = (change: Partial<Edit>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const save = useMutation({
    mutationFn: () =>
      updateEntraTenant(orgSlug, tenant.tenantId, {
        displayName: draft.displayName,
        usersMaySignIn: draft.usersMaySignIn,
        ...(draft.clientId.trim() !== tenant.connection.clientId
          ? { clientId: draft.clientId.trim() }
          : {}),
        ...(draft.clientSecret !== "" ? { clientSecret: draft.clientSecret } : {}),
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
        // Each time it opens, it starts from what's saved.
        if (o) {
          setDraft(editOf(tenant));
          save.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        <Button size="sm" variant="ghost" icon={Pencil} aria-label={`Edit ${tenant.displayName}`}>
          Edit
        </Button>
      }
      title={`Edit ${tenant.displayName}`}
      description="A new client ID needs its client secret too. Changing the connection checks the write mode again and runs a full sync."
      form={{
        label: `Edit ${tenant.displayName}`,
        onSubmit: () => {
          save.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" variant="primary" loading={save.isPending} loadingLabel="Saving…">
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field label="Display name">
          <Input
            required
            maxLength={100}
            value={draft.displayName}
            onChange={(e) => {
              set({ displayName: e.target.value });
            }}
          />
        </Field>
        <Field label="Client ID">
          <Input
            required
            value={draft.clientId}
            onChange={(e) => {
              set({ clientId: e.target.value });
            }}
            className="font-mono"
          />
        </Field>
        <Field label="New client secret">
          <Input
            type="password"
            autoComplete="off"
            value={draft.clientSecret}
            onChange={(e) => {
              set({ clientSecret: e.target.value });
            }}
            placeholder="Leave blank to keep the current one"
          />
        </Field>
        <SignInCheckbox
          checked={draft.usersMaySignIn}
          onChange={(usersMaySignIn) => {
            set({ usersMaySignIn });
          }}
        />
        <ErrorAlert error={save.error} />
      </div>
    </Dialog>
  );
}

/**
 * The page's title, made focusable from script: where focus goes once a
 * removed Entra tenant's card, and the button that opened the dialog, are
 * gone.
 */
function pageTitle(from: HTMLElement | null): HTMLElement | null {
  const title = from?.closest("main")?.querySelector<HTMLElement>("h1") ?? null;
  if (title && !title.hasAttribute("tabindex")) title.tabIndex = -1;
  return title;
}

function RemoveDialog({ orgSlug, tenant }: { orgSlug: string; tenant: EntraTenant }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const trigger = useRef<HTMLButtonElement>(null);
  // Where focus goes once the Entra tenant is removed, with its card.
  const afterRemove = useRef<HTMLElement | null>(null);
  const remove = useMutation({
    mutationFn: () => removeEntraTenant(orgSlug, tenant.tenantId, typed),
    onSuccess: async () => {
      afterRemove.current = pageTitle(trigger.current);
      setOpen(false);
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setTyped("");
          remove.reset();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={(event) => {
        const target = afterRemove.current;
        afterRemove.current = null;
        if (target?.isConnected) {
          event.preventDefault();
          target.focus({ preventScroll: true });
        }
      }}
      trigger={
        <Button
          ref={trigger}
          size="sm"
          variant="danger"
          icon={Trash2}
          aria-label={`Remove ${tenant.displayName}`}
        >
          Remove
        </Button>
      }
      title={`Remove ${tenant.displayName}?`}
      form={{
        label: `Remove ${tenant.displayName}`,
        onSubmit: () => {
          if (typed.trim() === tenant.displayName) remove.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            variant="danger-solid"
            disabled={typed.trim() !== tenant.displayName}
            loading={remove.isPending}
            loadingLabel="Removing…"
          >
            Remove Entra tenant
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Callout tone="warning">
          <p>
            Removing this Entra tenant deletes its Entra connection and Lookout’s copy of its{" "}
            {String(tenant.appRegistrationCount)} app registrations. Nothing changes in Entra.
          </p>
        </Callout>
        <Field label={`Type ${tenant.displayName} to confirm`}>
          <Input
            autoComplete="off"
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
          />
        </Field>
        <RemoveError orgSlug={orgSlug} error={remove.error} />
      </div>
    </Dialog>
  );
}

/**
 * Why an Entra tenant couldn't be removed. Whatever reaches a vault with its
 * Entra connection comes first, so it links to the Key Vaults page, which
 * has the setting and the vaults.
 */
function RemoveError({ orgSlug, error }: { orgSlug: string; error: Error | null }) {
  if (!(error instanceof ApiError) || error.code !== "connection_in_use") {
    return <ErrorAlert error={error} />;
  }
  return (
    <Callout tone="danger" title="Lookout reaches vaults with its Entra connection">
      <p>{error.message}</p>
      <p className="mt-1.5">
        <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
          Open Key Vaults
        </Link>
      </p>
    </Callout>
  );
}
