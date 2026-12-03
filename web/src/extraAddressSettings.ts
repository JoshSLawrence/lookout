import {
  ApiError,
  type ExtraAddressSettings,
  type OrganizationDigestExtra,
  type OrganizationDigestExtraVersion,
} from "./api/client";
import type { SettingValues } from "./components/ui";

/**
 * The settings of Email › Extra addresses, by their keys in its one form
 * (direction.md §3, Saving settings): the Allowed domains, Any domain and
 * the Notification contact, which are one resource with a version, and
 * each Organization digest extra address's version.
 */
export const settingsKeys = {
  anyDomain: "anyDomain",
  domains: "domains",
  contact: "notificationContact",
} as const;

/** An extra address's version, by its key in the form. */
export function versionKey(addressId: string): string {
  return `version.${addressId}`;
}

/** The Allowed domains' part's name, after "The", in the bar. */
export const settingsPartName = "Allowed domains and the Notification contact";

/** An address's version's part's name, after "The": "version for it-leadership@contoso.example". */
export function versionPartName(address: string): string {
  return `version for ${address}`;
}

/** What's saved of the Allowed domains and the Notification contact, for the form. */
export function settingsValues(s: ExtraAddressSettings | undefined): SettingValues {
  const k = settingsKeys;
  return {
    [k.anyDomain]: s?.anyDomain,
    [k.domains]: s?.domains,
    // None is empty, as the field shows it.
    [k.contact]: s === undefined ? undefined : (s.notificationContact ?? ""),
  };
}

/** What's saved of each extra address's version, for the form. */
export function versionValues(
  addresses: OrganizationDigestExtra["addresses"] | undefined,
): SettingValues {
  const values: SettingValues = {};
  for (const a of addresses ?? []) values[versionKey(a.id)] = a.version;
  return values;
}

/** What the form's values say of the Allowed domains and the Notification contact. */
export function settingsOf(values: SettingValues): {
  anyDomain: boolean;
  domains: string[];
  notificationContact: string;
} {
  const k = settingsKeys;
  return {
    anyDomain: values[k.anyDomain] === true,
    domains: (values[k.domains] as string[] | undefined) ?? [],
    // As the API trims it; empty is none.
    notificationContact: ((values[k.contact] as string | undefined) ?? "").trim(),
  };
}

/** What the form's values say an address's version is. */
export function versionOf(
  values: SettingValues,
  addressId: string,
): OrganizationDigestExtraVersion {
  return values[versionKey(addressId)] === "admin" ? "admin" : "member";
}

/** Whether two lists of domains allow the same, whatever their order. */
export function sameDomains(a: string[], b: string[]): boolean {
  const sorted = (list: string[]) => JSON.stringify(list.toSorted());
  return sorted(a) === sorted(b);
}

/** Whether two Notification contacts are the same, as the API trims them. */
export function sameContact(a: string, b: string): boolean {
  return a.trim() === b.trim();
}

/**
 * What the change from saved to values narrows: the domains it stops
 * allowing, and whether it turns Any domain off. Nothing, if Any domain
 * ends on, as then every domain is allowed.
 */
export function narrowing(
  saved: ExtraAddressSettings,
  values: SettingValues,
): { anyOff: boolean; removed: string[] } {
  const next = settingsOf(values);
  if (next.anyDomain) return { anyOff: false, removed: [] };
  return {
    anyOff: saved.anyDomain,
    removed: saved.domains.filter((d) => !next.domains.includes(d)),
  };
}

/** Whether the change from saved to values may block an extra address, so needs a dry run first. */
export function narrows(saved: ExtraAddressSettings, values: SettingValues): boolean {
  const { anyOff, removed } = narrowing(saved, values);
  return anyOff || removed.length > 0;
}

/** "fabrikam.example", "fabrikam.example and tailspin.example", "4 domains". */
function domainsNamed(domains: string[]): string {
  if (domains.length > 3) return `${String(domains.length)} domains`;
  if (domains.length <= 1) return domains.join("");
  return `${domains.slice(0, -1).join(", ")} and ${String(domains.at(-1))}`;
}

/**
 * What the question before a save that blocks extra addresses asks, naming
 * what narrows: "Remove fabrikam.example?", "Turn off Any domain?", "Turn
 * off Any domain and remove 4 domains?".
 */
export function narrowingTitle(saved: ExtraAddressSettings, values: SettingValues): string {
  const { anyOff, removed } = narrowing(saved, values);
  const named = domainsNamed(removed);
  if (anyOff)
    return removed.length > 0 ? `Turn off Any domain and remove ${named}?` : "Turn off Any domain?";
  return `Remove ${named}?`;
}

/**
 * What the bar adds once a save has blocked extra addresses: "3 extra
 * addresses now get nothing until their domains are allowed again."
 */
export function savedBlockedNote(n: number): string | null {
  if (n <= 0) return null;
  return n === 1
    ? "1 extra address now gets nothing until its domain is allowed again."
    : `${extraAddresses(n)} now get nothing until their domains are allowed again.`;
}

/** "1 extra address", "3 extra addresses". */
export function extraAddresses(n: number): string {
  return n === 1 ? "1 extra address" : `${String(n)} extra addresses`;
}

/**
 * Whether err says another Organization admin changed the Allowed domains
 * or the Notification contact since they were read.
 */
export function settingsChanged(err: unknown): boolean {
  return err instanceof ApiError && err.code === "settings_changed";
}

/** Whether err is the API refusing the Notification contact, which its field shows. */
export function contactRefused(err: Error | null): err is ApiError {
  return err instanceof ApiError && err.code === "invalid_address";
}

/** "a", "a or b", "a, b or c": the addresses a warning names. */
export function orList(items: string[]): string {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(", ")} or ${String(items.at(-1))}`;
}
