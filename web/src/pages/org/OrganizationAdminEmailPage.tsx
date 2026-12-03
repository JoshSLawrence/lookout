import { type QueryClient, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useCallback, useState } from "react";

import type {
  OrganizationAdminEmail,
  OrganizationAdminEmailChoice,
  OrganizationAdminEmailReceives,
  OrganizationAdminExtraAddress,
} from "../../api/client";
import {
  addOrganizationAdminExtraAddress,
  meQuery,
  organizationAdminEmailChoicesQuery,
  organizationAdminEmailQuery,
  removeOrganizationAdminExtraAddress,
} from "../../api/queries";
import { AddExtraAddress } from "../../components/AddExtraAddress";
import { AddressText } from "../../components/TeamEmail";
import {
  useRemoveExtraAddress,
  type ExtraAddressList,
} from "../../components/useRemoveExtraAddress";
import {
  Callout,
  Card,
  Cell,
  Checkbox,
  ErrorAlert,
  ListBody,
  ListFoot,
  ListStatus,
  Pill,
  Row,
  SettingsForm,
  SkeletonRows,
  Switch,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  useSettingsForm,
  type SettingValues,
  type SettingsFormState,
} from "../../components/ui";
import { blockedNote } from "../../extraAddresses";
import { adminEmailGroupKinds, adminEmailGroupLabel, adminEmailGroups } from "../../labels";
import {
  adminAddressKey,
  adminAddressPartName,
  adminAddressParts,
  adminAddressReceivesOf,
  adminAddressSettings,
  newAdminAddressReceives,
} from "../../organizationAdminEmail";
import { usePagedList } from "../../usePagedList";
import { useOrgSlug } from "./useOrgSlug";

const head = [
  "Address",
  ...adminEmailGroups.map((g) => adminEmailGroupLabel[g]),
  "Last email",
  { label: "Actions", kind: "actions" as const },
];

/** What a blocked address that's now an Organization admin's own says, under its Pill. */
const adminAddressNote =
  "Gets nothing as an extra address: that Organization admin’s own choices apply.";

/**
 * The Email page's Organization admin email tab, for Organization admins
 * only: who gets the email Lookout sends every Organization admin because
 * they're one. Its one card holds each Organization admin's choices,
 * read-only, as only they change them on their own Notifications page, a
 * paged list with how many get each group; then the extra addresses,
 * mailboxes with no Lookout Account, each with a switch for each group.
 * The Email page shows it to Organization admins only, and the server
 * refuses anyone else.
 *
 * The switches are one settings form (direction.md §3, Saving settings),
 * whose Save sends a PATCH for each address that changed, then reloads
 * once. Adding and removing an address happen in their dialogs, at once,
 * and keep the other changes; an address leaves the form as its removal is
 * confirmed.
 */
export function OrganizationAdminEmailPage() {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const email = useQuery(organizationAdminEmailQuery(orgSlug));
  const e = email.data;

  // The addresses whose removal is under way, confirmed in its dialog: out
  // of the form, with any unsaved change to them, so a Save meanwhile
  // neither counts nor sends them. Back in, as saved, if it fails.
  const [removing, setRemoving] = useState<ReadonlySet<string>>(() => new Set());
  const onRemoving = useCallback((addressId: string, on: boolean) => {
    setRemoving((was) => {
      if (was.has(addressId) === on) return was;
      const next = new Set(was);
      if (on) next.add(addressId);
      else next.delete(addressId);
      return next;
    });
  }, []);
  const kept = e?.extraAddresses.filter((a) => !removing.has(a.id));

  // The addresses the save under way has saved, for the reload after: one
  // set for the form's life, added to and read only by the save.
  const [savedAddresses] = useState(() => new Set<string>());
  const form = useSettingsForm<SettingValues>({
    saved: adminAddressSettings(kept),
    parts: adminAddressParts(queryClient, orgSlug, kept, (id) => {
      savedAddresses.add(id);
    }),
    // Once, after the last request, if an address saved.
    onSettled: () => {
      if (savedAddresses.size === 0) return Promise.resolve();
      savedAddresses.clear();
      return queryClient.invalidateQueries({
        queryKey: organizationAdminEmailQuery(orgSlug).queryKey,
      });
    },
  });

  return (
    <SettingsForm form={form} label="Organization admin email">
      <Card
        region
        title="Who gets Organization admin email"
        description={
          <>
            Every Organization admin gets it unless they turn it off on their own{" "}
            <Link to="/o/$orgSlug/notifications" params={{ orgSlug }} className={linkStyles}>
              Notifications page
            </Link>
            . Extra addresses get what an Organization admin switches on, and must be in the{" "}
            <Link
              to="/o/$orgSlug/email/extra-addresses"
              params={{ orgSlug }}
              className={linkStyles}
            >
              Allowed domains
            </Link>
            .
          </>
        }
        footer={
          e && (
            <>
              <AddAddress orgSlug={orgSlug} email={e} />
              <span className="text-xs text-fg-2">
                <span className="tabular-nums">
                  {e.extraAddresses.length} of {e.extraAddressLimit}
                </span>
                . An address that’s an Organization admin’s own gets nothing here: their own choices
                apply.
              </span>
            </>
          )
        }
      >
        <AdminChoices orgSlug={orgSlug} email={e} />
        <ErrorAlert error={email.error} />
        {email.isPending && (
          <>
            <ListStatus count={undefined} noun="extra address" plural="extra addresses" />
            <Table head={head} label="Extra addresses" busy>
              <SkeletonRows columns={head.length} />
            </Table>
          </>
        )}
        {e?.extraAddresses.length === 0 && (
          <p className="text-sm text-fg-2">
            No extra addresses yet. Organization admins get what they choose without one.
          </p>
        )}
        {e && e.extraAddresses.length > 0 && (
          <>
            <ListStatus
              count={e.extraAddresses.length}
              noun="extra address"
              plural="extra addresses"
            />
            <Table head={head} label="Extra addresses" stack>
              {e.extraAddresses.map((a) => (
                <AddressRow
                  key={a.id}
                  orgSlug={orgSlug}
                  address={a}
                  form={form}
                  onRemoving={onRemoving}
                />
              ))}
            </Table>
          </>
        )}
      </Card>
    </SettingsForm>
  );
}

const choicesHead = ["Organization admin", ...adminEmailGroups.map((g) => adminEmailGroupLabel[g])];

/**
 * Each Organization admin's choices, read-only, since only they can change
 * them, on their own Notifications page: a paged list, by name, with a foot
 * of how many of the admins Lookout can email get each group, which the
 * server counts, so it's true of every page. Under 640px of its width, each
 * admin is a block, and the counts a line under the table.
 */
function AdminChoices({
  orgSlug,
  email,
}: {
  orgSlug: string;
  /** The tab's counts, once they load. */
  email: OrganizationAdminEmail | undefined;
}) {
  const me = useQuery(meQuery);
  const myId = me.data?.account.id;
  const paged = usePagedList(
    "admin-email-choices",
    (rows) => organizationAdminEmailChoicesQuery(orgSlug, rows),
    {
      items: (p) => p.choices,
      total: (p) => p.total,
      noun: { one: "Organization admin", many: "Organization admins" },
      id: (c) => c.account.id,
    },
  );
  const choices = paged.items;
  const counts =
    email &&
    adminEmailGroups.map((g) => `${String(email.receiving[g])} of ${String(email.admins)}`);
  return (
    <div className="@container mb-6">
      <ErrorAlert error={paged.query.error} />
      <ListStatus count={paged.foot.total} noun="Organization admin" loaded={paged.status} />
      <ListBody
        rows={choices}
        failed={paged.query.error != null}
        head={choicesHead}
        label="Organization admins’ choices"
        loading="Loading the Organization admins’ choices…"
        // The reader is one, so there's always a row.
        empty={null}
      >
        {(choices) => (
          <>
            <Table
              head={choicesHead}
              label="Organization admins’ choices"
              stack
              foot={
                counts && (
                  <Row className="@max-[40rem]:hidden">
                    <Cell>Receiving</Cell>
                    {counts.map((c, i) => (
                      <Cell key={adminEmailGroups[i]} className="tabular-nums">
                        {c}
                      </Cell>
                    ))}
                  </Row>
                )
              }
            >
              {choices.map((c) => (
                <ChoiceRow key={c.account.id} orgSlug={orgSlug} choice={c} myId={myId} />
              ))}
            </Table>
            {counts && (
              <p className="mt-2 text-xs text-fg-2 @min-[40rem]:hidden">
                Receiving:{" "}
                {adminEmailGroups
                  .map((g, i) => `${adminEmailGroupLabel[g]} ${counts[i] ?? ""}`)
                  .join(" · ")}
              </p>
            )}
            <ListFoot foot={paged.foot} />
          </>
        )}
      </ListBody>
    </div>
  );
}

/** One Organization admin's choices: their name, and On or Off for each group. */
function ChoiceRow({
  orgSlug,
  choice: c,
  myId,
}: {
  orgSlug: string;
  choice: OrganizationAdminEmailChoice;
  /** The reader's Account ID, to mark their own row. */
  myId: string | undefined;
}) {
  return (
    <Row>
      <Cell className="@max-[40rem]:mb-1.5">
        <Link
          to="/o/$orgSlug/members/$accountId"
          params={{ orgSlug, accountId: c.account.id }}
          className={cx(dataLinkStyles, "font-semibold [overflow-wrap:anywhere]")}
        >
          {c.account.displayName}
        </Link>
        {c.account.id === myId && <span className="ml-1.5 text-xs text-fg-3">(you)</span>}
      </Cell>
      {adminEmailGroups.map((g) => (
        <Cell key={g} className="whitespace-nowrap @max-[40rem]:mt-1">
          <span className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 @min-[40rem]:block">
            {/* On a phone, the table's headings are hidden: each value says what it's of. */}
            <span aria-hidden className="text-[13px] text-fg-2 @min-[40rem]:hidden">
              {adminEmailGroupLabel[g]}
            </span>
            {c.receives[g] ? (
              <span className="font-medium text-success-soft-fg">On</span>
            ) : (
              <span className="text-fg-3">Off</span>
            )}
          </span>
        </Cell>
      ))}
    </Row>
  );
}

/**
 * Where Organization admin email's extra addresses are listed: reloading it
 * once one is added or removed, so each is where the server puts it.
 */
function adminExtraAddresses(
  queryClient: QueryClient,
  orgSlug: string,
): ExtraAddressList<OrganizationAdminEmail, OrganizationAdminExtraAddress> {
  const queryKey = organizationAdminEmailQuery(orgSlug).queryKey;
  return {
    queryKey,
    update: (old, change) => ({ ...old, extraAddresses: change(old.extraAddresses) }),
    afterwards: () => {
      void queryClient.invalidateQueries({ queryKey });
    },
  };
}

/** Why an address gets nothing, under it, if it doesn't. */
function Blocked({ address }: { address: OrganizationAdminExtraAddress }) {
  if (address.blocked === undefined) return null;
  // Outside the Allowed domains is a problem; an admin's own address isn't,
  // as the admin gets the email as one, so it's neutral, as a Team's "Now a
  // Team member" is.
  const [tone, pill, note] =
    address.blocked === "domain"
      ? (["danger", "Blocked: domain not allowed", blockedNote] as const)
      : (["neutral", "Now an Organization admin", adminAddressNote] as const);
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px] font-normal whitespace-normal text-fg-2">
      <Pill tone={tone}>{pill}</Pill>
      {note}
    </span>
  );
}

/** When Lookout last emailed an address, or tried to. */
function LastEmail({ address }: { address: OrganizationAdminExtraAddress }) {
  const last = address.lastDelivery;
  if (last === null) return <span className="text-fg-2">Not emailed yet</span>;
  switch (last.status) {
    case "sent":
      return <Time at={last.at} />;
    case "failed":
      return <span className="text-danger">Last email failed</span>;
    case "unknown":
      return <span className="text-fg-2">Last email may not have arrived</span>;
    default:
      return <span className="text-fg-2">Sending…</span>;
  }
}

function AddressRow({
  orgSlug,
  address,
  form,
  onRemoving,
}: {
  orgSlug: string;
  address: OrganizationAdminExtraAddress;
  form: SettingsFormState;
  /** Hears its removal start, once it's confirmed, and end, whatever it did. */
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const queryClient = useQueryClient();
  const remove = useRemoveExtraAddress({
    address,
    list: adminExtraAddresses(queryClient, orgSlug),
    send: () => removeOrganizationAdminExtraAddress(orgSlug, address.id),
    gone: "It gets no more Organization admin email.",
    onRemoving,
  });
  const label = address.address;
  // What's saved, with any change over it; an address being removed is out
  // of the form, so it shows what's saved.
  const inForm = adminEmailGroups.every((g) => adminAddressKey(address.id, g) in form.values);
  const receives = inForm ? adminAddressReceivesOf(form.values, address.id) : address.receives;
  const blocked = address.blocked !== undefined;
  // Why its last Save didn't save it, under it, as the bar says too.
  const failed = form.errorOf(adminAddressPartName(label)) ?? remove.error;
  return (
    <>
      <Row>
        <Cell className="min-w-56 @max-[40rem]:mb-2">
          <span className="flex flex-col items-start gap-1">
            <span className="font-semibold [overflow-wrap:break-word]">
              <AddressText address={label} />
            </span>
            <Blocked address={address} />
          </span>
        </Cell>
        {adminEmailGroups.map((g) => (
          <Cell key={g} className="@max-[40rem]:mt-1.5">
            <span className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 @min-[40rem]:flex">
              {/* On a phone, the table's headings are hidden: each switch says what it is. */}
              <span aria-hidden className="min-w-0 text-[13px] text-fg @min-[40rem]:hidden">
                {adminEmailGroupLabel[g]}
                <small className="block text-xs text-fg-3">{adminEmailGroupKinds[g]}</small>
              </span>
              <Switch
                label={`${adminEmailGroupLabel[g]} to ${label}`}
                labelHidden
                checked={receives[g]}
                changed={form.isChanged(adminAddressKey(address.id, g))}
                // A blocked address gets nothing, so what it gets is moot
                // until it isn't blocked.
                disabled={blocked || remove.pending}
                onCheckedChange={(on) => {
                  form.set(adminAddressKey(address.id, g), on);
                }}
              />
            </span>
          </Cell>
        ))}
        <Cell className="min-w-36 whitespace-nowrap tabular-nums @max-[40rem]:mt-1 @max-[40rem]:text-[12.5px]">
          <span aria-hidden className="text-fg-2 @min-[40rem]:hidden">
            Last email:{" "}
          </span>
          <LastEmail address={address} />
        </Cell>
        <Cell className="text-right whitespace-nowrap @max-[40rem]:mt-1 @max-[40rem]:text-left">
          {remove.button(
            "It stops getting Organization admin email at once. Lookout doesn’t email it to say so.",
          )}
        </Cell>
      </Row>
      {failed && (
        <Row>
          <Cell colSpan={head.length}>
            <ErrorAlert error={failed} />
          </Cell>
        </Row>
      )}
    </>
  );
}

/**
 * Add an address, with the groups it gets: Needs attention only, to start.
 * The emails name the Organization's connections, so the dialog says who
 * will read them.
 */
function AddAddress({ orgSlug, email }: { orgSlug: string; email: OrganizationAdminEmail }) {
  const queryClient = useQueryClient();
  const [receives, setReceives] = useState<OrganizationAdminEmailReceives>(newAdminAddressReceives);
  return (
    <AddExtraAddress
      list={adminExtraAddresses(queryClient, orgSlug)}
      send={(address) => addOrganizationAdminExtraAddress(orgSlug, address, receives)}
      allowed={email.allowedDomains}
      full={email.extraAddresses.length >= email.extraAddressLimit}
      title="Add an address to Organization admin email"
      description="For a distribution list or shared mailbox with no Lookout Account. Someone who signs in should be made an Organization admin instead, so they can choose for themselves."
      mailbox="lookout-admins"
      toldAbout="Organization admin email"
      onOpen={() => {
        setReceives(newAdminAddressReceives);
      }}
    >
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-2 text-xs font-medium text-fg-2">It gets</legend>
        {adminEmailGroups.map((g) => (
          <Checkbox
            key={g}
            label={adminEmailGroupLabel[g]}
            help={adminEmailGroupKinds[g]}
            checked={receives[g]}
            onChange={(event) => {
              setReceives({ ...receives, [g]: event.target.checked });
            }}
          />
        ))}
      </fieldset>
      <Callout tone="warning">
        These emails name connections, Registered vaults, app registrations and Lookout’s errors.
        Everyone who can read this mailbox will see them.
      </Callout>
      <p className="text-xs text-fg-2">
        Lookout emails it once now, to say it was added, what it gets and that an Organization admin
        can remove it.
      </p>
    </AddExtraAddress>
  );
}
