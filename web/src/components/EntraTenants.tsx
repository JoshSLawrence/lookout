import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Pencil, Trash2 } from "lucide-react";
import { useRef, useState } from "react";

import { ApiError, type ConnectionTest, type EntraTenant } from "../api/client";
import {
  entraTenantQuery,
  entraTenantsQuery,
  removeEntraTenant,
  updateEntraTenant,
} from "../api/queries";
import { lastSyncFailed, useRefreshTenants } from "../entraTenants";
import { formatLag, writeModeLabel, writeModeTone } from "../labels";
import { useOpen, type OpenedBy } from "./openedBy";
import {
  Button,
  Callout,
  Checkbox,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Time,
  linkStyles,
  type ButtonSize,
} from "./ui";

/** The Entra tenant's write mode, as a Pill, or that it hasn't been checked yet. */
export function WriteModePill({ tenant, short = false }: { tenant: EntraTenant; short?: boolean }) {
  const mode = tenant.writeMode.mode;
  return mode ? (
    <Pill tone={writeModeTone[mode]}>{writeModeLabel[mode]}</Pill>
  ) : (
    <Pill tone="outline">{short ? "Not checked yet" : "Write mode not checked yet"}</Pill>
  );
}

/** The checkbox for whether people from the Entra tenant may sign in. */
export function SignInCheckbox({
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

/** What testing a connection found: a status, as it answers a press. */
export function TestResult({
  result,
  name,
  className = "mt-4",
}: {
  result: ConnectionTest;
  /** Whose connection, when that isn't clear from where it's said. */
  name?: string;
  className?: string;
}) {
  // Not a failure to fix: calls go on with the previous client secret.
  const propagating = result.problem === "secret_propagating";
  return (
    <Callout
      tone={result.ok ? "success" : propagating ? "warning" : "danger"}
      role="status"
      className={className}
    >
      <p>
        {name !== undefined && <span className="font-semibold">{name}: </span>}
        {/* What the API says of a connection that works already says so. */}
        {!result.ok && !propagating && "Connection failed. "}
        {result.message}
      </p>
    </Callout>
  );
}

/**
 * The last sync's failure, with the API's message, which says what to do:
 * danger while it can't sync, and a warning while its syncs aren't failing
 * yet, as a Rotation binding's last failed rotation is. It isn't an alert:
 * it was so when the page loaded.
 */
export function SyncFailure({ tenant, className }: { tenant: EntraTenant; className?: string }) {
  const s = tenant.sync;
  if (!s.lastError) return null;
  return (
    <Callout tone={lastSyncFailed(tenant) ? "warning" : "danger"} role="none" className={className}>
      <p>
        <span className="font-semibold">
          The last sync failed
          {s.lastErrorAt && (
            <>
              {" "}
              at <Time at={s.lastErrorAt} />
            </>
          )}
          :
        </span>{" "}
        {s.lastError}
      </p>
    </Callout>
  );
}

/** When the Entra tenant last synced, and its last full sync under it. */
export function SyncStatus({ tenant }: { tenant: EntraTenant }) {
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

/**
 * Changes the Entra tenant's name, whether its people may sign in, and its
 * Entra connection's client ID and client secret, in a dialog. Its own
 * button opens it, unless openedBy does, such as a row's menu.
 */
export function EditEntraTenantDialog({
  orgSlug,
  tenant,
  onOpen,
  openedBy,
  size = "md",
}: {
  orgSlug: string;
  tenant: EntraTenant;
  onOpen?: () => void;
  openedBy?: OpenedBy;
  size?: ButtonSize;
}) {
  const refresh = useRefreshTenants(orgSlug);
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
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
      await refresh();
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
          onOpen?.();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      trigger={
        openedBy ? undefined : (
          <Button size={size} icon={Pencil} aria-label={`Edit ${tenant.displayName}`}>
            Edit…
          </Button>
        )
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
 * removed Entra tenant's row, and what opened the dialog, are gone.
 */
function pageTitle(): HTMLElement | null {
  const title = document.querySelector<HTMLElement>("main h1");
  if (title && !title.hasAttribute("tabindex")) title.tabIndex = -1;
  return title;
}

/**
 * Removes the Entra tenant, once its name is typed, in a dialog. Its own
 * button opens it, unless openedBy does. onRemoved runs once it's gone,
 * such as to leave its page; otherwise focus goes to the page's title, as
 * what opened the dialog is gone with it.
 */
export function RemoveEntraTenantDialog({
  orgSlug,
  tenant,
  openedBy,
  onRemoved,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  openedBy?: OpenedBy;
  onRemoved?: () => Promise<unknown>;
}) {
  const queryClient = useQueryClient();
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  const [typed, setTyped] = useState("");
  const removed = useRef(false);
  const remove = useMutation({
    mutationFn: () => removeEntraTenant(orgSlug, tenant.tenantId, typed),
    onSuccess: async () => {
      removed.current = true;
      // The list no longer has it, before it reloads, so a page that goes
      // there doesn't show it for a moment.
      queryClient.setQueryData(entraTenantsQuery(orgSlug).queryKey, (list) =>
        list?.filter((t) => t.tenantId !== tenant.tenantId),
      );
      if (onRemoved) {
        // Leave its page first, so the page doesn't ask for it again. What
        // opened the dialog goes with the page: focus goes to the next
        // page's title.
        await onRemoved();
        setTimeout(() => pageTitle()?.focus({ preventScroll: true }));
      } else {
        setOpen(false);
      }
      queryClient.removeQueries({
        queryKey: entraTenantQuery(orgSlug, tenant.tenantId).queryKey,
      });
      // And the audit log, which records the removal.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] }),
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "audit"] }),
      ]);
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Not while removing, whose answer, such as an error, it shows.
        if (remove.isPending) return;
        if (o) {
          setTyped("");
          remove.reset();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={(event) => {
        if (!removed.current) {
          onCloseAutoFocus?.(event);
          return;
        }
        const title = pageTitle();
        if (title) {
          event.preventDefault();
          title.focus({ preventScroll: true });
        }
      }}
      trigger={
        openedBy ? undefined : (
          <Button variant="danger" icon={Trash2} aria-label={`Remove ${tenant.displayName}`}>
            Remove…
          </Button>
        )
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
            <Button disabled={remove.isPending}>Cancel</Button>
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
