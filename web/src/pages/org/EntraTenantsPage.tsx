import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import type { ConnectionTest, EntraTenant } from "../../api/client";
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
  Badge,
  Button,
  ErrorAlert,
  Loading,
  Notice,
  Time,
  inputStyles,
  pageWidth,
} from "../../components/ui";
import { formatLag, writeModeHelp, writeModeLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** How often the page reloads sync status while it's open. */
const REFRESH_MS = 10_000;

/** The Organization's Entra tenants and their Entra connections, for its admins. */
export function EntraTenantsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const tenants = useQuery({ ...entraTenantsQuery(orgSlug), refetchInterval: REFRESH_MS });
  const [adding, setAdding] = useState(false);
  const isAdmin = org.data?.role === "admin";

  return (
    <main className={`${pageWidth} py-8`}>
      <div className="flex items-center justify-between gap-4">
        <h2 className="text-lg font-semibold text-stone-900">Entra tenants</h2>
        {isAdmin && !adding && (
          <Button
            variant="primary"
            onClick={() => {
              setAdding(true);
            }}
          >
            Register an Entra tenant
          </Button>
        )}
      </div>
      <p className="mt-1 text-sm text-stone-600">
        Lookout reads each Entra tenant through its Entra connection, a single-tenant app
        registration there, and keeps its own copy of the app registrations, refreshed every minute.
        Removing an Entra tenant here changes nothing in Entra.
      </p>
      {adding && (
        <RegisterForm
          orgSlug={orgSlug}
          onDone={() => {
            setAdding(false);
          }}
        />
      )}
      {tenants.isPending && <Loading />}
      <ErrorAlert error={tenants.error} />
      {tenants.data?.length === 0 && !adding && (
        <p className="mt-6 text-sm text-stone-500">No Entra tenants are registered yet.</p>
      )}
      <ul className="mt-6 space-y-4">
        {tenants.data?.map((t) => (
          <li key={t.tenantId}>
            <TenantCard orgSlug={orgSlug} tenant={t} isAdmin={isAdmin} />
          </li>
        ))}
      </ul>
    </main>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-sm text-stone-700">
      {label}
      {children}
    </label>
  );
}

function RegisterForm({ orgSlug, onDone }: { orgSlug: string; onDone: () => void }) {
  const queryClient = useQueryClient();
  const [tenantId, setTenantId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [usersMaySignIn, setUsersMaySignIn] = useState(false);
  const register = useMutation({
    mutationFn: () =>
      registerEntraTenant(orgSlug, {
        tenantId: tenantId.trim(),
        displayName,
        clientId: clientId.trim(),
        clientSecret,
        usersMaySignIn,
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
      onDone();
    },
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        register.mutate();
      }}
      aria-label="Register an Entra tenant"
      className="mt-4 rounded-md border border-stone-200 p-4"
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Tenant ID">
          <input
            required
            value={tenantId}
            onChange={(e) => {
              setTenantId(e.target.value);
            }}
            placeholder="00000000-0000-0000-0000-000000000000"
            className={inputStyles}
          />
        </Field>
        <Field label="Display name">
          <input
            required
            maxLength={100}
            value={displayName}
            onChange={(e) => {
              setDisplayName(e.target.value);
            }}
            placeholder="Contoso production"
            className={inputStyles}
          />
        </Field>
        <Field label="Client ID">
          <input
            required
            value={clientId}
            onChange={(e) => {
              setClientId(e.target.value);
            }}
            placeholder="The connection’s application (client) ID"
            className={inputStyles}
          />
        </Field>
        <Field label="Client secret">
          <input
            required
            type="password"
            autoComplete="off"
            value={clientSecret}
            onChange={(e) => {
              setClientSecret(e.target.value);
            }}
            className={inputStyles}
          />
        </Field>
      </div>
      <SignInCheckbox checked={usersMaySignIn} onChange={setUsersMaySignIn} />
      <p className="mt-2 text-xs text-stone-500">
        Lookout stores the client secret encrypted and never shows it again.
      </p>
      <ErrorAlert error={register.error} />
      <div className="mt-4 flex gap-2">
        <Button type="submit" variant="primary" disabled={register.isPending}>
          Register
        </Button>
        <Button onClick={onDone}>Cancel</Button>
      </div>
    </form>
  );
}

function SignInCheckbox({
  checked,
  onChange,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="mt-3 flex items-center gap-2 text-sm text-stone-700">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => {
          onChange(e.target.checked);
        }}
      />
      Users may sign in: people whose home Entra tenant this is can sign in to Lookout
    </label>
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
  const [mode, setMode] = useState<"view" | "edit" | "remove">("view");
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
  const test = useMutation({
    mutationFn: () => testEntraConnection(orgSlug, tenant.tenantId),
    onSuccess: refresh,
  });
  const writeMode = tenant.writeMode.mode;

  return (
    <section
      aria-label={tenant.displayName}
      className="rounded-md border border-stone-200 p-4 text-sm"
    >
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-base font-semibold text-stone-900">{tenant.displayName}</h3>
        {writeMode ? (
          <Badge>{writeModeLabel[writeMode]}</Badge>
        ) : (
          <Badge>Write mode not checked yet</Badge>
        )}
        {tenant.usersMaySignIn && <Badge>Users may sign in</Badge>}
      </div>
      {writeMode && <p className="mt-1 text-stone-600">{writeModeHelp[writeMode]}</p>}

      <dl className="mt-3 grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
        <Item term="Tenant ID">
          <code>{tenant.tenantId}</code>
        </Item>
        <Item term="Connection client ID">
          <code>{tenant.connection.clientId}</code>
        </Item>
        <Item term="Client secret">
          Set <Time at={tenant.connection.clientSecretSetAt} />
        </Item>
        <Item term="App registrations">{String(tenant.appRegistrationCount)}</Item>
        <Item term="Client secret lifetime limit">{passwordLifetime(tenant)}</Item>
        <Item term="Last sync">
          <SyncStatus tenant={tenant} />
        </Item>
      </dl>
      <ClientSecretUnreadableAlert
        unreadable={tenant.connection.clientSecretUnreadable}
        label={`the Entra connection of ${tenant.displayName}`}
      />
      {tenant.sync.lastError && (
        <p
          role="alert"
          className="mt-3 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-red-800"
        >
          The last sync failed
          {tenant.sync.lastErrorAt && (
            <>
              {" "}
              at <Time at={tenant.sync.lastErrorAt} />
            </>
          )}
          : {tenant.sync.lastError}
        </p>
      )}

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

      {test.data && <TestResult result={test.data} />}
      <ErrorAlert error={test.error} />

      {isAdmin && mode === "view" && (
        <div className="mt-4 flex flex-wrap gap-2">
          <Button
            disabled={test.isPending}
            onClick={() => {
              test.mutate();
            }}
            aria-label={`Test the connection to ${tenant.displayName}`}
          >
            {test.isPending ? "Testing…" : "Test connection"}
          </Button>
          <Button
            onClick={() => {
              test.reset();
              setMode("edit");
            }}
            aria-label={`Edit ${tenant.displayName}`}
          >
            Edit
          </Button>
          <Button
            variant="danger"
            onClick={() => {
              setMode("remove");
            }}
            aria-label={`Remove ${tenant.displayName}`}
          >
            Remove
          </Button>
        </div>
      )}
      {mode === "edit" && (
        <EditForm
          orgSlug={orgSlug}
          tenant={tenant}
          onDone={() => {
            setMode("view");
          }}
        />
      )}
      {mode === "remove" && (
        <RemoveForm
          orgSlug={orgSlug}
          tenant={tenant}
          onCancel={() => {
            setMode("view");
          }}
        />
      )}
    </section>
  );
}

function Item({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-stone-500">{term}</dt>
      <dd className="text-stone-900">{children}</dd>
    </>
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
        <span className="block text-xs text-stone-500">
          Last full sync <Time at={s.lastFullSyncAt} />
        </span>
      )}
    </span>
  );
}

function TestResult({ result }: { result: ConnectionTest }) {
  const style = result.ok
    ? "border-green-200 bg-green-50 text-green-900"
    : "border-red-200 bg-red-50 text-red-800";
  return (
    <p role="status" className={`mt-3 rounded-md border px-3 py-2 ${style}`}>
      {result.ok ? "Connection works. " : "Connection failed. "}
      {result.message}
    </p>
  );
}

function EditForm({
  orgSlug,
  tenant,
  onDone,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  onDone: () => void;
}) {
  const queryClient = useQueryClient();
  const [displayName, setDisplayName] = useState(tenant.displayName);
  const [usersMaySignIn, setUsersMaySignIn] = useState(tenant.usersMaySignIn);
  const [clientId, setClientId] = useState(tenant.connection.clientId);
  const [clientSecret, setClientSecret] = useState("");
  const save = useMutation({
    mutationFn: () =>
      updateEntraTenant(orgSlug, tenant.tenantId, {
        displayName,
        usersMaySignIn,
        ...(clientId.trim() !== tenant.connection.clientId ? { clientId: clientId.trim() } : {}),
        ...(clientSecret !== "" ? { clientSecret } : {}),
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
      onDone();
    },
  });

  return (
    <form
      aria-label={`Edit ${tenant.displayName}`}
      className="mt-4 rounded-md border border-stone-200 p-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Display name">
          <input
            required
            maxLength={100}
            value={displayName}
            onChange={(e) => {
              setDisplayName(e.target.value);
            }}
            className={inputStyles}
          />
        </Field>
        <Field label="Client ID">
          <input
            required
            value={clientId}
            onChange={(e) => {
              setClientId(e.target.value);
            }}
            className={inputStyles}
          />
        </Field>
        <Field label="New client secret">
          <input
            type="password"
            autoComplete="off"
            value={clientSecret}
            onChange={(e) => {
              setClientSecret(e.target.value);
            }}
            placeholder="Leave blank to keep the current one"
            className={inputStyles}
          />
        </Field>
      </div>
      <SignInCheckbox checked={usersMaySignIn} onChange={setUsersMaySignIn} />
      <p className="mt-2 text-xs text-stone-500">
        A new client ID needs its client secret too. Changing the connection checks the write mode
        again and runs a full sync.
      </p>
      <ErrorAlert error={save.error} />
      <div className="mt-4 flex gap-2">
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save
        </Button>
        <Button onClick={onDone}>Cancel</Button>
      </div>
    </form>
  );
}

function RemoveForm({
  orgSlug,
  tenant,
  onCancel,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  onCancel: () => void;
}) {
  const queryClient = useQueryClient();
  const [typed, setTyped] = useState("");
  const remove = useMutation({
    mutationFn: () => removeEntraTenant(orgSlug, tenant.tenantId, typed),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] }),
  });

  return (
    <form
      aria-label={`Remove ${tenant.displayName}`}
      className="mt-4 rounded-md border border-red-200 p-4"
      onSubmit={(e) => {
        e.preventDefault();
        remove.mutate();
      }}
    >
      <Notice>
        Removing this Entra tenant deletes its Entra connection and Lookout’s copy of its{" "}
        {String(tenant.appRegistrationCount)} app registrations. Nothing changes in Entra.
      </Notice>
      <div className="mt-3">
        <Field label={`Type ${tenant.displayName} to confirm`}>
          <input
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
            className={`${inputStyles} w-80`}
          />
        </Field>
      </div>
      <ErrorAlert error={remove.error} />
      <div className="mt-4 flex gap-2">
        <Button
          type="submit"
          variant="danger"
          disabled={typed.trim() !== tenant.displayName || remove.isPending}
        >
          Remove Entra tenant
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
