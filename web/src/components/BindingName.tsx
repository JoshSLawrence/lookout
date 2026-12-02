import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import {
  BINDING_SEPARATOR,
  bindingLabel,
  bindingVaultName,
  type NamedBinding,
} from "../bindingNames";
import { Name, cx } from "./ui";

/**
 * A Rotation binding's name where its vault isn't in view, vault first
 * (docs/design/direction.md §3, Detail page layout), and the only thing that
 * draws it, so the order and the slash can't drift. `bindingLabel`
 * (bindingNames.ts) gives the same text for an aria-label or a toast.
 *
 * - **inline**, in a line of text, a dialog's `subject` or a link:
 *   "contoso-prod / test-secret", the vault (an unregistered vault's host in
 *   mono), a `--fg-3` slash, then the Key Vault secret's name in mono. It
 *   wraps as text. With `oneLine` it's one line, cut: the vault first, down
 *   to 12 characters, then the secret's name, which is what it's about,
 *   with the whole of it in its `title` while it's cut. Put it inside the
 *   link, which is what makes a cut name one click from whole, and give the
 *   link `bindingLabel` as its `aria-label`: its parts are flex items, whose
 *   spaces an accessible name can drop.
 * - **stacked**, in a table cell or a block: the vault on a 12px `--fg-2`
 *   line, one line, cut with its `title`, above children, the secret's name,
 *   which is the link to the binding's page and keeps its own rule. The
 *   vault's line has no width of its own (`contain-inline-size`), so in a
 *   table the secret's name, or the cell's `min-w-*`, sets the column's.
 *
 * With no vault known, as in an audit entry written before entries recorded
 * one, it's the secret's name alone.
 */
export function BindingName(
  props:
    | { binding: NamedBinding; form: "inline"; oneLine?: boolean; className?: string }
    | { binding: NamedBinding; form: "stacked"; children: ReactNode },
) {
  const b = props.binding;
  const vault = bindingVaultName(b);
  // An unregistered vault is named by its host, which is mono, as hosts are.
  const host = b.registeredVault === null;
  if (props.form === "stacked") {
    return (
      <>
        {vault && (
          // No width of its own, so a long vault doesn't widen a table's
          // column: it's cut to the width the secret's name gives the cell.
          <Name
            lines={1}
            className={cx("block text-xs text-fg-2 contain-inline-size", host && "font-mono")}
          >
            {vault}
          </Name>
        )}
        {props.children}
      </>
    );
  }
  const secret = <span className="font-mono">{b.keyVaultSecretName}</span>;
  if (!vault) {
    return <span className={cx(props.oneLine && "block truncate", props.className)}>{secret}</span>;
  }
  if (!props.oneLine) {
    // The spaces are text of their own, outside the slash's element: an
    // accessible name drops those at the ends of an element's text.
    return (
      <span className={props.className}>
        <span className={cx(host && "font-mono")}>{vault}</span>{" "}
        <span className="text-fg-3">{BINDING_SEPARATOR.trim()}</span> {secret}
      </span>
    );
  }
  return <OneLine binding={b} vault={vault} host={host} className={props.className} />;
}

/**
 * The width of el's text as it's laid out on one line, cut or not, or
 * undefined where it can't be measured, as in jsdom.
 */
function textWidth(el: Element | null): number | undefined {
  if (!el) return undefined;
  const range = document.createRange();
  range.selectNodeContents(el);
  if (typeof range.getBoundingClientRect !== "function") return undefined;
  const width = range.getBoundingClientRect().width;
  return width > 0 ? width : undefined;
}

/**
 * The inline form on one line, cut: a vault of 12 characters or fewer is
 * never cut, however wide its letters. A longer one gives way first, a
 * thousand times faster than the secret's name, keeping 12 characters and
 * its ellipsis (13ch), or its whole text where that's narrower, as 13
 * narrow letters can be, so its box is never wider than its text and no gap
 * opens before the slash; then the secret's name gives way. Its title is
 * the whole name while either is cut.
 */
function OneLine({
  binding: b,
  vault,
  host,
  className,
}: {
  binding: NamedBinding;
  vault: string;
  host: boolean;
  className?: string;
}) {
  const ref = useRef<HTMLSpanElement>(null);
  const vaultRef = useRef<HTMLSpanElement>(null);
  const [cut, setCut] = useState(false);
  // The vault's text width, rounded up, once it's laid out.
  const [natural, setNatural] = useState<number>();
  useLayoutEffect(() => {
    const box = ref.current;
    if (!box) return;
    const check = () => {
      const width = textWidth(vaultRef.current);
      setNatural(width === undefined ? undefined : Math.ceil(width));
      setCut([...box.children].some((part) => part.scrollWidth > part.clientWidth));
    };
    check();
    const resized = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(check);
    resized?.observe(box);
    // Text can be measured before its font arrives. jsdom has no fonts.
    if ("fonts" in document) void document.fonts.ready.then(check);
    return () => {
      resized?.disconnect();
    };
  }, [vault, b.keyVaultSecretName]);
  // Longer than 12 characters, it may be cut; until its text is measured,
  // down to 13ch.
  const long = vault.length > 12;
  return (
    <span
      ref={ref}
      title={cut ? bindingLabel(b) : undefined}
      className={cx("inline-flex max-w-full min-w-0 whitespace-pre", className)}
    >
      <span
        ref={vaultRef}
        style={
          long && natural !== undefined
            ? { minWidth: `min(13ch, ${String(natural)}px)` }
            : undefined
        }
        className={cx(
          "truncate",
          host && "font-mono",
          // 12 characters or fewer are never cut, however wide their letters.
          long ? "shrink-[1000]" : "shrink-0",
          natural === undefined && long && "min-w-[13ch]",
        )}
      >
        {vault}
      </span>
      <span className="shrink-0 text-fg-3">{BINDING_SEPARATOR}</span>
      <span className="min-w-0 truncate font-mono">{b.keyVaultSecretName}</span>
    </span>
  );
}
