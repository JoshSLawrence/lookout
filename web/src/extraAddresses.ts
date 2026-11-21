import type { ExtraAddressAllowedDomains } from "./api/client";

/**
 * Extra addresses' Allowed domains, as the server checks them: the part of
 * an address after its last @, ignoring case, must be exactly one of the
 * domains, unless any domain is allowed. There are no wildcards: a
 * subdomain is a domain of its own. The server checks again, and has the
 * last word.
 */

/** The domain of an address: the part after its last @, lower-cased. */
export function domainOf(address: string): string {
  const a = address.trim().toLowerCase();
  return a.slice(a.lastIndexOf("@") + 1);
}

/** Whether no extra address may be added: no domains, and not any domain. */
export function noneAllowed(allowed: ExtraAddressAllowedDomains): boolean {
  return !allowed.anyDomain && allowed.domains.length === 0;
}

/** Whether address is in one of the Allowed domains. */
export function domainAllowed(allowed: ExtraAddressAllowedDomains, address: string): boolean {
  return allowed.anyDomain || allowed.domains.includes(domainOf(address));
}

/** The domains as a sentence: "a", "a or b", "a, b or c". */
function either(domains: string[]): string {
  if (domains.length <= 1) return domains.join("");
  return `${domains.slice(0, -1).join(", ")} or ${domains.at(-1) ?? ""}`;
}

/** Where an extra address may be, as the add dialogs' help says it. */
export function allowedHelp(allowed: ExtraAddressAllowedDomains): string | undefined {
  if (allowed.anyDomain) return undefined;
  if (allowed.domains.length === 0) return undefined;
  return `Must be at ${either(allowed.domains)}. Organization admins choose the allowed domains.`;
}

/** Why address can't be added for its domain, or undefined if it can. */
export function domainProblem(
  allowed: ExtraAddressAllowedDomains,
  address: string,
): string | undefined {
  if (!asciiOnly.test(domainOf(address))) return asciiForm;
  if (domainAllowed(allowed, address)) return undefined;
  return `${domainOf(address)} isn’t an allowed domain. Ask an Organization admin to add it under Administration › Email.`;
}

/** Printable ASCII, and nothing else. */
const asciiOnly = /^[!-~]*$/;

/**
 * What to do about a domain that isn't in ASCII: Lookout takes only its
 * ASCII form, as Unicode case-folding and IDNA disagree on some letters.
 */
export const asciiForm =
  "Use the domain’s ASCII form, such as xn--bcher-kva.example for bücher.example: Lookout takes only plain letters, digits, hyphens and dots after the @.";

/**
 * A domain as typed, trimmed and lower-cased without a leading @, or why it
 * isn't one: ASCII letters, digits and hyphens in dot-separated labels,
 * none starting or ending with a hyphen, as the server checks it.
 */
export function cleanDomain(raw: string): { domain: string } | { problem: string } {
  const t = raw.trim().replace(/^@/, "");
  if (!asciiOnly.test(t.replaceAll(" ", ""))) return { problem: asciiForm };
  const d = t.toLowerCase();
  if (d === "") return { problem: "Enter a domain, such as contoso.example." };
  if (d.includes("@")) {
    return { problem: "Enter only the part of the address after the @, such as contoso.example." };
  }
  if (d.includes("*")) {
    return {
      problem:
        "Lookout matches domains exactly, with no wildcards: add each subdomain as its own domain.",
    };
  }
  const label = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
  if (d.length > 253 || !d.split(".").every((l) => label.test(l))) {
    return { problem: `“${raw.trim()}” isn’t a domain, such as contoso.example.` };
  }
  return { domain: d };
}

/** What a blocked row says it gets: nothing, and why. */
export const blockedNote =
  "Gets nothing: its domain isn’t one of the allowed domains, which Organization admins choose under Administration › Email.";

/** What the add buttons say when no domain is allowed yet. */
export const noDomainsNote =
  "No domain is allowed for extra addresses yet. An Organization admin chooses them under Administration › Email.";
