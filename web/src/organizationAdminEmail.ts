import type { QueryClient } from "@tanstack/react-query";

import type {
  OrganizationAdminEmail,
  OrganizationAdminEmailGroup,
  OrganizationAdminEmailReceives,
  OrganizationAdminExtraAddress,
} from "./api/client";
import { organizationAdminEmailQuery, setOrganizationAdminExtraAddress } from "./api/queries";
import type { SettingValues, SettingsPart } from "./components/ui";
import { adminEmailGroups } from "./labels";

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
