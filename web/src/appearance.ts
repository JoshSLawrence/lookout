/**
 * The Account page's Appearance card's anchor, which the Account menu's
 * Colour scheme opens: /account#appearance.
 */
export const appearanceId = "appearance";

/**
 * Scrolls the Appearance card into view and moves focus to it, so the
 * keyboard goes on from there. False when it isn't on the page, such as
 * before the Account page has rendered.
 */
export function showAppearance(): boolean {
  const card = document.getElementById(appearanceId);
  if (!card) return false;
  card.scrollIntoView({ block: "start" });
  card.focus({ preventScroll: true });
  return true;
}
