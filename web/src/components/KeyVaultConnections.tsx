import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Pencil, Trash2 } from "lucide-react";
import { useRef, useState } from "react";

import {
  ApiError,
  type KeyVaultConnectionTest,
  type KeyVaultConnection,
  type SelfRotation,
  type VaultConnectionUses,
} from "../api/client";
import { removeKeyVaultConnection, updateKeyVaultConnection } from "../api/queries";
import { unused, useReload } from "../keyVaultConnections";
import { plural } from "../labels";
import { ExpiryPill } from "./AppRegistrationParts";
import { useOpen, type OpenedBy } from "./openedBy";
import { LinkedNames } from "./KeyVaults";
import {
  Button,
  Callout,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  useToast,
} from "./ui";

// What the Connections tab's table and a Key Vault connection's page share:
// testing one, editing it, removing it, and how its client secret and its
// uses read.

/**
 * What pressing Test found, or why it couldn't run, in a status region that's
 * always there, empty until then, so a screen reader announces what's put in
 * it. It stands in for what Lookout's own checks found until it's out of
 * date. named says which connection it was, where there are several.
 */
export function TestResult({
  result,
  error,
  named,
  className,
}: {
  result: KeyVaultConnectionTest | undefined;
  error: Error | null;
  named?: string;
  className?: string;
}) {
  const prefix = named === undefined ? "" : `${named}: `;
  // Not a failure to fix: calls go on with the previous client secret.
  const propagating = result?.problem === "secret_propagating";
  return (
    <div role="status">
      {error ? (
        <Callout tone="danger" role="none" className={className}>
          <p>
            {prefix}
            {error.message}
          </p>
        </Callout>
      ) : (
        result && (
          <Callout
            tone={result.ok ? "success" : propagating ? "warning" : "danger"}
            role="none"
            className={className}
          >
            <p>
              {prefix}
              {result.ok || propagating ? "" : "Connection failed. "}
              {result.message}
            </p>
          </Callout>
        )
      )}
    </div>
  );
}

/** When a connection's client secret expires, as a Pill. */
export function SecretExpiryPill({ selfRotation: sr }: { selfRotation: SelfRotation }) {
  if (sr.expiresAt) return <ExpiryPill endAt={sr.expiresAt} />;
  return (
    <Pill tone="outline">
      {sr.expiryStatus === "unchecked" ? "Not checked yet" : "Expiry unknown"}
    </Pill>
  );
}

/** How Lookout rotates a connection's client secret, in a 12px line. */
export function SelfRotationLine({
  selfRotation: sr,
  className,
}: {
  selfRotation: SelfRotation;
  className?: string;
}) {
  const line = "block text-xs";
  switch (sr.status) {
    case "scheduled":
      return (
        <span className={cx(line, "text-fg-3", className)}>
          Self-rotation on
          {sr.lastRotatedAt && (
            <>
              {" · rotated "}
              <Time at={sr.lastRotatedAt} dateOnly />
            </>
          )}
        </span>
      );
    case "disabled":
      return <span className={cx(line, "text-fg-3", className)}>Self-rotation off</span>;
    case "pending":
      return (
        <span className={cx(line, "text-fg-3", className)}>Self-rotation not checked yet</span>
      );
    case "blocked":
      return <span className={cx(line, "text-warning-soft-fg", className)}>Can’t rotate</span>;
    case "expiry_unknown":
      return (
        <span className={cx(line, "text-warning-soft-fg", className)}>
          Can’t tell when it expires
        </span>
      );
    case "rotation_failing":
      return <span className={cx(line, "text-danger", className)}>Self-rotation failing</span>;
  }
}

/** What reaches vaults with a connection, each vault a link. */
export function UsedBy({
  orgSlug,
  uses: u,
  what,
}: {
  orgSlug: string;
  uses: VaultConnectionUses;
  /** The connection, for the accessible name of the rest of its vaults. */
  what: string;
}) {
  if (unused(u)) return "No vaults";
  return (
    <>
      {u.vaults.length > 0 && (
        <>
          <LinkedNames
            items={u.vaults}
            moreLabel={`More vaults that use ${what}`}
            link={(v) => (
              <Link
                to="/o/$orgSlug/key-vaults/$vaultId"
                params={{ orgSlug, vaultId: v.id }}
                className={dataLinkStyles}
              >
                {v.name}
              </Link>
            )}
          />{" "}
          · {plural(u.vaultBindingCount, "Rotation binding")}
        </>
      )}
      {u.unregisteredBindingCount > 0 && (
        <span className={cx(u.vaults.length > 0 && "block text-xs text-fg-3")}>
          {plural(u.unregisteredBindingCount, "Rotation binding")} to unregistered vaults
        </span>
      )}
      {u.unregisteredVaults && (
        <span className="block text-xs text-fg-3">Chosen for unregistered vaults</span>
      )}
    </>
  );
}

/**
 * Changes a Key Vault connection's name or client secret. It has a button of
 * its own, unless openedBy opens it, such as a row's menu.
 */
export function EditDialog({
  orgSlug,
  connection,
  onOpen,
  openedBy,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  /** Runs as its own button opens it; whatever else opens it does this itself. */
  onOpen: () => void;
  openedBy?: OpenedBy;
}) {
  const reload = useReload(orgSlug);
  const toast = useToast();
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  // The connection as it was when the dialog opened: what the draft started
  // from and is compared with, and the version a save is made from, however
  // the connection changes meanwhile.
  const [base, setBase] = useState(connection);
  const [draft, setDraft] = useState({ displayName: connection.displayName, clientSecret: "" });
  const newSecret = draft.clientSecret !== "";
  const save = useMutation({
    mutationFn: () =>
      updateKeyVaultConnection(orgSlug, base.id, {
        version: base.version,
        ...(draft.displayName.trim() !== base.displayName
          ? { displayName: draft.displayName.trim() }
          : {}),
        ...(newSecret ? { clientSecret: draft.clientSecret } : {}),
      }),
    onSuccess: async (c) => {
      await reload();
      setOpen(false);
      setDraft((d) => ({ ...d, clientSecret: "" }));
      toast.show({ title: `Saved ${c.displayName}.`, tone: "success" });
    },
    onError: async (error) => {
      // The dialog stays as it is, saying why; reopened, it starts from the
      // connection as it is now.
      if (error instanceof ApiError && error.code === "key_vault_connection_changed") {
        await reload();
      }
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts from what's saved; closed, it keeps no
        // client secret.
        setBase(connection);
        setDraft({ displayName: connection.displayName, clientSecret: "" });
        if (o) {
          save.reset();
          onOpen();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      trigger={
        openedBy ? undefined : (
          <Button icon={Pencil} aria-haspopup="dialog">
            Edit…
          </Button>
        )
      }
      title={`Edit ${base.displayName}`}
      description="Its Entra tenant and client ID can’t change. To use another app registration, add another connection and give the vaults that one."
      form={{
        label: `Edit ${base.displayName}`,
        onSubmit: () => {
          save.mutate();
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
            loading={save.isPending}
            loadingLabel={newSecret ? "Testing…" : "Saving…"}
          >
            {newSecret ? "Test and save" : "Save"}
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
              setDraft((d) => ({ ...d, displayName: e.target.value }));
            }}
          />
        </Field>
        <Field
          label="New client secret"
          help="A client secret of the same app registration. Its vaults go on as they are, with it."
        >
          <Input
            type="password"
            autoComplete="off"
            value={draft.clientSecret}
            onChange={(e) => {
              setDraft((d) => ({ ...d, clientSecret: e.target.value }));
            }}
            placeholder="Leave blank to keep the current one"
          />
        </Field>
        <ErrorAlert error={save.error} />
      </div>
    </Dialog>
  );
}

/**
 * Removes a Key Vault connection once its name is typed, or says what uses
 * it. It has a button of its own, unless openedBy opens it, such as a row's
 * menu.
 */
export function RemoveDialog({
  orgSlug,
  connection: c,
  onRemoved,
  focusAfter,
  openedBy,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  /** What follows its removal, such as loading the list again, or leaving its page. */
  onRemoved: () => Promise<unknown>;
  /** Where focus goes once it's removed, as what opened the dialog is gone. */
  focusAfter?: () => void;
  openedBy?: OpenedBy;
}) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  const toast = useToast();
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  const [typed, setTyped] = useState("");
  const removed = useRef(false);
  const remove = useMutation({
    mutationFn: () => removeKeyVaultConnection(orgSlug, c.id, typed.trim()),
    onSuccess: async () => {
      removed.current = true;
      setOpen(false);
      toast.show({ title: `Removed ${c.displayName}.`, tone: "success" });
      // Its app registration is no longer marked as a connection's.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
      await onRemoved();
    },
    onError: async (error) => {
      // Something came to use it meanwhile: the dialog then says what.
      if (error instanceof ApiError && error.code === "connection_in_use") await reload();
    },
  });
  const inUse = !unused(c.uses);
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
        if (removed.current) {
          removed.current = false;
          event.preventDefault();
          focusAfter?.();
          return;
        }
        onCloseAutoFocus?.(event);
      }}
      trigger={
        openedBy ? undefined : (
          <Button variant="danger" icon={Trash2} aria-haspopup="dialog">
            Remove…
          </Button>
        )
      }
      title={inUse ? `${c.displayName} is in use` : `Remove ${c.displayName}?`}
      form={
        inUse
          ? undefined
          : {
              label: `Remove ${c.displayName}`,
              onSubmit: () => {
                if (typed.trim() === c.displayName) remove.mutate();
              },
            }
      }
      footer={
        inUse ? (
          <DialogClose>
            <Button>Close</Button>
          </DialogClose>
        ) : (
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              type="submit"
              variant="danger-solid"
              disabled={typed.trim() !== c.displayName}
              loading={remove.isPending}
              loadingLabel="Removing…"
            >
              Remove connection
            </Button>
          </>
        )
      }
    >
      {inUse ? (
        <InUse orgSlug={orgSlug} uses={c.uses} />
      ) : (
        <div className="flex flex-col gap-3">
          <Callout tone="warning">
            <p>
              Removing it takes it, and its client secret, from Lookout. Nothing changes in Azure:
              delete the app registration there if nothing else uses it.
            </p>
          </Callout>
          <Field label={`Type ${c.displayName} to confirm`}>
            <Input
              autoComplete="off"
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value);
              }}
            />
          </Field>
          <ErrorAlert error={remove.error} />
        </div>
      )}
    </Dialog>
  );
}

/** What uses a connection, and what to do about each before removing it. */
function InUse({ orgSlug, uses: u }: { orgSlug: string; uses: VaultConnectionUses }) {
  const n = u.unregisteredBindingCount;
  return (
    <div className="flex flex-col gap-2">
      {u.vaults.length > 0 && (
        <p>
          {u.vaults.length === 1 ? "A Registered vault uses it: " : "Registered vaults use it: "}
          <LinkedNames
            all
            items={u.vaults}
            moreLabel="More vaults"
            link={(v) => (
              <Link
                to="/o/$orgSlug/key-vaults/$vaultId"
                params={{ orgSlug, vaultId: v.id }}
                className={linkStyles}
              >
                {v.name}
              </Link>
            )}
          />
          . Give {u.vaults.length === 1 ? "it" : "each"} another connection, or remove it.
        </p>
      )}
      {u.unregisteredVaults && (
        <p>
          The setting for{" "}
          <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
            unregistered vaults
          </Link>{" "}
          names it. Choose another connection for it.
        </p>
      )}
      {n > 0 && (
        <p>
          {plural(n, "Rotation binding")} {n === 1 ? "reaches" : "reach"} an unregistered vault with
          it. Move {n === 1 ? "it" : "each"} to a Registered vault with another connection, or
          release {n === 1 ? "its" : "each one’s"} app registration, which deletes it.
        </p>
      )}
    </div>
  );
}
