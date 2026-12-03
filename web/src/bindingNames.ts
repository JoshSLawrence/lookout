// How a Rotation binding is named where its vault isn't in view
// (docs/design/direction.md §3, Detail page layout): vault first, as a Key
// Vault secret's name is unique only within its vault, so four bindings can
// all be test-secret. `BindingName` (components/BindingName.tsx) draws it;
// these give the same text for an aria-label, a toast or an audit sentence.

import { vaultHost } from "./keyVaults";

/**
 * A Rotation binding as its name needs it: its Registered vault, if it's on
 * one the reader may know, else its vault URI, and its Key Vault secret's
 * name.
 */
export interface NamedBinding {
  registeredVault: { name: string } | null;
  vaultUri: string;
  keyVaultSecretName: string;
}

/** The slash between a binding's vault and its Key Vault secret's name. */
export const BINDING_SEPARATOR = " / ";

/**
 * Which vault a binding writes to, by name: its Registered vault's, or an
 * unregistered vault's host. "" when neither is known, as in an audit entry
 * written before entries recorded their vault.
 */
export function bindingVaultName(b: Pick<NamedBinding, "registeredVault" | "vaultUri">): string {
  return b.registeredVault?.name ?? (b.vaultUri ? vaultHost(b.vaultUri) : "");
}

/**
 * A binding's name in a line of text, an aria-label or a toast: "contoso-prod
 * / test-secret". With no vault known, the Key Vault secret's name alone.
 */
export function bindingLabel(b: NamedBinding): string {
  const vault = bindingVaultName(b);
  return vault ? `${vault}${BINDING_SEPARATOR}${b.keyVaultSecretName}` : b.keyVaultSecretName;
}

/**
 * The accessible name of a link to a binding whose text is its Key Vault
 * secret's name, or text, under its vault's line: that text first, as what's
 * seen starts its name, then its vault, "test-secret, contoso-dev", so a
 * list of links doesn't name two of them alike.
 */
export function bindingLinkLabel(b: NamedBinding, text = b.keyVaultSecretName): string {
  const vault = bindingVaultName(b);
  return vault ? `${text}, ${vault}` : text;
}
