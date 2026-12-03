import type { QueryClient } from "@tanstack/react-query";

import type {
  MyOrganizationAdminEmail,
  OrganizationAdminEmail,
  OrganizationAdminEmailGroup,
  OrganizationAdminEmailReceives,
  OrganizationAdminExtraAddress,
} from "./api/client";
import {
  myOrganizationAdminEmailQuery,
  organizationAdminEmailQuery,
  setMyOrganizationAdminEmail,
  setOrganizationAdminExtraAddress,
} from "./api/queries";
import type { SettingValues, SettingsPart } from "./components/ui";
import { adminEmailGroups } from "./labels";
import type { StopSearch } from "./teamEmailStop";

// The Notifications page's As an Organization admin card: the signed-in
// Organization admin's own choices, as settings of the page's form, and
// the email footer's stop link for them.

/** One group of what the signed-in Organization admin gets, by its key in the form. */
export function myAdminEmailKey(group: OrganizationAdminEmailGroup): string {
  return `myAdminEmail.${group}`;
}

/** What the Organization admin gets, as saved, for the form: unset until it loads. */
export function myAdminEmailSettings(mine: MyOrganizationAdminEmail | undefined): SettingValues {
  const values: SettingValues = {};
  for (const g of adminEmailGroups) values[myAdminEmailKey(g)] = mine?.receives[g];
  return values;
}

/** What the form's values say the Organization admin gets. */
export function myAdminReceivesOf(values: SettingValues): OrganizationAdminEmailReceives {
  return {
    routine: values[myAdminEmailKey("routine")] === true,
    attention: values[myAdminEmailKey("attention")] === true,
    claimRequests: values[myAdminEmailKey("claimRequests")] === true,
  };
}

/** The Organization admin's choices as a part of the form, after "The". */
export const myAdminEmailPartName = "Organization admin email you get";

/**
 * The Organization admin's own choices, as a part of the Notifications
 * page's form: one PUT of all three groups if any changed, whose answer is
 * what's saved. onSaved hears that it saved, for the reload after.
 */
export function myAdminEmailPart(
  orgSlug: string,
  onSaved?: () => void,
): SettingsPart<SettingValues> {
  return {
    name: myAdminEmailPartName,
    subject: "What you get as an Organization admin",
    keys: adminEmailGroups.map(myAdminEmailKey),
    queryKey: myOrganizationAdminEmailQuery(orgSlug).queryKey,
    save: async (values) => {
      const saved = await setMyOrganizationAdminEmail(orgSlug, myAdminReceivesOf(values));
      onSaved?.();
      return saved;
    },
  };
}

/** Each group as an Organization admin's stop link names it, as the server stores it. */
const stopGroups: Record<string, OrganizationAdminEmailGroup> = {
  routine: "routine",
  attention: "attention",
  claim_requests: "claimRequests",
};

/** What the page does with an Organization admin's stop link. */
export type AdminStopOutcome =
  /** Ask to confirm turning group off. */
  | { kind: "confirm"; group: OrganizationAdminEmailGroup }
  /** It's off already. */
  | { kind: "already-off"; group: OrganizationAdminEmailGroup }
  /** The reader isn't an Organization admin here. */
  | { kind: "not-admin" }
  /** The link's group isn't one Lookout makes. */
  | { kind: "invalid" };

/**
 * What an Organization admin's stop link asks, given what the reader gets
 * as an Organization admin, as saved, or null if they aren't one.
 */
export function adminStopOutcome(
  search: StopSearch,
  receives: OrganizationAdminEmailReceives | null,
): AdminStopOutcome {
  const stop = search.stop;
  // Only the link's own names: not a name every object has, such as toString.
  const group =
    stop !== undefined && Object.hasOwn(stopGroups, stop) ? stopGroups[stop] : undefined;
  if (group === undefined) return { kind: "invalid" };
  if (receives === null) return { kind: "not-admin" };
  if (!receives[group]) return { kind: "already-off", group };
  return { kind: "confirm", group };
}

// The settings form of the Email page's Organization admin email tab
// (direction.md §3, Saving settings): each extra address's switches, by
// their keys, and the parts one Save sends, a PATCH for each address.

/** One group of what an extra address gets, by its key in the form. */
export function adminAddressKey(addressId: string, group: OrganizationAdminEmailGroup): string {
  return `adminExtraAddress.${addressId}.${group}`;
}

/** What each extra address gets, as saved, for the form: by adminAddressKey. */
export function adminAddressSettings(
  addresses: readonly OrganizationAdminExtraAddress[] | undefined,
): SettingValues {
  const values: SettingValues = {};
  for (const a of addresses ?? []) {
    for (const g of adminEmailGroups) values[adminAddressKey(a.id, g)] = a.receives[g];
  }
  return values;
}

/** What the form's values say an extra address gets. */
export function adminAddressReceivesOf(
  values: SettingValues,
  addressId: string,
): OrganizationAdminEmailReceives {
  return {
    routine: values[adminAddressKey(addressId, "routine")] === true,
    attention: values[adminAddressKey(addressId, "attention")] === true,
    claimRequests: values[adminAddressKey(addressId, "claimRequests")] === true,
  };
}

/** An extra address's part's name: "what lookout-admins@contoso.example gets". */
export function adminAddressPartName(address: string): string {
  return `what ${address} gets`;
}

/** What a new extra address gets, unless it's chosen otherwise as it's added: Needs attention. */
export const newAdminAddressReceives: OrganizationAdminEmailReceives = {
  routine: false,
  attention: true,
  claimRequests: false,
};

/**
 * Each extra address, as a part of the tab's form: a PATCH of all three
 * groups for each address that changed. Its answer is that address, so the
 * part writes it into the list itself, cancelling any load of it first, as
 * the form does for a part's own query: a load from before the save,
 * landing between two addresses' answers, would put back the first.
 * onSaved hears each address that saved, for the reload after.
 */
export function adminAddressParts(
  queryClient: QueryClient,
  orgSlug: string,
  addresses: readonly OrganizationAdminExtraAddress[] | undefined,
  onSaved?: (addressId: string) => void,
): SettingsPart<SettingValues>[] {
  const key = organizationAdminEmailQuery(orgSlug).queryKey;
  return (addresses ?? []).map(({ id, address }) => ({
    name: adminAddressPartName(address),
    subject: `What ${address} gets`,
    keys: adminEmailGroups.map((g) => adminAddressKey(id, g)),
    queryKey: key,
    save: async (values) => {
      const saved = await setOrganizationAdminExtraAddress(
        orgSlug,
        id,
        adminAddressReceivesOf(values, id),
      );
      onSaved?.(id);
      await queryClient.cancelQueries({ queryKey: key, exact: true });
      queryClient.setQueryData<OrganizationAdminEmail>(
        key,
        (old) =>
          old && {
            ...old,
            extraAddresses: old.extraAddresses.map((x) => (x.id === id ? saved : x)),
          },
      );
      // Written already: the form writes a whole query's answer, not an address's.
      return undefined;
    },
  }));
}
