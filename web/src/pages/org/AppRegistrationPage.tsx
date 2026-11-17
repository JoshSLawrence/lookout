import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { ApiError } from "../../api/client";
import { appRegistrationQuery, entraTenantsQuery, refreshAppRegistration } from "../../api/queries";
import { AppRegistrationActivity } from "../../components/AppRegistrationActivity";
import { RotationBindings } from "../../components/Bindings";
import { SelfRotationStatus } from "../../components/SelfRotation";
import { ClaimActions, PendingClaimRequests } from "../../components/Claims";
import { NoteEditor } from "../../components/NoteEditor";
import {
  Badge,
  Button,
  Cell,
  ErrorAlert,
  Loading,
  Notice,
  Table,
  Time,
  linkStyles,
  pageWidth,
} from "../../components/ui";
import { clientSecretBadge, describeExpiry, writeAccessLabel, writeModeLabel } from "../../labels";
import { AppRegistrationBadges, ClientSecretExpiry } from "../../components/AppRegistrationParts";
import { useOrgSlug } from "./useOrgSlug";

/**
 * One app registration: its details, Rotation bindings, Entra owners,
 * client secrets, certificates and Notes. Any member can refresh it from
 * Entra.
 */
export function AppRegistrationPage() {
  const orgSlug = useOrgSlug();
  const { appRegistrationId } = useParams({ strict: false });
  if (appRegistrationId === undefined) {
    throw new Error(
      "AppRegistrationPage is only for /o/$orgSlug/app-registrations/$appRegistrationId",
    );
  }
  const queryClient = useQueryClient();
  const detail = useQuery(appRegistrationQuery(orgSlug, appRegistrationId));
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const refresh = useMutation({
    mutationFn: () => refreshAppRegistration(orgSlug, appRegistrationId),
    onSuccess: async (fresh) => {
      queryClient.setQueryData(appRegistrationQuery(orgSlug, appRegistrationId).queryKey, fresh);
      await queryClient.invalidateQueries({
        queryKey: ["orgs", orgSlug, "app-registrations", "list"],
      });
    },
  });

  const back = (
    <Link
      to="/o/$orgSlug/app-registrations"
      params={{ orgSlug }}
      className={`text-sm ${linkStyles}`}
    >
      ← App registrations
    </Link>
  );
  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        {back}
        <Loading />
      </main>
    );
  }
  if (detail.isError) {
    return (
      <main className={`${pageWidth} py-8`}>
        {back}
        <ErrorAlert error={detail.error} />
      </main>
    );
  }

  const {
    appRegistration: app,
    note,
    clientSecretNotes,
    canEditNotes,
    claimRequests,
  } = detail.data;
  const tenant = tenants.data?.find((t) => t.tenantId === app.entraTenantId);
  const secretNotes = new Map(clientSecretNotes.map((n) => [n.clientSecretId, n.note]));
  const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };
  // Refreshing too soon isn't a failure: say when to try again.
  const rateLimited =
    refresh.error instanceof ApiError && refresh.error.status === 429 ? refresh.error : null;

  return (
    <main className={`${pageWidth} py-8`}>
      {back}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <h1 className="text-title">{app.displayName}</h1>
        <AppRegistrationBadges app={app} />
        <Link
          to="/o/$orgSlug/subscriptions"
          params={{ orgSlug }}
          search={{ subscribe: true, appRegistrationIds: [app.id] }}
          aria-label={`Subscribe to ${app.displayName}`}
          className="ml-auto rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-700 hover:bg-stone-100"
        >
          Subscribe
        </Link>
        <Button
          disabled={refresh.isPending}
          onClick={() => {
            refresh.mutate();
          }}
        >
          {refresh.isPending ? "Refreshing…" : "Refresh from Entra"}
        </Button>
      </div>
      {refresh.isSuccess && (
        <p role="status" className="mt-2 text-sm text-green-800">
          Refreshed from Entra.
        </p>
      )}
      {rateLimited ? <Notice>{rateLimited.message}</Notice> : <ErrorAlert error={refresh.error} />}
      {(app.isEntraConnection || app.isMailConnection) && (
        <p className="mt-2 text-sm text-stone-600">
          This is the app registration of {app.isMailConnection ? "the Mail" : "an Entra"}{" "}
          connection. Lookout rotates its client secret itself, so no Team can claim it.
        </p>
      )}
      <div className="mt-4">
        <ClaimActions
          orgSlug={orgSlug}
          app={app}
          bindings={detail.data.bindings.map((b) => ({
            id: b.id,
            name: `${b.keyVaultSecretName} in ${b.vaultUri}`,
          }))}
        />
      </div>
      {app.deletedInEntraAt && (
        <Notice>
          A sync found this app registration deleted in Entra on <Time at={app.deletedInEntraAt} />.
          If it’s restored in Entra within 30 days, Lookout picks it up again; otherwise Lookout
          drops it, with its Notes.
        </Notice>
      )}

      <dl className="mt-4 grid gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        <Item term="Entra tenant">
          {tenant ? (
            <>
              {tenant.displayName}
              {tenant.writeMode.mode && <> ({writeModeLabel[tenant.writeMode.mode]})</>}
            </>
          ) : (
            <code>{app.entraTenantId}</code>
          )}
        </Item>
        <Item term="Application (client) ID">
          <code>{app.appId}</code>
        </Item>
        <Item term="Object ID">
          <code>{app.objectId}</code>
        </Item>
        <Item term="Team">
          {app.teamId ? (
            <>
              <Link
                to="/o/$orgSlug/teams/$teamId"
                params={{ orgSlug, teamId: app.teamId }}
                className={linkStyles}
              >
                {app.teamName ?? "A Team"}
              </Link>
              {app.claimedAt && (
                <span className="text-stone-500">
                  {" "}
                  · claimed <Time at={app.claimedAt} />
                </span>
              )}
            </>
          ) : (
            "Unclaimed"
          )}
        </Item>
        <Item term="Write access">{writeAccessLabel(app, tenant)}</Item>
        {app.createdInEntraAt && (
          <Item term="Created in Entra">
            <Time at={app.createdInEntraAt} />
          </Item>
        )}
        <Item term="Last synced">
          <Time at={app.lastSyncedAt} />
        </Item>
        {app.refreshedAt && (
          <Item term="Last refreshed">
            <Time at={app.refreshedAt} />
          </Item>
        )}
      </dl>

      <PendingClaimRequests orgSlug={orgSlug} requests={claimRequests} />

      <section aria-labelledby="note-heading" className="mt-8">
        <h3 id="note-heading" className="text-base font-semibold text-stone-900">
          Note
        </h3>
        <div className="mt-2 rounded-md border border-stone-200 p-4">
          <NoteEditor
            orgSlug={orgSlug}
            appRegistrationId={app.id}
            note={note}
            canEdit={canEditNotes}
            label={`Note on ${app.displayName}`}
          />
        </div>
      </section>

      {app.isEntraConnection || app.isMailConnection ? (
        // A connection's app registration is never bound to a Key Vault:
        // Lookout rotates its client secret itself.
        <section aria-labelledby="self-rotation-heading" className="mt-8 text-sm">
          <h3 id="self-rotation-heading" className="text-base font-semibold text-stone-900">
            Client secret rotation
          </h3>
          <p className="mt-1 text-stone-600">
            Lookout rotates this connection’s client secret itself and keeps it encrypted, so it
            can’t be bound to a Key Vault. Organization admins manage it on the{" "}
            {app.isMailConnection ? "Mail connection" : "Entra tenants"} page.
          </p>
          {app.selfRotation && (
            <SelfRotationStatus
              selfRotation={app.selfRotation}
              label={app.isMailConnection ? "the Mail connection" : "the Entra connection"}
            />
          )}
        </section>
      ) : (
        <RotationBindings orgSlug={orgSlug} detail={detail.data} tenant={tenant} />
      )}

      <section aria-labelledby="owners-heading" className="mt-8">
        <h3 id="owners-heading" className="text-base font-semibold text-stone-900">
          Entra owners
        </h3>
        <p className="mt-1 text-sm text-stone-600">
          {/* Only an Owned-only Entra connection needs to be an Entra owner to rotate. */}
          {tenant?.writeMode.mode === "owned_only" && (
            <>
              {app.lookoutIsOwner
                ? "Lookout’s Entra connection is one of them, so it can rotate client secrets here."
                : "Lookout’s Entra connection isn’t one of them, so it can’t rotate client secrets here."}{" "}
            </>
          )}
          Lookout shows their object IDs; look them up in the Entra admin center.
        </p>
        {app.ownerObjectIds.length === 0 ? (
          <p className="mt-2 text-sm text-stone-500">No Entra owners.</p>
        ) : (
          <ul className="mt-2 space-y-1 text-sm">
            {app.ownerObjectIds.map((id) => (
              <li key={id}>
                <code>{id}</code>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="secrets-heading" className="mt-8">
        <h3 id="secrets-heading" className="text-base font-semibold text-stone-900">
          Client secrets
        </h3>
        {app.clientSecrets.length === 0 ? (
          <p className="mt-2 text-sm text-stone-500">No client secrets.</p>
        ) : (
          <ul className="mt-2 space-y-3">
            {app.clientSecrets.map((s) => {
              const name = s.displayName ?? "Unnamed client secret";
              return (
                <li key={s.id} className="rounded-md border border-stone-200 p-4 text-sm">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium text-stone-900">{name}</span>
                    {s.hint && <code className="text-stone-600">{s.hint}…</code>}
                    <Badge>{clientSecretBadge(s, app)}</Badge>
                    <ClientSecretExpiry secret={s} className="ml-auto" />
                    <Link
                      to="/o/$orgSlug/subscriptions"
                      params={{ orgSlug }}
                      search={{
                        subscribe: true,
                        clientSecretAppRegistrationId: app.id,
                        clientSecretKeyId: s.keyId,
                      }}
                      aria-label={`Subscribe to the client secret ${name}`}
                      className="rounded-md border border-stone-300 px-2 py-0.5 text-xs text-stone-700 hover:bg-stone-100"
                    >
                      Subscribe
                    </Link>
                  </div>
                  <p className="mt-1 text-xs text-stone-500">
                    Key ID <code>{s.keyId}</code>
                    {s.endAt && (
                      <>
                        {" "}
                        · ends <Time at={s.endAt} />
                      </>
                    )}
                  </p>
                  <div className="mt-3 border-t border-stone-100 pt-3">
                    <NoteEditor
                      orgSlug={orgSlug}
                      appRegistrationId={app.id}
                      clientSecretId={s.id}
                      note={secretNotes.get(s.id) ?? emptyNote}
                      canEdit={canEditNotes}
                      label={`Note on the client secret ${name}`}
                    />
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <section aria-labelledby="certificates-heading" className="mt-8">
        <h3 id="certificates-heading" className="text-base font-semibold text-stone-900">
          Certificates
        </h3>
        <p className="mt-1 text-sm text-stone-600">
          Lookout shows when they expire but never changes them.
        </p>
        {app.certificates.length === 0 ? (
          <p className="mt-2 text-sm text-stone-500">No certificates.</p>
        ) : (
          <div className="mt-2">
            <Table head={["Certificate", "Key ID", "Expires"]}>
              {app.certificates.map((c) => (
                <tr key={c.id}>
                  <Cell>{c.displayName ?? "Unnamed"}</Cell>
                  <Cell>
                    <code>{c.keyId}</code>
                  </Cell>
                  <Cell>{describeExpiry(c.endAt)}</Cell>
                </tr>
              ))}
            </Table>
          </div>
        )}
      </section>

      {detail.data.canSeeActivity && (
        <AppRegistrationActivity orgSlug={orgSlug} app={app} className="mt-8" />
      )}
    </main>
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
