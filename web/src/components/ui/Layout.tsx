import { Fragment, use, type ReactNode } from "react";

import { describeAgo } from "../../labels";
import { ErrorAlert } from "./Callout";
import { PageErrorContext } from "./pageError";
import { cx, pageWidth } from "./styles";

/**
 * The top of a page: its title and pills, a description beneath, and the
 * page's one action group on the right. On a phone the actions wrap under
 * the title, with the primary stretched. Leading, such as a person's
 * Avatar, sits before the title and description, centred beside them.
 *
 * The title wraps and is never cut. `identifier` is for a title that's an
 * identifier with no spaces, such as a Key Vault secret's name, which can be
 * 127 characters: it breaks anywhere, and is 18px rather than 22px under
 * 640px, so on a phone it takes fewer lines.
 */
export function PageHeader({
  title,
  identifier = false,
  pills,
  description,
  actions,
  leading,
  className,
}: {
  title: ReactNode;
  identifier?: boolean;
  pills?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  leading?: ReactNode;
  className?: string;
}) {
  const heading = (
    <>
      <div className="flex flex-wrap items-center gap-2.5">
        <h1
          className={cx(
            "text-title",
            identifier && "min-w-0 [overflow-wrap:anywhere] max-[640px]:text-lg/6",
          )}
        >
          {title}
        </h1>
        {pills}
      </div>
      {description !== undefined && <p className="mt-1.5 max-w-[70ch] text-fg-2">{description}</p>}
    </>
  );
  const pageError = use(PageErrorContext);
  const header = (
    <header className={cx("mb-5 flex flex-wrap items-start gap-x-6 gap-y-3", className)}>
      {leading === undefined ? (
        <div className="min-w-0 flex-[1_1_320px]">{heading}</div>
      ) : (
        <div className="flex min-w-0 flex-[1_1_320px] items-center gap-3.5">
          {leading}
          <div className="min-w-0">{heading}</div>
        </div>
      )}
      {actions !== undefined && (
        // A TabbedPage's slot, while no tab fills it, takes no room on a phone.
        <div className="flex flex-wrap items-center gap-2 has-[>[data-action-slot]:only-child:empty]:hidden max-[860px]:w-full max-[860px]:[&_[data-variant=primary]]:flex-1">
          {actions}
        </div>
      )}
    </header>
  );
  if (!pageError) return header;
  return (
    <>
      {header}
      <div className="mb-5">
        <ErrorAlert error={pageError} />
      </div>
    </>
  );
}

/**
 * A titled part of a page, with an optional description and actions. When
 * its content is hidden, such as a collapsed disclosure, the header leaves
 * no gap under it.
 */
export function Section({
  title,
  description,
  actions,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section className={cx("mt-7", className)}>
      <div className="mb-2.5 [&:has(+[hidden])]:mb-0">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <h2 className="text-heading">{title}</h2>
          {actions !== undefined && <div className="ml-auto flex gap-2">{actions}</div>}
        </div>
        {description !== undefined && (
          <p className="mt-1 max-w-[72ch] text-sm text-fg-2">{description}</p>
        )}
      </div>
      {children}
    </section>
  );
}

/** The main column of a page, with its title. */
export function Page({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className={`${pageWidth} py-8`}>
      <h1 className="text-title">{title}</h1>
      {children}
    </main>
  );
}

export interface Definition {
  term: ReactNode;
  detail: ReactNode;
}

/**
 * Terms and their details, such as an object's properties. grid puts each
 * term beside its detail; stack, for a narrow rail, puts it above.
 */
export function DefinitionList({
  items,
  layout = "grid",
  className,
}: {
  /** Each row, in order. A null one isn't shown, and keeps its place: the rows after it stay mounted as it comes and goes. */
  items: (Definition | null)[];
  layout?: "grid" | "stack";
  className?: string;
}) {
  return (
    <dl
      className={cx(
        "m-0 grid text-[13.5px]",
        layout === "grid"
          ? "grid-cols-[max-content_minmax(0,1fr)] gap-x-5 gap-y-2"
          : "grid-cols-1 gap-2.5",
        className,
      )}
    >
      {items.map(
        (item, i) =>
          item && (
            <Fragment key={i}>
              <dt
                className={cx(
                  "text-fg-3",
                  layout === "grid"
                    ? "whitespace-nowrap"
                    : "-mb-1.5 text-[11.5px] tracking-[0.05em] uppercase",
                )}
              >
                {item.term}
              </dt>
              <dd className="m-0 min-w-0 [overflow-wrap:anywhere]">{item.detail}</dd>
            </Fragment>
          ),
      )}
    </dl>
  );
}

const shortDate = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const dateOnlyFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });
const timeOfDay = new Intl.DateTimeFormat(undefined, { timeStyle: "short" });
const fullDate = new Intl.DateTimeFormat(undefined, { dateStyle: "full", timeStyle: "long" });

/**
 * at in timeZone, as shortDate does it, followed by the zone's short name,
 * such as "23 Nov 2026, 08:00 GMT". Intl won't take timeZoneName with
 * dateStyle and timeStyle, so the name comes from a formatter of its own.
 */
function inZone(date: Date, timeZone: string): string {
  const when = new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone,
  }).format(date);
  const zone = new Intl.DateTimeFormat(undefined, { timeZone, timeZoneName: "short" })
    .formatToParts(date)
    .find((p) => p.type === "timeZoneName")?.value;
  return zone === undefined ? when : `${when} ${zone}`;
}

/**
 * A moment, in the browser's locale and time zone, such as 16 Nov 2026,
 * 09:46: the full timestamp on hover, and the ISO value for machines. With
 * timeZone, it's in that IANA time zone instead, and names it, such as
 * 23 Nov 2026, 08:00 GMT, so it reads beside a schedule set in that zone;
 * the hover still says it in the browser's. With timeOnly, it's the time of
 * day, such as 09:46, for a moment within minutes of one beside it. With
 * dateOnly, it's the date, such as 16 Nov 2026, where there's no room for the
 * time, which the page behind it has. With ago,
 * it's how long ago it was, such as 2 h ago, for something that's soon out of
 * date.
 */
export function Time({
  at,
  timeOnly = false,
  dateOnly = false,
  ago = false,
  timeZone,
  className,
}: {
  at: string;
  timeOnly?: boolean;
  dateOnly?: boolean;
  ago?: boolean;
  /** An IANA time zone to show it in, such as a digest's. */
  timeZone?: string;
  className?: string;
}) {
  const date = new Date(at);
  return (
    <time
      dateTime={at}
      title={fullDate.format(date)}
      data-shows={timeOnly ? "time" : dateOnly ? "date" : undefined}
      className={className}
    >
      {ago
        ? describeAgo(at)
        : timeOnly
          ? timeOfDay.format(date)
          : dateOnly
            ? dateOnlyFormat.format(date)
            : timeZone === undefined
              ? shortDate.format(date)
              : inZone(date, timeZone)}
    </time>
  );
}
