import { useQuery } from "@tanstack/react-query";
import { Link, useParams, type LinkProps } from "@tanstack/react-router";
import {
  Bell,
  Building,
  Building2,
  Check,
  ChevronsUpDown,
  EllipsisVertical,
  Inbox,
  KeyRound,
  LayoutDashboard,
  LogOut,
  Mail,
  MailCheck,
  Monitor,
  Moon,
  ScrollText,
  Send,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  User,
  Users,
  type LucideIcon,
} from "lucide-react";
import { useId, type ReactNode } from "react";

import type { Role } from "../api/client";
import { claimRequestsQuery, meQuery, membershipRequestsQuery, orgQuery } from "../api/queries";
import { roleLabel } from "../labels";
import { toDecideCount } from "../requests";
import { themeChoices, useTheme, type ThemeChoice } from "../theme";
import {
  Button,
  DropdownMenu,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  cx,
} from "./ui";

const navItem = cx(
  "flex items-center gap-2.5 rounded-sm px-2.5 py-[7px] text-[13.5px] font-medium text-fg-2",
  "transition-colors duration-[120ms] ease-out hover:bg-surface-2 hover:text-fg",
  "aria-[current=page]:bg-accent-soft aria-[current=page]:text-accent-soft-fg",
);

const groupLabel =
  "px-2.5 pt-1.5 pb-1 text-[11px] font-semibold tracking-[0.06em] text-fg-3 uppercase";

/** One page in the sidebar: an icon and its name. */
function NavItem({
  icon: Icon,
  children,
  ...link
}: LinkProps & { icon: LucideIcon; children: ReactNode; "aria-label"?: string }) {
  return (
    <li>
      <Link {...link} className={navItem}>
        <Icon aria-hidden size={16} className="shrink-0 opacity-85" />
        {children}
      </Link>
    </li>
  );
}

/** A group of pages under a label, such as Administration. */
function NavGroup({ label, children }: { label?: string; children: ReactNode }) {
  const id = useId();
  return (
    <div className="mt-2.5 first:mt-0">
      {label !== undefined && (
        <div className={groupLabel} id={id}>
          {label}
        </div>
      )}
      <ul className="flex flex-col gap-px" aria-labelledby={label === undefined ? undefined : id}>
        {children}
      </ul>
    </div>
  );
}

/** The Organization the sidebar is for: the one in the URL, or else the Default Organization. */
function useCurrentOrganization(): { slug: string; name: string; role: Role } | undefined {
  const me = useQuery(meQuery);
  const { orgSlug } = useParams({ strict: false });
  // The Organization's own record is the freshest, as the Account can lag
  // behind a role change or a new Organization.
  const org = useQuery({ ...orgQuery(orgSlug ?? ""), enabled: orgSlug !== undefined });
  const slug = orgSlug ?? me.data?.defaultOrganizationSlug ?? undefined;
  if (slug === undefined) return undefined;
  if (orgSlug !== undefined && org.data) return org.data;
  return me.data?.organizations.find((o) => o.slug === slug);
}

/**
 * The sidebar: the brand, the Organization switcher, the pages in groups
 * (Organization; Administration, for Organization admins; Platform, for
 * Platform operators) and the signed-in Account with its menu. The shell
 * shows it beside the page, or in the drawer on a phone.
 */
export function Sidebar({ onSignOut, signingOut }: { onSignOut: () => void; signingOut: boolean }) {
  const me = useQuery(meQuery);
  const org = useCurrentOrganization();

  return (
    <nav aria-label="Main" className="flex h-full flex-col overflow-y-auto bg-surface p-3">
      <Link
        to="/"
        className="flex items-center gap-2.5 rounded-sm px-2 pt-1.5 pb-3.5 text-[15px] font-semibold tracking-[-0.01em] text-fg"
      >
        <img src="/favicon.svg" alt="" width={26} height={26} className="rounded-[7px] shadow-sm" />
        Lookout
      </Link>

      <OrganizationSwitcher current={org} />

      {org && (
        <nav aria-label="Organization">
          <NavGroup>
            <NavItem
              to="/o/$orgSlug"
              params={{ orgSlug: org.slug }}
              activeOptions={{ exact: true }}
              icon={LayoutDashboard}
            >
              Overview
            </NavItem>
            <NavItem
              to="/o/$orgSlug/app-registrations"
              params={{ orgSlug: org.slug }}
              icon={KeyRound}
            >
              App registrations
            </NavItem>
            <NavItem to="/o/$orgSlug/teams" params={{ orgSlug: org.slug }} icon={Users}>
              Teams
            </NavItem>
            <RequestsItem orgSlug={org.slug} />
            {/* The member directory is for Organization admins (ADR-0012). */}
            {org.role === "admin" && (
              <NavItem to="/o/$orgSlug/members" params={{ orgSlug: org.slug }} icon={User}>
                Members
              </NavItem>
            )}
            <NavItem to="/o/$orgSlug/subscriptions" params={{ orgSlug: org.slug }} icon={Bell}>
              Subscriptions
            </NavItem>
          </NavGroup>
          {org.role === "admin" && <AdministrationGroup orgSlug={org.slug} />}
        </nav>
      )}

      {me.data?.isPlatformOperator && (
        <nav aria-label="Platform">
          <NavGroup label="Platform">
            <NavItem to="/platform" activeOptions={{ exact: true }} icon={Building}>
              Organizations
            </NavItem>
            <NavItem to="/platform/operators" icon={ShieldCheck}>
              Platform operators
            </NavItem>
            <NavItem to="/platform/audit" icon={ScrollText}>
              Audit log
            </NavItem>
          </NavGroup>
        </nav>
      )}

      <AccountFooter onSignOut={onSignOut} signingOut={signingOut} />
    </nav>
  );
}

/**
 * Requests, counting the pending ones the Account may decide, as the API
 * says, so the count shows only when there's something to do.
 */
function RequestsItem({ orgSlug }: { orgSlug: string }) {
  const claims = useQuery(claimRequestsQuery(orgSlug, "pending"));
  const memberships = useQuery(membershipRequestsQuery(orgSlug, "pending"));
  const count = toDecideCount(claims.data, memberships.data);
  return (
    <NavItem
      to="/o/$orgSlug/requests"
      params={{ orgSlug }}
      icon={Inbox}
      // It starts with the visible text, "Requests 1". The space between
      // them shows nowhere, but keeps them two words for checks of that.
      aria-label={count > 0 ? `Requests, ${String(count)} to decide` : undefined}
    >
      Requests
      {count > 0 && (
        <>
          {" "}
          <span className="ml-auto min-w-[18px] rounded-pill bg-accent px-1.5 text-center text-[11px] leading-[18px] font-semibold text-accent-fg tabular-nums">
            {count}
          </span>
        </>
      )}
    </NavItem>
  );
}

/** The pages only Organization admins have. */
function AdministrationGroup({ orgSlug }: { orgSlug: string }) {
  return (
    <NavGroup label="Administration">
      <NavItem to="/o/$orgSlug/invitations" params={{ orgSlug }} icon={Mail}>
        Invitations
      </NavItem>
      <NavItem to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} icon={Building2}>
        Entra tenants
      </NavItem>
      <NavItem to="/o/$orgSlug/defaults" params={{ orgSlug }} icon={SlidersHorizontal}>
        Defaults
      </NavItem>
      <NavItem to="/o/$orgSlug/mail" params={{ orgSlug }} icon={Send}>
        Mail connection
      </NavItem>
      <NavItem to="/o/$orgSlug/deliveries" params={{ orgSlug }} icon={MailCheck}>
        Email deliveries
      </NavItem>
      <NavItem to="/o/$orgSlug/audit" params={{ orgSlug }} icon={ScrollText}>
        Audit log
      </NavItem>
    </NavGroup>
  );
}

/** The first letter of each of the first two words, such as AO for Avery Operator. */
function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((word) => word[0]?.toUpperCase() ?? "")
    .join("");
}

/**
 * Moves between the Account's Organizations. It shows the Organization the
 * sidebar is for, and the Account's role in it.
 */
function OrganizationSwitcher({ current }: { current: ReturnType<typeof useCurrentOrganization> }) {
  const me = useQuery(meQuery);
  const orgs = me.data?.organizations ?? [];
  if (orgs.length === 0 && !current) return null;

  return (
    <div className="mb-3">
      <DropdownMenu
        label="Organizations"
        className="max-h-(--radix-dropdown-menu-content-available-height) w-(--radix-dropdown-menu-trigger-width) overflow-y-auto"
        trigger={
          <button
            type="button"
            // Its visible text first, then what it does: "Contoso,
            // Organization admin. Switch Organization".
            aria-label={
              current
                ? `${current.name}, ${roleLabel[current.role]}. Switch Organization`
                : "Choose an Organization"
            }
            className="flex w-full cursor-pointer items-center gap-2 rounded-md border border-border bg-surface-2 px-2.5 py-2 text-left transition-colors duration-[120ms] ease-out hover:border-border-strong hover:bg-surface-3"
          >
            {/* The initial is drawn by CSS, so it isn't text the name must contain. */}
            <span
              aria-hidden
              data-initial={current ? initials(current.name).slice(0, 1) : "?"}
              className="grid size-6 shrink-0 place-items-center rounded-sm bg-accent-soft text-[11px] font-bold text-accent-soft-fg before:content-[attr(data-initial)]"
            />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[13px] font-semibold text-fg">
                {current ? current.name : "Choose an Organization"}
              </span>{" "}
              {current && (
                <span className="block text-[11.5px] text-fg-3">{roleLabel[current.role]}</span>
              )}
            </span>
            <ChevronsUpDown aria-hidden size={14} className="shrink-0 text-fg-3" />
          </button>
        }
      >
        <DropdownMenuLabel>Your Organizations</DropdownMenuLabel>
        {orgs.map((o) => (
          <DropdownMenuItem key={o.slug} asChild>
            <Link
              to="/o/$orgSlug"
              params={{ orgSlug: o.slug }}
              // Only its Overview is the open page; elsewhere it's the open
              // Organization.
              activeOptions={{ exact: true }}
              aria-current={o.slug === current?.slug ? "true" : undefined}
            >
              <span className="min-w-0 flex-1 truncate">{o.name}</span>
              {o.slug === current?.slug && (
                <Check aria-hidden size={15} className="shrink-0 text-fg-2" />
              )}
            </Link>
          </DropdownMenuItem>
        ))}
      </DropdownMenu>
    </div>
  );
}

const themeLabels: Record<ThemeChoice, string> = { system: "System", light: "Light", dark: "Dark" };
const themeIcons: Record<ThemeChoice, LucideIcon> = { system: Monitor, light: Sun, dark: Moon };

/** The signed-in Account, and its menu: Account, the theme and Sign out. */
function AccountFooter({ onSignOut, signingOut }: { onSignOut: () => void; signingOut: boolean }) {
  const me = useQuery(meQuery);
  const { choice, setChoice } = useTheme();
  const account = me.data?.account;
  if (!account) return null;
  const detail = account.email ?? account.username ?? account.upn;

  return (
    <div className="mt-auto flex items-center gap-2.5 border-t border-border pt-3">
      <span
        aria-hidden
        className="grid size-[30px] shrink-0 place-items-center rounded-full bg-info-soft text-xs font-semibold text-info-soft-fg"
      >
        {initials(account.displayName)}
      </span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13px] font-semibold text-fg">
          {account.displayName}
        </span>
        {detail && <span className="block truncate text-[11.5px] text-fg-3">{detail}</span>}
      </span>
      <DropdownMenu
        label="Account"
        align="end"
        trigger={
          <Button variant="ghost" size="sm" icon={EllipsisVertical} aria-label="Account menu" />
        }
      >
        <DropdownMenuItem asChild>
          <Link to="/account">
            <User aria-hidden size={15} className="shrink-0 text-fg-3" />
            Account
          </Link>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>Theme</DropdownMenuLabel>
        <DropdownMenuRadioGroup
          label="Theme"
          value={choice}
          onValueChange={(value) => {
            setChoice(value as ThemeChoice);
          }}
        >
          {themeChoices.map((c) => (
            <DropdownMenuRadioItem key={c} value={c} icon={themeIcons[c]}>
              {themeLabels[c]}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem icon={LogOut} disabled={signingOut} onSelect={onSignOut}>
          Sign out
        </DropdownMenuItem>
      </DropdownMenu>
    </div>
  );
}
