import { useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";

/**
 * The one column every part of the shell sits in: the header, an
 * Organization's tabs and each page's content, so their edges line up. It's
 * wide enough for the master list's table.
 */
export const pageWidth = "mx-auto w-full max-w-6xl px-6";

/**
 * A row of tabs under a page's heading. Labels never wrap; when the row is
 * wider than the page, as on a narrow screen, it scrolls sideways, and the
 * edge with more tabs past it fades, so it's plain there are more.
 */
export function TabNav({ label, children }: { label: string; children: ReactNode }) {
  const ref = useRef<HTMLElement>(null);
  const [more, setMore] = useState({ before: false, after: false });
  useEffect(() => {
    const nav = ref.current;
    if (!nav) return;
    const update = () => {
      const before = nav.scrollLeft > 1;
      const after = nav.scrollLeft + nav.clientWidth < nav.scrollWidth - 1;
      setMore((m) => (m.before === before && m.after === after ? m : { before, after }));
    };
    update();
    nav.addEventListener("scroll", update, { passive: true });
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    resize?.observe(nav);
    return () => {
      nav.removeEventListener("scroll", update);
      resize?.disconnect();
    };
  }, []);
  const fade = "pointer-events-none absolute inset-y-0 w-10 from-white to-transparent";
  return (
    <div className="relative mt-4">
      <nav
        ref={ref}
        aria-label={label}
        className="flex gap-x-4 overflow-x-auto text-sm text-stone-600 [scrollbar-width:thin]"
      >
        {children}
      </nav>
      {more.before && <div aria-hidden className={`${fade} left-0 bg-gradient-to-r`} />}
      {more.after && <div aria-hidden className={`${fade} right-0 bg-gradient-to-l`} />}
    </div>
  );
}

/** One tab in a row of tabs, underlined when it's the open page. */
export const tabStyles =
  "shrink-0 whitespace-nowrap border-b-2 border-transparent pb-2 hover:text-stone-900 [&.active]:border-orange-600 [&.active]:text-stone-900";

/** The main column of a page. */
export function Page({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className={`${pageWidth} py-8`}>
      <h1 className="text-2xl font-semibold tracking-tight text-stone-900">{title}</h1>
      {children}
    </main>
  );
}

export function Section({
  title,
  description,
  children,
}: {
  title: string;
  description?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="mt-8">
      <h2 className="text-lg font-semibold text-stone-900">{title}</h2>
      {description !== undefined && <p className="mt-1 text-sm text-stone-600">{description}</p>}
      <div className="mt-4">{children}</div>
    </section>
  );
}

/** An error to show the person, with what to do about it. */
export function ErrorAlert({ error }: { error: Error | null }) {
  if (!error) return null;
  return (
    <p
      role="alert"
      className="mt-4 rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800"
    >
      {error.message}
    </p>
  );
}

export function Notice({ children }: { children: ReactNode }) {
  return (
    <p className="mt-4 rounded-md border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900">
      {children}
    </p>
  );
}

export function Loading() {
  return <p className="mt-6 text-sm text-stone-500">Loading…</p>;
}

const buttonStyles = {
  primary:
    "rounded-md bg-orange-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-orange-700 focus:ring-2 focus:ring-orange-500 focus:ring-offset-2 focus:outline-none disabled:opacity-50",
  secondary:
    "rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-700 hover:bg-stone-100 disabled:opacity-50",
  danger:
    "rounded-md border border-red-300 px-3 py-1.5 text-sm text-red-700 hover:bg-red-50 disabled:opacity-50",
};

export function Button({
  variant = "secondary",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: keyof typeof buttonStyles }) {
  return <button type="button" className={`${buttonStyles[variant]} ${className}`} {...props} />;
}

/**
 * A button for something hard to undo: the first click asks to confirm,
 * the second does it.
 */
export function ConfirmButton({
  label,
  confirmLabel,
  onConfirm,
  disabled,
}: {
  label: string;
  confirmLabel: string;
  onConfirm: () => void;
  disabled?: boolean;
}) {
  const [asking, setAsking] = useState(false);
  if (!asking) {
    return (
      <Button
        variant="danger"
        disabled={disabled}
        onClick={() => {
          setAsking(true);
        }}
      >
        {label}
      </Button>
    );
  }
  return (
    <span className="inline-flex gap-2">
      <Button
        variant="danger"
        disabled={disabled}
        onClick={() => {
          setAsking(false);
          onConfirm();
        }}
      >
        {confirmLabel}
      </Button>
      <Button
        onClick={() => {
          setAsking(false);
        }}
      >
        Cancel
      </Button>
    </span>
  );
}

export const inputStyles =
  "rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-900 focus:border-orange-500 focus:ring-1 focus:ring-orange-500 focus:outline-none";

export function Table({ head, children }: { head: string[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-sm">
        <thead className="border-b border-stone-200 text-stone-500">
          <tr>
            {head.map((h) => (
              <th key={h} scope="col" className="py-2 pr-4 font-medium">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-stone-200 text-stone-900">{children}</tbody>
      </table>
    </div>
  );
}

export function Cell({ children, className = "" }: { children?: ReactNode; className?: string }) {
  return <td className={`py-2 pr-4 align-top ${className}`}>{children}</td>;
}

export function Time({ at }: { at: string }) {
  return <time dateTime={at}>{new Date(at).toLocaleString()}</time>;
}

export function Badge({ children }: { children: ReactNode }) {
  return (
    <span className="rounded-full bg-stone-100 px-2 py-0.5 text-xs font-medium text-stone-700">
      {children}
    </span>
  );
}
