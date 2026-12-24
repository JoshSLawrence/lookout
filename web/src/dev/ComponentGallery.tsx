import {
  Bell,
  BookOpen,
  Bug,
  CircleQuestionMark,
  Inbox,
  LogOut,
  Palette,
  Plus,
  RefreshCw,
  SearchX,
  Trash2,
  User,
} from "lucide-react";
import { Fragment, useState, type ReactNode } from "react";

import { BindingName } from "../components/BindingName";
import { PaletteToggle, ThemeToggle } from "../components/ThemeToggle";
import {
  ActionGroup,
  Avatar,
  Breadcrumb,
  Button,
  Callout,
  Card,
  Cell,
  Checkbox,
  DaysSetting,
  Setting,
  Chip,
  ConfirmDialog,
  DefinitionList,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuExternalLink,
  DropdownMenuItem,
  DropdownMenuItemEnd,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuText,
  EmptyState,
  Expander,
  Field,
  Input,
  ListBody,
  ListStatus,
  Loading,
  Name,
  PageHeader,
  Pill,
  Radio,
  Row,
  Section,
  Select,
  SeverityCount,
  Skeleton,
  SkeletonRows,
  StatCard,
  StatCardGrid,
  SuggestionChip,
  Switch,
  TabCount,
  TabNav,
  Table,
  Tabs,
  Textarea,
  Time,
  Tooltip,
  cx,
  dataLinkStyles,
  type Crumb,
  linkStyles,
  moreStyles,
  pillLinkStyles,
  tabStyles,
  useToast,
  type ButtonSize,
  type ButtonVariant,
  type CalloutTone,
  type Column,
  type PillTone,
  PageErrorContext,
} from "../components/ui";
import type {
  ClientSecretExemption,
  Exemption,
  Management,
  RotationValues,
  TeamKeyVault,
  VaultHealth,
} from "../api/client";
import { ManagementPill, PopoverButton } from "../components/AppRegistrationParts";
import { WhatCell, WhenCell, WhoCell } from "../components/AuditTable";
import { CountButton, ListDialog } from "../components/ListDialog";
import { AppExemptionCallout, ExemptionLine } from "../components/Exemptions";
import { BrandMark } from "../components/BrandMark";
import { SampleTeamPicker } from "./ComboboxDemos";
import { ListFoots } from "./ListFootDemos";
import { Highlights, SearchBoxes } from "./SearchDemos";
import { Selections } from "./SelectionDemos";
import { SavingSettings } from "./SavingSettingsDemo";
import { NoVaultShared, VaultPicker } from "../components/KeyVaults";
import { PalettePicker } from "../components/PalettePicker";
import { RotationSchedule } from "../components/RotationSchedule";
import { RotationScheduleFields, type ScheduleRow } from "../components/RotationScheduleFields";
import { BindingValue, RotationValueList } from "../components/RotationValues";
import { rotationValueNames } from "../labels";
import { HealthPill } from "../components/VaultHealth";
import type { VaultChoice } from "../keyVaults";
import { palettes } from "../palettes";

const variants: ButtonVariant[] = ["primary", "secondary", "ghost", "danger", "danger-solid"];
const sizes: ButtonSize[] = ["md", "sm", "xs"];
const healths: VaultHealth[] = ["healthy", "failing", "retrying", "not_tested", "unknown"];
const loadedAt = new Date().toISOString();
const pillTones: PillTone[] = ["neutral", "accent", "danger", "warning", "success", "info"];
const calloutTones: CalloutTone[] = ["info", "warning", "danger", "success"];

/**
 * Every UI component in every variant, for visual checks in both themes.
 * Development only: the router drops /dev/components from the production
 * build.
 */
export function ComponentGallery() {
  return (
    // It sits outside the shell, so it centres itself.
    <main className="mx-auto w-full max-w-6xl px-6 py-8">
      <PageHeader
        title="Component gallery"
        pills={<Pill tone="info">Development only</Pill>}
        description="Every component in web/src/components/ui, in every variant, the rotation schedule of the Defaults page, a Team’s Defaults tab and the binding dialogs, the binding dialogs’ VaultPicker and the Account page’s PalettePicker. Switch the colour scheme and the theme to check each."
        actions={
          <>
            <PaletteToggle />
            <ThemeToggle />
          </>
        }
      />
      <Buttons />
      <Links />
      <Names />
      <Breadcrumbs />
      <Pills />
      <Tables />
      <ListFoots />
      <ListBodies />
      <Selections />
      <SearchBoxes />
      <Highlights />
      <Fields />
      <Comboboxes />
      <Switches />
      <Chips />
      <Callouts />
      <EmptyStates />
      <Loadings />
      <TabsDemo />
      <Overlays />
      <Layouts />
      <Cards />
      <StatCards />
      <Settings />
      <RotationSchedules />
      <SavingSettings />
      <VaultPickers />
      <PalettePickers />
    </main>
  );
}

function Demo({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-3 flex flex-wrap items-center gap-3">
      <span className="w-28 shrink-0 text-xs text-fg-3">{label}</span>
      {children}
    </div>
  );
}

function Buttons() {
  const [loading, setLoading] = useState(false);
  return (
    <Section title="Buttons" description="Five variants, three sizes, an icon slot and loading.">
      {variants.map((v) => (
        <Demo key={v} label={v}>
          {sizes.map((s) => (
            <Button key={s} variant={v} size={s}>
              {v === "danger-solid" ? "Delete" : "Save"} {s}
            </Button>
          ))}
          <Button variant={v} icon={Plus}>
            With icon
          </Button>
          <Button variant={v} icon={RefreshCw} aria-label={`Refresh (${v})`} />
          <Button variant={v} disabled>
            Disabled
          </Button>
        </Demo>
      ))}
      <Demo label="loading">
        <Button
          variant="primary"
          icon={Plus}
          loading={loading}
          loadingLabel="Claiming…"
          data-testid="loading-demo"
        >
          Claim
        </Button>
        <Button size="sm" loading={loading}>
          Refresh
        </Button>
        <Button
          variant="ghost"
          onClick={() => {
            setLoading(!loading);
          }}
        >
          {loading ? "Stop loading" : "Start loading"}
        </Button>
      </Demo>
      <Demo label="icon only">
        {sizes.map((s) => (
          <Button
            key={s}
            variant="secondary"
            size={s}
            icon={RefreshCw}
            aria-label={`Refresh (${s})`}
            data-testid="icon-button"
          />
        ))}
      </Demo>
      <Demo label="action group">
        <ActionGroup>
          <Button variant="primary" size="sm">
            Claim
          </Button>
          <Button size="sm">Request</Button>
          <span aria-hidden className="mx-1 h-[22px] w-px bg-border" />
          <Button variant="ghost" size="sm" icon={Bell}>
            Subscribe
          </Button>
        </ActionGroup>
      </Demo>
      <Demo label="stacked">
        <ActionGroup stacked data-testid="stacked-action-group">
          <Button variant="primary" size="sm">
            Claim
          </Button>
          <Button size="sm">Request</Button>
        </ActionGroup>
      </Demo>
    </Section>
  );
}

function Links() {
  return (
    <Section
      title="Links"
      description="A solid underline opens a page, a dotted one shows more here, and text with neither isn’t a link."
    >
      <Demo label="text link">
        <span>
          Choose what you get on the{" "}
          <a href="#links" className={linkStyles}>
            Notifications page
          </a>
          .
        </span>
        <button type="button" className={cx("cursor-pointer", linkStyles)}>
          Clear filters
        </button>
      </Demo>
      <Demo label="data link">
        <a href="#links" className={cx("font-medium", dataLinkStyles)}>
          Payroll API
        </a>
        <a href="#links" className={cx("font-medium", dataLinkStyles)}>
          Storefront web production
        </a>
        <a href="#links" className={dataLinkStyles}>
          Payments
        </a>
        <a href="#links" aria-label="2 to decide" className={cx("font-semibold", dataLinkStyles)}>
          2
        </a>
      </Demo>
      <Demo label="pill link">
        <a href="#links" className={pillLinkStyles}>
          <SeverityCount count={14} severity="many" share="19%" />
        </a>
        <a href="#links" className={pillLinkStyles}>
          <SeverityCount count={3} severity="some" share="4%" />
        </a>
      </Demo>
      <Demo label="more here">
        <PopoverButton
          label="Yes: through an Entra owner"
          popoverLabel="Write access"
          className={cx("text-fg-2 hover:text-fg", moreStyles)}
          content={<p>Yes: through an Entra owner</p>}
        >
          Yes
        </PopoverButton>
      </Demo>
      <Demo label="not a link">
        <span className="font-medium">Payroll API</span>
        <SeverityCount count={14} severity="many" share="19%" />
      </Demo>
    </Section>
  );
}

/** Names of one, two and three lines or more, the last two of them cut in a narrow box. */
const nameSamples = [
  "Payments",
  "Identity and Access Management",
  "Enterprise Site Reliability and IoT Modernisation Programme Working Group for EMEA, APAC and the Americas",
];
// A Key Vault secret's name with no spaces or hyphens, 123 characters: it
// can only break between any two letters.
const unbrokenName =
  "ContosoPayrollApiClientSecretForTheImageResizerConsolidationProgrammeEuDataBoundaryActiveActiveFailoverProductionWorkloads1";

function Names() {
  return (
    <Section
      title="Names"
      description="Two lines, then an ellipsis, with the whole name in its tooltip only when it’s cut."
    >
      <div className="mt-3 flex flex-wrap items-start gap-6">
        {(
          [
            ["narrow", "w-44"],
            ["wide", "w-96 max-w-full"],
          ] as const
        ).map(([box, width]) => (
          <div key={box} className="max-w-full min-w-0">
            <span className="text-xs text-fg-3">In a {box} box</span>
            <ul
              data-testid={`names-${box}`}
              className={cx(
                "mt-1.5 flex flex-col gap-3 rounded-lg border border-border p-3",
                width,
              )}
            >
              {nameSamples.map((n) => (
                <li key={n}>
                  <Name>
                    <a href="#names" className={cx("font-medium", dataLinkStyles)}>
                      {n}
                    </a>
                  </Name>
                </li>
              ))}
              <li>
                <Name className="text-fg-2">{nameSamples[2]}</Name>
              </li>
              <li>
                <Name className="font-mono text-[13px]">{unbrokenName}</Name>
              </li>
              {([1, 3] as const).map((lines) => (
                <li key={lines}>
                  <span className="text-xs text-fg-3">
                    {lines === 1 ? "One line" : "Three lines"}, for a rule of its own
                  </span>
                  <Name lines={lines} className="font-mono text-[13px]">
                    {unbrokenName}
                  </Name>
                </li>
              ))}
            </ul>
          </div>
        ))}
        <div className="min-w-0 flex-[1_1_16rem]">
          <span className="text-xs text-fg-3">Whole, in a page title</span>
          <div
            data-testid="names-whole"
            className="mt-1.5 w-44 rounded-lg border border-border p-3"
          >
            <h3 className="text-base font-semibold">
              <Name whole>{unbrokenName}</Name>
            </h3>
          </div>
        </div>
      </div>
      <div className="mt-4">
        <span className="text-xs text-fg-3">One line, in a box at most 96px wide</span>
        <div data-testid="names-one-line" className="mt-1.5">
          <Name lines={1} className="w-max max-w-24">
            <a href="#names" className={dataLinkStyles}>
              Payments Platform
            </a>
          </Name>
        </div>
        <div className="mt-1.5 flex gap-6">
          {/* Whole, so no title: one that fits exactly, and one with words
              only a screen reader hears, placed outside the line. */}
          <span data-testid="names-one-line-fits">
            <Name lines={1} className="w-max max-w-24">
              <a href="#names" className={dataLinkStyles}>
                Payments
              </a>
            </Name>
          </span>
          <span data-testid="names-one-line-sr-only">
            <Name lines={1} className="w-max max-w-24">
              <a href="#names" className={dataLinkStyles}>
                Billing
                <span className="sr-only">, opens the Team’s page</span>
              </a>
            </Name>
          </span>
        </div>
      </div>
      <div className="mt-4 w-96 max-w-full">
        <span className="text-xs text-fg-3">
          In a table short of room: min-w-32 on the Name, and anywhere
        </span>
        <div data-testid="names-table" className="mt-1.5">
          <Table
            label="Teams, short of room"
            head={[
              "Team",
              { label: "Members", kind: "num" },
              { label: "App registrations", kind: "num" },
            ]}
          >
            <tr>
              <Cell>
                <Name className="min-w-32" anywhere>
                  <a href="#names" className={cx("font-medium", dataLinkStyles)}>
                    {unbrokenName}
                  </a>
                </Name>
              </Cell>
              <Cell num>12</Cell>
              <Cell num>420</Cell>
            </tr>
          </Table>
        </div>
      </div>
      <BindingNames />
    </Section>
  );
}

/** Rotation bindings that share a Key Vault secret's name, in different vaults. */
const onProd = {
  registeredVault: { name: "contoso-prod" },
  vaultUri: "https://kv-contoso-prod.vault.azure.net/",
  keyVaultSecretName: "test-secret",
};
const unregisteredScratch = {
  registeredVault: null,
  vaultUri: "https://kv-payroll-scratch.vault.azure.net/",
  keyVaultSecretName: "test-secret",
};
const sameName = [
  onProd,
  {
    registeredVault: {
      name: "Northwind subsidiary Key Vault for the EMEA data platform migration",
    },
    vaultUri: "https://kv-northwind-emea.vault.azure.net/",
    keyVaultSecretName: "test-secret",
  },
  unregisteredScratch,
];
/**
 * A vault of 13 narrow letters, narrower than 13ch: on one line its box is
 * as wide as its text, so no gap opens before the slash.
 */
const narrowVault = {
  registeredVault: { name: "kv-ui-lit-dev" },
  vaultUri: "https://kv-ui-lit-dev.vault.azure.net/",
  keyVaultSecretName: "test-secret",
};
/** 12 wide letters, which keep their whole width: the secret's name gives way. */
const wideVault = {
  registeredVault: { name: "WMWMWMWMWMWM" },
  vaultUri: "https://kv-wide.vault.azure.net/",
  keyVaultSecretName: "test-secret",
};

/**
 * A Rotation binding's name where its vault isn't in view (BindingName):
 * vault first, in a line of text, on one cut line, and in a table cell.
 */
function BindingNames() {
  return (
    <div data-testid="binding-names" className="mt-6">
      <h3 className="text-sm font-semibold">A Rotation binding’s name, vault first</h3>
      <p className="mt-1 text-xs text-fg-3">
        In a line of text, a toast or a dialog’s subject: the vault, an unregistered one’s host in
        mono, then the Key Vault secret’s name.
      </p>
      <p className="mt-1.5">
        Repaired{" "}
        <a href="#names" className={dataLinkStyles}>
          <BindingName binding={onProd} form="inline" />
        </a>{" "}
        and{" "}
        <a href="#names" className={dataLinkStyles}>
          <BindingName binding={unregisteredScratch} form="inline" />
        </a>
        .
      </p>
      <span className="mt-4 block text-xs text-fg-3">
        One line, cut, in a box 240px wide: the vault first, down to 12 characters, or its whole
        text where that’s narrower
      </span>
      <div
        data-testid="binding-names-one-line"
        className="mt-1.5 flex w-60 max-w-full flex-col gap-1 rounded-lg border border-border p-3 text-xs text-fg-2"
      >
        {[...sameName, narrowVault, wideVault].map((b) => (
          <span key={b.vaultUri} className="flex min-w-0 items-baseline gap-1">
            <span className="shrink-0">of </span>
            <a href="#names" className={cx(dataLinkStyles, "flex min-w-0")}>
              <BindingName binding={b} form="inline" oneLine />
            </a>
          </span>
        ))}
      </div>
      <div className="mt-4 w-96 max-w-full">
        <span className="text-xs text-fg-3">
          In a table cell: the vault on a 12px line above the secret’s name, which is the link
        </span>
        <div className="mt-1.5">
          <Table label="Rotation bindings that share a name" head={["Key Vault secret", "State"]}>
            {sameName.map((b) => (
              <tr key={b.vaultUri}>
                <Cell className="w-full max-w-0">
                  <BindingName binding={b} form="stacked">
                    <a
                      href="#names"
                      className={cx(
                        dataLinkStyles,
                        "block w-fit max-w-full truncate font-mono text-[13px]",
                      )}
                    >
                      {b.keyVaultSecretName}
                    </a>
                  </BindingName>
                </Cell>
                <Cell>
                  <Pill tone="success" dot>
                    Active
                  </Pill>
                </Cell>
              </tr>
            ))}
          </Table>
        </div>
      </div>
    </div>
  );
}

// Where the gallery's crumbs lead.
const orgLink = { to: "/o/$orgSlug", params: { orgSlug: "contoso" } } as const;
const crumbLink = { to: "/o/$orgSlug/app-registrations", params: { orgSlug: "contoso" } } as const;

/** A trail to a Rotation binding with long names, and a short one to a Team. */
const longTrail: Crumb[] = [
  { id: "org", label: "Contoso", link: orgLink },
  { id: "apps", label: "App registrations", link: crumbLink },
  { id: "app", label: "Litware SharePoint Migration Function App (legacy)", link: crumbLink },
  {
    id: "binding",
    label:
      "litware-sharepoint-migration-function-app-legacy-client-secret-for-the-legacy-on-premises-connector-in-the-amsterdam-d-5901",
  },
];
const shortTrail: Crumb[] = [
  { id: "org", label: "Contoso", link: orgLink },
  { id: "teams", label: "Teams", link: crumbLink },
  { id: "team", label: "Payments" },
];

function Breadcrumbs() {
  return (
    <Section
      title="Breadcrumbs"
      description="A crumb you can click keeps up to 26 characters; the open page takes what’s left and is cut first."
    >
      {(
        [
          ["As wide as the top bar at 1280px", "w-[50rem]", longTrail],
          ["In a narrow bar, where the crumbs you can click are cut too", "w-96", longTrail],
          ["With short names, whole", "w-[50rem]", shortTrail],
        ] as const
      ).map(([where, width, crumbs], i) => (
        <div key={where} className="mt-3">
          <span className="text-xs text-fg-3">{where}</span>
          <div
            data-testid={`breadcrumb-${String(i + 1)}`}
            className={cx(
              "mt-1.5 flex h-[52px] max-w-full items-center rounded-lg border border-border px-4",
              width,
            )}
          >
            <Breadcrumb crumbs={crumbs} />
          </div>
        </div>
      ))}
    </Section>
  );
}

const managementSamples: Management[] = ["managed", "partially_managed", "exempt", "unmanaged"];

/** A client secret's exemption, its own and its app registration's. */
const exemptionSamples: ClientSecretExemption[] = [
  {
    reason: "Pasted into the vendor’s portal by hand. Lookout can’t write there.",
    expiryWarnings: true,
    setBy: { id: "00000000-0000-4000-8000-000000000001", displayName: "Alex Kim" },
    setAt: "2026-11-12T15:31:00Z",
    inherited: false,
  },
  {
    reason: "The vendor rotates these client secrets under contract.",
    expiryWarnings: true,
    setBy: { id: "00000000-0000-4000-8000-000000000002", displayName: "Sam Rivera" },
    setAt: "2026-11-03T10:00:00Z",
    inherited: true,
  },
  {
    reason: "Being retired with the old importer in January.",
    expiryWarnings: false,
    setBy: { id: "00000000-0000-4000-8000-000000000001", displayName: "Alex Kim" },
    setAt: "2026-11-20T09:02:00Z",
    inherited: false,
  },
];

/** An app registration's own exemption. */
const appExemptionSample: Exemption = {
  reason: "The vendor rotates these client secrets under contract.",
  expiryWarnings: true,
  setBy: { id: "00000000-0000-4000-8000-000000000002", displayName: "Sam Rivera" },
  setAt: "2026-11-03T10:00:00Z",
};

function Pills() {
  return (
    <Section title="Pills" description="Six tones; a dot for a status, none for a classification.">
      <Demo label="classification">
        {pillTones.map((t) => (
          <Pill key={t} tone={t}>
            {t}
          </Pill>
        ))}
        <Pill tone="outline">outline</Pill>
        <Pill tone="success-outline">success-outline</Pill>
      </Demo>
      <Demo label="status">
        {pillTones.map((t) => (
          <Pill key={t} tone={t} dot>
            {t}
          </Pill>
        ))}
      </Demo>
      <Demo label="a vault’s or connection’s health">
        {healths.map((h) => (
          <HealthPill key={h} health={h} />
        ))}
      </Demo>
      <Demo label="an app registration’s management, in its page’s header">
        {managementSamples.map((m) => (
          <ManagementPill key={m} app={{ management: m, unmanagedClientSecrets: 2 }} />
        ))}
      </Demo>
      <Demo label="an exempt client secret, with who, when and why">
        {exemptionSamples.map((e) => (
          <div key={e.reason} className="flex w-64 flex-col items-start gap-1">
            <Pill tone="outline">Exempt</Pill> <ExemptionLine exemption={e} />
          </div>
        ))}
      </Demo>
    </Section>
  );
}

const rows = [
  { name: "Payroll API", secrets: 3, expires: "Expires in 1 day", tone: "danger" as const },
  { name: "HR Portal", secrets: 1, expires: "Expires in 21 days", tone: "warning" as const },
  { name: "Orders", secrets: 12, expires: "Expires in 200 days", tone: "success" as const },
];

function Tables() {
  const [open, setOpen] = useState<string | null>("HR Portal");
  return (
    <Section
      title="Table"
      description="A container that scrolls wide tables inside it, with a sticky header, num and actions cells, an expander and a foot for totals, under a ListStatus that reports it. An actions column’s heading is always visually hidden. A stacked one, for the audit log and each Activity, stacks each row’s cells where it’s narrower than 640px."
    >
      <ListStatus
        count={3}
        of={1012}
        noun="app registration"
        qualifiers={["matching these filters", "1 failing"]}
      />
      <Table
        label="Example app registrations"
        maxHeight="16rem"
        head={[
          { label: "Expand", hidden: true },
          "Name",
          "Expiry",
          { label: "Client secrets", kind: "num" },
          { label: "Actions", kind: "actions" },
        ]}
        foot={
          <tr>
            <Cell colSpan={3}>Total</Cell>
            <Cell num>{rows.reduce((n, r) => n + r.secrets, 0)}</Cell>
            <Cell />
          </tr>
        }
      >
        {rows.map((r) => (
          <Fragment key={r.name}>
            <tr>
              <Cell className="w-8 pr-0">
                <Expander
                  expanded={open === r.name}
                  onToggle={() => {
                    setOpen(open === r.name ? null : r.name);
                  }}
                  label={`the client secrets of ${r.name}`}
                />
              </Cell>
              <Cell className="font-medium">{r.name}</Cell>
              <Cell>
                <Pill tone={r.tone} dot>
                  {r.expires}
                </Pill>
              </Cell>
              <Cell num>{r.secrets}</Cell>
              <Cell actions>
                <ActionGroup>
                  <Button variant="primary" size="sm">
                    Claim
                  </Button>
                  <Button size="sm">Request</Button>
                </ActionGroup>
              </Cell>
            </tr>
            {open === r.name && (
              <tr>
                <Cell colSpan={5} className="bg-surface-2 pl-12 text-sm text-fg-2">
                  {r.secrets} client secrets.
                </Cell>
              </tr>
            )}
          </Fragment>
        ))}
      </Table>
      <p className="mt-4 mb-2 text-sm text-fg-2">Loading: skeleton rows under the real header.</p>
      <Table head={["Name", "Team", { label: "Client secrets", kind: "num" }]} label="Loading">
        <SkeletonRows columns={3} />
      </Table>
      <p className="mt-4 mb-2 text-sm text-fg-2">
        Stacked, for the audit log and each Activity: under 640px of its own width, each row’s cells
        stack and the headings are visually hidden. Who’s name is two lines at most, then cut; What
        takes the spare width. In a 360px box, then at full width.
      </p>
      <div className="max-w-[360px]">
        <StackedTable label="Example audit log, 360px wide" />
      </div>
      <StackedTable label="Example audit log" className="mt-4" />
      <p className="mt-4 mb-2 text-sm text-fg-2">Stacked and loading, in a 360px box.</p>
      <div className="max-w-[360px]">
        <Table
          head={["When", "Who", { label: "What", className: "w-full" }]}
          label="Example audit log loading, 360px wide"
          stack
        >
          <SkeletonRows columns={3} />
        </Table>
      </div>
      <p className="mt-4 mb-2 text-sm text-fg-2">
        Numeric headings wrap to two lines rather than widening the table, and the name’s column
        takes the spare width. Words only a screen reader hears stay inside the container, so a
        table that scrolls can’t widen the page. In a 360px box, then at full width.
      </p>
      <div className="max-w-[360px]">
        <WrappingTable label="Example Teams, 360px wide" />
      </div>
      <WrappingTable label="Example Teams" className="mt-4" />
    </Section>
  );
}

const teamRows = [
  { name: "Payments Platform", apps: 420, expiring: 2, unmanaged: 933, active: 1085, toDecide: 26 },
  { name: "Data Platform", apps: 180, expiring: 0, unmanaged: 390, active: 453, toDecide: 0 },
];

/** A Table with numeric columns whose headings wrap, and a share with words only a screen reader hears. */
function WrappingTable({ label, className }: { label: string; className?: string }) {
  return (
    <Table
      label={label}
      className={className}
      head={[
        { label: "Team", className: "w-full" },
        { label: "App registrations", kind: "num" },
        { label: "Expiring in 30 days, unmanaged", kind: "num" },
        { label: "Unmanaged client secrets", kind: "num" },
        { label: "To decide", kind: "num" },
      ]}
    >
      {teamRows.map((t) => (
        <tr key={t.name}>
          <Cell>
            <Name className="min-w-48" anywhere>
              <a href="#tables" className={cx("font-medium", dataLinkStyles)}>
                {t.name}
              </a>
            </Name>
          </Cell>
          <Cell num>{t.apps}</Cell>
          <Cell num>{t.expiring}</Cell>
          <Cell num>
            {t.unmanaged}
            <span className="font-normal text-fg-2">
              <span aria-hidden> · </span>
              <span className="sr-only">, </span>
              {Math.round((t.unmanaged / t.active) * 100)}%
              <span className="sr-only"> of {t.active} active</span>
            </span>
          </Cell>
          <Cell num>{t.toDecide}</Cell>
        </tr>
      ))}
    </Table>
  );
}

const auditRows = [
  {
    who: "Avery Operator",
    role: "Organization admin",
    outcome: null,
    what: (
      <>
        Moved the Registered vault{" "}
        <a href="#tables" className={dataLinkStyles}>
          Payments production
        </a>{" "}
        from the Key Vault connection{" "}
        <a href="#tables" className={dataLinkStyles}>
          Spare writer
        </a>{" "}
        to the Key Vault connection{" "}
        <a href="#tables" className={dataLinkStyles}>
          Vault writer
        </a>
      </>
    ),
  },
  {
    who: "Alexandra Montgomery-Fitzwilliam (Contractor, Enterprise Identity and Access Management Platform Engineering)",
    role: "Team owner",
    outcome: null,
    what: (
      <>
        Created the Team{" "}
        <a href="#tables" className={dataLinkStyles}>
          Payments Platform
        </a>
      </>
    ),
  },
  {
    who: "Lookout",
    role: "System",
    outcome: { tone: "danger" as const, label: "Failed" },
    what: (
      <>
        Couldn’t write the new client secret of Payroll API to its Rotation binding
        contoso-payroll-api-client-secret-production
      </>
    ),
  },
];

/** A stacked Table, with the audit log's cells. */
function StackedTable({ label, className }: { label: string; className?: string }) {
  return (
    <Table
      head={["When", "Who", { label: "What", className: "w-full" }]}
      label={label}
      stack
      className={className}
    >
      {auditRows.map((r) => (
        <Row key={r.who}>
          <WhenCell>
            <Time at="2026-11-23T08:00:00Z" timeZone="Europe/London" />
          </WhenCell>
          <WhoCell actingRole={r.role}>
            {r.who === "Lookout" ? (
              <span className="font-medium">{r.who}</span>
            ) : (
              <a href="#tables" className={cx("font-medium", dataLinkStyles)}>
                {r.who}
              </a>
            )}
          </WhoCell>
          <WhatCell outcome={r.outcome}>{r.what}</WhatCell>
        </Row>
      ))}
    </Table>
  );
}

function Fields() {
  return (
    <Section title="Fields" description="A label, one control, help and error text.">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Team name" help="Unique in the Organization.">
          <Input placeholder="Payments" />
        </Field>
        <Field label="Display name" error="Enter a display name.">
          <Input defaultValue="" />
        </Field>
        <Field label="Rotation threshold">
          <Select defaultValue="30">
            <option value="14">14 days</option>
            <option value="30">30 days</option>
            <option value="60">60 days</option>
          </Select>
        </Field>
        <Field label="Disabled">
          <Input disabled defaultValue="Can’t change this" />
        </Field>
        <Field label="Note" className="sm:col-span-2">
          <Textarea defaultValue="Ask the payroll team first." />
        </Field>
      </div>
      <div className="mt-4 flex flex-col gap-3">
        <Checkbox label="Locked" defaultChecked />
        <Checkbox label="Self-rotation" help="Lookout rotates its own Entra connection." />
        <Checkbox label="Disabled" disabled />
      </div>
      <fieldset className="mt-4 flex flex-col gap-3">
        <legend className="mb-2 text-xs font-medium text-fg-2">Send to</legend>
        <Radio name="gallery-send-to" label="All recipients" help="12 people." defaultChecked />
        <Radio name="gallery-send-to" label="Just me" />
        <Radio name="gallery-send-to" label="Disabled" disabled />
      </fieldset>
    </Section>
  );
}

function Comboboxes() {
  return (
    <Section
      title="Combobox"
      description="Team search’s: one input with a chevron, whose suggestions, at most 8, best match first, open in a popover on typing, ↓ or the chevron. Over 104 sample Teams."
    >
      <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
        <SampleTeamPicker label="Choose one" initial="Payments" />
        <SampleTeamPicker label="Nothing chosen" />
        <SampleTeamPicker label="Add to a list" clearOnPick />
        <SampleTeamPicker label="Slow search" delayMs={1500} />
        <SampleTeamPicker label="Nothing to choose from" noTeams clearOnPick />
        <SampleTeamPicker label="Search fails" fails />
      </div>
    </Section>
  );
}

function Switches() {
  const [digest, setDigest] = useState(true);
  const [routine, setRoutine] = useState(false);
  return (
    <Section
      title="Switches"
      description="A setting that takes effect when pressed, with its state written beside it. Locked says why it can't change."
    >
      <Demo label="on, off">
        <Switch label="Team digest" checked={digest} onCheckedChange={setDigest} />
        <Switch label="Routine updates" checked={routine} onCheckedChange={setRoutine} />
      </Demo>
      <Demo label="label hidden">
        <Switch
          label="Team digest from Payments"
          labelHidden
          checked={digest}
          onCheckedChange={setDigest}
        />
      </Demo>
      <Demo label="disabled">
        <Switch label="Disabled on" checked disabled />
        <Switch label="Disabled off" checked={false} disabled />
      </Demo>
      <Demo label="locked">
        <Switch label="Needs attention" checked locked="Always on for this address" />
      </Demo>
    </Section>
  );
}

function Chips() {
  const [domains, setDomains] = useState(["contoso.example", "contoso.onmicrosoft.example"]);
  const suggested = ["fabrikam.example", "tailspin.example"].filter((d) => !domains.includes(d));
  return (
    <Section
      title="Chips"
      description="Values in a short list someone builds, each removable, and suggestions to add with one press."
    >
      <Demo label="removable, with a note">
        <ul aria-label="Allowed domains" className="flex flex-wrap gap-1.5">
          {domains.map((d, i) => (
            <li key={d}>
              <Chip
                note={i === 0 ? "sender" : undefined}
                removeLabel={`Remove ${d}`}
                onRemove={() => {
                  setDomains(domains.filter((x) => x !== d));
                }}
              >
                {d}
              </Chip>
            </li>
          ))}
        </ul>
      </Demo>
      <Demo label="fixed, disabled">
        <Chip>contoso.example</Chip>
        <Chip removeLabel="Remove fabrikam.example" onRemove={() => undefined} disabled>
          fabrikam.example
        </Chip>
      </Demo>
      <Demo label="suggestions">
        {suggested.map((d) => (
          <SuggestionChip
            key={d}
            note={d === "fabrikam.example" ? "3 members" : "1 member"}
            action="Allow"
            onAdd={() => {
              setDomains([...domains, d]);
            }}
          >
            {d}
          </SuggestionChip>
        ))}
        <SuggestionChip note="2 members" onAdd={() => undefined} disabled>
          partner.example
        </SuggestionChip>
      </Demo>
    </Section>
  );
}

function Callouts() {
  return (
    <Section title="Callouts" description="Inline notices with a tone; danger is an alert.">
      <div className="flex flex-col gap-3">
        {calloutTones.map((t) => (
          <Callout
            key={t}
            tone={t}
            role="none"
            title={t === "danger" ? "Couldn’t save" : undefined}
          >
            <p>
              {t === "info" ? "An" : "A"} {t} callout. Check the Entra connection, then try again.
            </p>
          </Callout>
        ))}
        <AppExemptionCallout exemption={appExemptionSample} />
      </div>
    </Section>
  );
}

function ListBodies() {
  const head: Column[] = ["Name", "Team", { label: "Client secrets", kind: "num" }];
  const rows = [
    { name: "billing-api", team: "Payments", secrets: 2 },
    { name: "ledger-sync", team: "Finance", secrets: 1 },
  ];
  const table = (shown: typeof rows) => (
    <Table head={head} label="Example app registrations">
      {shown.map((r) => (
        <tr key={r.name}>
          <Cell>{r.name}</Cell>
          <Cell>{r.team}</Cell>
          <Cell num>{r.secrets}</Cell>
        </tr>
      ))}
    </Table>
  );
  const empty = (
    <EmptyState icon={Inbox} title="No app registrations yet">
      Lookout lists them once an Entra tenant has synced.
    </EmptyState>
  );
  return (
    <Section
      title="List bodies"
      description="A list’s rows, the same way everywhere: a skeleton table, named and busy, while they load; nothing if they couldn’t, as the error above says why; its empty state once there are none; else its table."
    >
      <Demo label="Loading">
        <div className="min-w-0 flex-1">
          <ListBody
            rows={undefined}
            failed={false}
            head={head}
            label="Example app registrations, loading"
            loading="Loading app registrations…"
            empty={empty}
          >
            {table}
          </ListBody>
        </div>
      </Demo>
      <Demo label="None">
        <div className="min-w-0 flex-1">
          <ListBody
            rows={[]}
            failed={false}
            head={head}
            label="Example app registrations"
            loading="Loading app registrations…"
            empty={empty}
          >
            {table}
          </ListBody>
        </div>
      </Demo>
      <Demo label="Loaded">
        <div className="min-w-0 flex-1">
          <ListBody
            rows={rows}
            failed={false}
            head={head}
            label="Example app registrations"
            loading="Loading app registrations…"
            empty={empty}
          >
            {table}
          </ListBody>
        </div>
      </Demo>
    </Section>
  );
}

function EmptyStates() {
  return (
    <Section title="Empty states">
      <div className="grid gap-4 sm:grid-cols-2">
        <EmptyState
          icon={Inbox}
          title="No Teams yet"
          action={
            <Button variant="primary" size="sm" icon={Plus}>
              Create a Team
            </Button>
          }
        >
          Teams Claim app registrations and get their emails.
        </EmptyState>
        <EmptyState
          icon={SearchX}
          title="Nothing matches"
          action={<Button size="sm">Clear filters</Button>}
        >
          No app registration matches these filters.
        </EmptyState>
      </div>
    </Section>
  );
}

function Loadings() {
  return (
    <Section title="Skeletons">
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="rounded-lg border border-border bg-surface p-4 shadow-sm">
          <Skeleton className="h-5 w-1/3" />
          <Skeleton className="mt-3 h-4 w-full" />
          <Skeleton className="mt-2 h-4 w-2/3" />
        </div>
        <Loading />
      </div>
    </Section>
  );
}

function TabsDemo() {
  return (
    <Section
      title="Tabs"
      description="Routed (links) and local (arrow keys move between them, Enter or Space opens one)."
    >
      <div className="border-b border-border">
        <TabNav label="Routed tabs example" className="mt-0">
          <a href="#overview" className={`${tabStyles} active`} aria-current="page">
            Overview
          </a>
          <a href="#members" className={tabStyles}>
            Members
          </a>
          <a href="#requests" className={tabStyles} aria-label="Requests, 2">
            Requests
            <TabCount>2</TabCount>
          </a>
        </TabNav>
      </div>
      <Tabs
        label="Local tabs example"
        className="mt-6"
        tabs={[
          { value: "members", label: "Members", count: 4, content: <p>Four Team members.</p> },
          {
            value: "apps",
            label: "App registrations",
            count: 12,
            content: <p>Twelve app registrations.</p>,
          },
          { value: "subs", label: "Subscriptions", content: <p>No Subscriptions.</p> },
        ]}
      />
      <p className="mt-6 text-sm text-fg-2">
        A row wider than its container scrolls sideways, and fades out at the end with tabs past it.
      </p>
      <div className="mt-2 max-w-[260px] border-b border-border">
        <TabNav label="Routed tabs that scroll" className="mt-0">
          <a href="#members" className={`${tabStyles} active`} aria-current="page">
            Members
          </a>
          <a href="#apps" className={tabStyles}>
            App registrations
          </a>
          <a href="#notifications" className={tabStyles}>
            Notifications
          </a>
          <a href="#activity" className={tabStyles}>
            Activity
          </a>
        </TabNav>
      </div>
    </Section>
  );
}

function Overlays() {
  const toast = useToast();
  const [open, setOpen] = useState(false);
  return (
    <Section
      title="Overlays"
      description="Dialog, ConfirmDialog, a count that opens its list in a ListDialog, DropdownMenu (with external links and a line of text), Toast (and the one that stays, with an action) and Tooltip."
    >
      <div className="flex flex-wrap items-center gap-3">
        <Dialog
          open={open}
          onOpenChange={setOpen}
          trigger={<Button variant="primary">Claim…</Button>}
          title="Claim the app registration"
          subject="Payroll API"
          description="Your Team gets its expiry emails and can rotate its client secrets."
          footer={
            <>
              <DialogClose>
                <Button>Cancel</Button>
              </DialogClose>
              <Button
                variant="primary"
                onClick={() => {
                  setOpen(false);
                  toast.show({ title: "Claimed Payroll API for the Payments Team." });
                }}
              >
                Claim
              </Button>
            </>
          }
        >
          <SampleTeamPicker label="Team" initial="Payments" />
        </Dialog>
        <ConfirmDialog
          label="Remove"
          confirmLabel="Remove Blake Member"
          description="Blake Member loses access to this Organization and leaves every Team they’re on."
          icon={Trash2}
          onConfirm={() => {
            toast.show({ title: "Removed Blake Member.", tone: "info" });
          }}
        />
        <DropdownMenu trigger={<Button icon={User}>Account</Button>} label="Account">
          <DropdownMenuLabel>avery@contoso.example</DropdownMenuLabel>
          <DropdownMenuItem icon={User}>Account</DropdownMenuItem>
          <DropdownMenuItem icon={Palette}>
            Colour scheme <DropdownMenuItemEnd>Tidewater</DropdownMenuItemEnd>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem icon={LogOut} danger>
            Sign out
          </DropdownMenuItem>
        </DropdownMenu>
        <DropdownMenu
          trigger={<Button icon={CircleQuestionMark}>Help</Button>}
          label="Help"
          align="end"
          className="w-72"
        >
          <DropdownMenuExternalLink href="https://example.com/docs" icon={BookOpen}>
            Documentation
          </DropdownMenuExternalLink>
          <DropdownMenuExternalLink
            href="https://example.com/issues/new"
            icon={Bug}
            description="Opens a public issue. Leave out names, IDs and URLs."
          >
            Report a bug
          </DropdownMenuExternalLink>
          <DropdownMenuSeparator />
          <DropdownMenuText label="Lookout version">
            <span className="font-mono">0.4.1</span>
          </DropdownMenuText>
        </DropdownMenu>
        {(["success", "info", "warning", "danger"] as const).map((tone) => (
          <Button
            key={tone}
            variant="ghost"
            onClick={() => {
              toast.show({ title: `A ${tone} toast.`, description: "Refreshed from Entra.", tone });
            }}
          >
            Toast: {tone}
          </Button>
        ))}
        <Button
          variant="ghost"
          onClick={() => {
            toast.show({
              title: "This list has changed since it loaded.",
              description: "It has 5 more members now.",
              tone: "info",
              persistent: true,
              action: { label: "Refresh list", onClick: () => undefined },
            });
          }}
        >
          Toast: a list has changed
        </Button>
        <Tooltip content="16 Nov 2026, 09:46:12">
          <Button variant="ghost">Hover for a tooltip</Button>
        </Tooltip>
      </div>
      <p className="mt-3 text-xs text-fg-3">
        <ListDialog
          trigger={<CountButton>12 Teams</CountButton>}
          title="Teams that set their own Lifetime"
          description="The Organization default is 180 days."
          searchLabel="Search Teams"
          placeholder="Team name contains…"
          noun="Team"
          qualifiers={["2 Locked"]}
          head={["Team", { label: "Lifetime", kind: "num" }]}
          rows={sampleOwnLifetimes.map(([team, days], i) => ({
            key: String(i),
            search: [team],
            cells: (
              <>
                <Cell>
                  <Name>{team}</Name>
                </Cell>
                <Cell num className="whitespace-nowrap">
                  {days} days
                </Cell>
              </>
            ),
          }))}
        />{" "}
        set their own, 2 of them Locked.
      </p>
    </Section>
  );
}

/** Teams and their own Lifetimes, for the gallery's ListDialog. */
const sampleOwnLifetimes: [string, number][] = [
  "Analytics",
  "Commerce",
  "Commerce EMEA",
  "Data Platform",
  "Identity",
  "Operations",
  "Payments",
  "Payments Platform",
  "Platform Engineering",
  "Search",
  "Security Operations",
  "Warehouse Systems",
].map((team, i) => [team, i % 3 === 0 ? 90 : 365]);

/** The error a PageHeader shows under itself in the gallery. */
const reloadFailed = new Error("Lookout couldn’t reach its database. Try again.");

function Layouts() {
  return (
    <Section
      title="Section, definition list and text"
      description="A Section's description sits under its heading."
      actions={<Button size="sm">Section action</Button>}
    >
      {/* A page header with an Avatar before it, as the Account page has. */}
      <PageHeader
        className="rounded-lg border border-border bg-surface p-4"
        leading={<Avatar name="Avery Operator" size="lg" />}
        title="Avery Operator"
        pills={<Pill>Platform operator</Pill>}
        description="avery@contoso.example"
        actions={<Button icon={LogOut}>Sign out</Button>}
      />
      {/* What needs someone now, under the description, as a Team's page has. */}
      <PageHeader
        className="rounded-lg border border-border bg-surface p-4"
        title="Payments Platform"
        pills={<Pill tone="accent">Team owner</Pill>}
        description="Team owners: Avery Operator, Dana Invitee"
        attention={
          <>
            <span className="inline-flex items-center gap-1.5">
              <a href="#links" className={pillLinkStyles}>
                <SeverityCount count={3} severity="some" share="4%" />
              </a>{" "}
              Expired, unmanaged
            </span>
            <span className="inline-flex items-center gap-1.5">
              <a href="#links" className={pillLinkStyles}>
                <SeverityCount count={14} severity="many" share="19%" />
              </a>{" "}
              Expiring in 30 days, unmanaged
            </span>
          </>
        }
        actions={<Button variant="primary">Add a member</Button>}
      />
      {/* A title that's an identifier, as a Rotation binding's: it breaks
          anywhere, and is 18px on a phone. */}
      <PageHeader
        className="rounded-lg border border-border bg-surface p-4"
        title={unbrokenName}
        identifier
        pills={
          <Pill tone="success" dot>
            Active
          </Pill>
        }
      />
      {/* What the object is in, above its title and inside its heading, as a
          Rotation binding's Key Vault: whole, like the title. */}
      <PageHeader
        className="rounded-lg border border-border bg-surface p-4"
        above={
          <>
            Key Vault{" "}
            <a href="#links" className={cx("font-medium", dataLinkStyles)}>
              Northwind subsidiary Key Vault for the EMEA data platform migration
            </a>
          </>
        }
        title="test-secret"
        identifier
        pills={
          <Pill tone="success" dot>
            Active
          </Pill>
        }
        description="Rotation binding on Payroll API (prod)"
      />
      {/* A page header while what the page belongs to couldn't be reloaded,
          such as its Organization: the error goes under it. */}
      <div className="rounded-lg border border-border bg-surface p-4">
        <PageErrorContext value={reloadFailed}>
          <PageHeader title="Organization defaults" />
        </PageErrorContext>
      </div>
      <div className="grid gap-6 sm:grid-cols-2">
        <DefinitionList
          items={[
            {
              term: "Application ID",
              detail: <code className="font-mono text-[0.86em]">5b0c1d2e-3f40-4a51</code>,
            },
            { term: "Team", detail: "Payments" },
            { term: "Managed", detail: <Pill tone="success">Managed</Pill> },
          ]}
        />
        <DefinitionList
          layout="stack"
          items={[
            { term: "Entra tenant", detail: "Contoso production" },
            { term: "Next expiry", detail: "16 Nov 2026, 09:46" },
            {
              term: "Next digest, in its time zone",
              detail: <Time at="2026-11-23T08:00:00Z" timeZone="Europe/London" />,
            },
            { term: "Checked, as how long ago", detail: <Time at={loadedAt} ago /> },
          ]}
        />
      </div>
      <p className="mt-4 max-w-[70ch]">
        Body text is 14 / 21. A link in running text, such as the{" "}
        <a href="#members" className={linkStyles}>
          Members page
        </a>
        , is underlined, so it isn’t told apart by colour alone.{" "}
        <span className="text-sm text-fg-2">Secondary text is 13 / 19.</span>{" "}
        <span className="text-xs text-fg-3">Captions are 12 / 16.</span>
      </p>
    </Section>
  );
}

function Cards() {
  return (
    <Section
      title="Cards, avatars and the brand mark"
      description="A card is one object with internal structure."
    >
      <div className="grid items-start gap-4 sm:grid-cols-3">
        <Card
          title="Team digest"
          pills={
            <Pill tone="success" dot>
              Weekly
            </Pill>
          }
          footer={
            <Button size="xs" variant="ghost">
              Edit
            </Button>
          }
        >
          <p className="text-sm text-fg-2">Mondays at 08:00, Europe/London.</p>
        </Card>
        <div className="flex items-center gap-3">
          <Avatar name="Avery Operator" size="lg" />
          <Avatar name="Avery Operator" />
          <Avatar name="Dana Invitee" size="sm" />
          <span className="text-sm text-fg-2">Avatars: lg, md and sm</span>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <BrandMark />
          <span className="text-sm text-fg-2">Brand mark, as in the sidebar</span>
          {palettes.map((p) => (
            <BrandMark key={p.id} palette={p.id} />
          ))}
          <span className="text-sm text-fg-2">and in each colour scheme’s colours</span>
        </div>
      </div>
    </Section>
  );
}

/** Where the stat cards link: the master list, as on the Overview. */
const statLink = { to: "/o/$orgSlug/app-registrations", params: { orgSlug: "contoso" } } as const;

function StatCards() {
  return (
    <Section
      title="Stat cards"
      description="A count linking to its list. Coloured by severity, an icon, a bar, a Pill and the total say it too. Plain, loading and failed."
    >
      <StatCardGrid>
        <StatCard
          label="None"
          count={0}
          detail="of 1,012 client secrets"
          tone={{ severity: "none", pill: "None", share: 0 }}
          link={statLink}
        />
        <StatCard
          label="Some"
          count={10}
          detail="of 1,012 client secrets, on 8 app registrations"
          tone={{ severity: "some", pill: "Some · <1%", share: 10 / 1012 }}
          link={statLink}
        />
        <StatCard
          label="Many"
          count={312}
          detail="of 1,012 client secrets, on 97 app registrations"
          tone={{ severity: "many", pill: "Many · 31%", share: 312 / 1012 }}
          link={statLink}
        />
        <StatCard
          label="Small total"
          count={1}
          detail="of 2 client secrets, on 1 app registration"
          tone={{ severity: "some", pill: "Some · 50%", share: 1 / 2 }}
          link={statLink}
        />
        <StatCard
          label="Any is bad"
          count={2}
          detail="of 86 Rotation bindings, on 2 app registrations"
          tone={{ severity: "many", pill: ["1 Broken", "1 failing"], share: 2 / 86 }}
          link={statLink}
        />
        <StatCard
          label="Every state, large counts"
          count={12412}
          detail="of 40,000 Rotation bindings, on 9,870 app registrations"
          tone={{
            severity: "many",
            pill: ["1,204 Broken", "3,118 failing", "8,090 paused"],
            share: 12412 / 40000,
          }}
          link={statLink}
        />
        <StatCard label="No total" count={0} detail="No client secrets yet" link={statLink} />
        <StatCard
          label="No share"
          count={4}
          detail="on 3 app registrations"
          tone={{ severity: "some", pill: "Some" }}
          link={statLink}
        />
        <StatCard label="Plain" count={412} detail="In 3 Entra tenants" link={statLink} />
        <StatCard
          label="Plain, of a total"
          count={655}
          detail="of 700 active client secrets. 45 have a Rotation binding"
          link={statLink}
        />
        <StatCard
          label="Plain, truncated"
          count="100+"
          detail="Waiting for your decision"
          link={statLink}
        />
        <StatCard label="Loading" count={undefined} link={statLink} />
        <StatCard label="Failed" count={undefined} failed link={statLink} />
      </StatCardGrid>
      {/* One label wraps onto two lines: the counts, bars, Pills and
          details of the row still line up across the cards. */}
      <div className="mt-3">
        <StatCardGrid>
          <StatCard
            label="A long label, which wraps onto a second line in a narrow card"
            count={312}
            detail="of 1,012 client secrets, on 97 app registrations"
            tone={{ severity: "many", pill: "Many · 31%", share: 312 / 1012 }}
            link={statLink}
          />
          <StatCard
            label="Short"
            count={10}
            detail="of 1,012 client secrets, on 8 app registrations"
            tone={{ severity: "some", pill: "Some · <1%", share: 10 / 1012 }}
            link={statLink}
          />
          <StatCard
            label="No share"
            count={4}
            detail="on 3 app registrations"
            tone={{ severity: "some", pill: "Some" }}
            link={statLink}
          />
          <StatCard label="Plain" count={412} detail="In 3 Entra tenants" link={statLink} />
        </StatCardGrid>
      </div>
      <Demo label="in a table">
        <SeverityCount count={0} severity="none" share="0%" />
        <SeverityCount count={4} severity="some" share="5%" />
        <SeverityCount count={14} severity="many" share="19%" />
      </Demo>
    </Section>
  );
}

const productionVault: TeamKeyVault = {
  id: "production",
  name: "Payments production",
  vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
  allTeams: false,
};
const platformVault: TeamKeyVault = {
  id: "platform",
  name: "Shared platform",
  vaultUri: "https://kv-contoso-platform.vault.azure.net/",
  allTeams: true,
};
const manyVaults: TeamKeyVault[] = Array.from({ length: 12 }, (_, i) => ({
  id: `vault-${String(i + 1)}`,
  name: `Vault ${String(i + 1)}`,
  vaultUri: `https://kv-contoso-${String(i + 1)}.vault.azure.net/`,
  allTeams: false,
}));

/** A VaultPicker in a dialog's width, which keeps its own choice. */
function VaultPickerDemo({
  label,
  vaults,
  kept,
  keptUri,
  anotherAllowed,
  start,
  startUri = "",
  error,
  uriError,
  badges,
  anotherBadge,
}: {
  label: string;
  vaults: TeamKeyVault[];
  kept?: TeamKeyVault;
  keptUri?: string;
  anotherAllowed?: boolean;
  start: VaultChoice;
  startUri?: string;
  error?: string;
  uriError?: string;
  badges?: Record<string, string>;
  anotherBadge?: string;
}) {
  const [choice, setChoice] = useState(start);
  const [uri, setUri] = useState(startUri);
  return (
    <div role="group" aria-label={label} className="flex min-w-0 flex-col gap-3">
      <p className="text-xs text-fg-3">{label}</p>
      <VaultPicker
        teamName="Payments"
        vaults={vaults}
        kept={kept}
        keptUri={keptUri}
        anotherAllowed={anotherAllowed}
        choice={choice}
        onChoose={setChoice}
        uri={uri}
        onUriChange={setUri}
        error={error}
        uriError={uriError}
        badges={badges}
        anotherBadge={anotherBadge}
        help="The vaults shared with Payments. Lookout checks it can reach the vault before saving."
      />
    </div>
  );
}

function Settings() {
  const [threshold, setThreshold] = useState("21");
  const [locked, setLocked] = useState(true);
  const [vault, setVault] = useState<VaultChoice>({ kind: "registered", id: productionVault.id });
  const [vaultLocked, setVaultLocked] = useState(false);
  const values: RotationValues = {
    lifetimeDays: { days: 365, source: "team", lockedBy: null },
    rotationThresholdDays: { days: 45, source: "team", lockedBy: "team" },
    headsUpOffsetDays: { days: 60, source: "organization", lockedBy: "organization" },
    deletionWarningOffsetDays: { days: 10, source: "team", lockedBy: null },
    gracePeriodDays: { days: 3, source: "organization", lockedBy: null },
  };
  const binding = {
    schedule: {
      lifetimeDays: 180,
      rotationThresholdDays: 30,
      headsUpOffsetDays: 40,
      deletionWarningOffsetDays: 10,
      gracePeriodDays: 3,
    },
    defaults: { ...values, maxLifetimeDays: 365 },
  };
  return (
    <Section
      title="Settings and value sources"
      description="A settings form’s rows, with a Locked column on the right, and whose default each of a Team’s values is, with a Rotation binding’s own values, each with what a new one has if it differs."
    >
      <div className="grid items-start gap-6 min-[760px]:grid-cols-2">
        <Card title="Rotation bindings">
          <Setting
            label="Key Vault for new Rotation bindings"
            group
            help="A group of controls, such as a radiogroup, which the label names."
            lock={{ locked: vaultLocked, label: "Lock the Key Vault", onChange: setVaultLocked }}
            input={(props) => (
              <VaultPicker
                teamName="Payments"
                vaults={[productionVault, platformVault]}
                kept={undefined}
                anotherAllowed={false}
                none={{ label: "No default", help: "Whoever creates a binding chooses." }}
                choice={vault}
                onChoose={setVault}
                uri=""
                onUriChange={() => undefined}
                help=""
                labelledBy={props["aria-labelledby"]}
                describedBy={props["aria-describedby"]}
              />
            )}
          />
          <DaysSetting
            label="Rotation"
            unit="days before expiry"
            help="A number, and what it counts."
            value={threshold}
            onChange={setThreshold}
            lock={{ locked, label: "Lock the rotation", onChange: setLocked }}
          />
          <DaysSetting
            label="Deletion warning email"
            help="Blank follows the Organization default."
            value=""
            placeholder="Organization default: 15"
            width="max-w-48"
            unit="days before expiry"
            onChange={() => undefined}
          />
          <DaysSetting
            label="Heads-up email"
            unit="days before expiry"
            help="Locked by the Organization defaults. Every Team uses 60 days."
            value="60"
            disabled
            onChange={() => undefined}
          />
          <DaysSetting
            label="Lifetime"
            unit="days"
            help="How long a new client secret stays valid, from the day it’s created: 7 to 730 days."
            value="731"
            errors={["A Lifetime must be 7 to 730 days. Choose 730 days or less."]}
            warnings={["A saved value an Entra tenant’s policy has since tightened below."]}
            nested={
              <div className="mt-2 rounded-md bg-surface-2 px-3 py-2.5">
                <DaysSetting
                  label="A setting that belongs to it"
                  unit="days"
                  lockColumn={false}
                  help="Under its errors, in a box."
                  value="365"
                  onChange={() => undefined}
                />
              </div>
            }
            onChange={() => undefined}
          />
        </Card>
        <div className="flex flex-col gap-6">
          <Card title="A Team’s defaults">
            <RotationValueList values={values} teamName="Payments" />
          </Card>
          <Card title="A Rotation binding’s values">
            <DefinitionList
              layout="stack"
              items={rotationValueNames.map(([field, name]) => ({
                term: name,
                detail: <BindingValue binding={binding} field={field} teamName="Payments" />,
              }))}
            />
          </Card>
        </div>
      </div>
    </Section>
  );
}

/** The rotation schedule over its rows, at two levels, and its line in each of its states. */
function RotationSchedules() {
  const schedule = {
    lifetime: { days: 180 },
    headsUp: { days: 40 },
    rotation: { days: 30 },
    deletionWarning: { days: 15 },
    gracePeriod: { days: 0 },
  };
  const above = { inherited: true };
  const lockedAbove = { locked: "above" } as const;
  return (
    <Section
      title="Rotation schedule"
      description="RotationScheduleFields: the life of one client secret as a line, over the rows that set it. Type a number, and its point follows, or drag the point. RotationSchedule is the line alone. A hollow point follows the level above, a filled one is set here, and a Locked one is a lock, grey if the level above Locks it."
    >
      <Card title="As a Team sets it" className="max-w-3xl" bodyClassName="@container/settings">
        <TeamScheduleDemo />
      </Card>
      <div className="mt-6 grid items-start gap-6 min-[760px]:grid-cols-2">
        <Card title="In a Rotation binding’s dialog" bodyClassName="@container/settings">
          <BindingScheduleDemo />
        </Card>
        <div className="flex flex-col gap-6">
          <Card title="Every value follows the level above">
            <RotationSchedule
              lifetime={{ ...schedule.lifetime, ...above }}
              headsUp={{ ...schedule.headsUp, ...above }}
              rotation={{ ...schedule.rotation, ...above }}
              deletionWarning={{ ...schedule.deletionWarning, ...above }}
              gracePeriod={{ ...schedule.gracePeriod, ...above }}
            />
          </Card>
          <Card title="Every value Locked by the level above">
            <RotationSchedule
              lifetime={{ ...schedule.lifetime, ...lockedAbove }}
              headsUp={{ ...schedule.headsUp, ...lockedAbove }}
              rotation={{ ...schedule.rotation, ...lockedAbove }}
              deletionWarning={{ ...schedule.deletionWarning, ...lockedAbove }}
              gracePeriod={{ days: 3, ...lockedAbove }}
            />
          </Card>
          <Card title="Locked here, and out of order">
            <RotationSchedule
              {...schedule}
              headsUp={{ days: 20, invalid: true }}
              rotation={{ days: 30, locked: "here" }}
              deletionWarning={{ days: 35, inherited: true, invalid: true }}
            />
          </Card>
        </div>
        <Card title="Close values">
          <RotationSchedule
            {...schedule}
            headsUp={{ days: 16 }}
            rotation={{ days: 15, ...above }}
            deletionWarning={{ days: 14 }}
          />
        </Card>
        <Card title="A whole life, with no break">
          <RotationSchedule
            lifetime={{ days: 27 }}
            headsUp={{ days: 10 }}
            rotation={{ days: 7 }}
            deletionWarning={{ days: 3 }}
            gracePeriod={{ days: 7 }}
          />
        </Card>
        <Card title="On a Rotation binding’s page">
          <RotationSchedule
            {...schedule}
            gracePeriod={{ days: 3 }}
            dates={{
              lifetime: 180,
              daysLeft: 34,
              on: {
                created: "2026-08-17T09:41:00Z",
                headsUp: "2027-01-04T09:41:00Z",
                rotation: "2027-01-14T09:41:00Z",
                deletionWarning: "2027-01-29T09:41:00Z",
                expires: "2027-02-13T09:41:00Z",
                gracePeriod: "2027-02-16T09:41:00Z",
              },
            }}
          />
        </Card>
        <Card title="On a phone" className="w-full max-w-[358px]">
          <RotationSchedule
            lifetime={{ ...schedule.lifetime, ...above }}
            headsUp={{ ...schedule.headsUp, ...above }}
            rotation={{ days: 21 }}
            deletionWarning={{ ...schedule.deletionWarning, ...lockedAbove }}
            gracePeriod={{ days: 3, ...above }}
          />
        </Card>
      </div>
    </Section>
  );
}

const daysIn = (text: string) => (/^\d{1,3}$/.test(text) ? Number(text) : null);

/** A Team's: a blank box follows the Organization, which Locks one value. */
function TeamScheduleDemo() {
  const [lifetime, setLifetime] = useState("");
  const [headsUp, setHeadsUp] = useState("45");
  const [headsUpLocked, setHeadsUpLocked] = useState(true);
  const [rotation, setRotation] = useState("21");
  const [rotationLocked, setRotationLocked] = useState(false);
  const [grace, setGrace] = useState("3");
  const [graceLocked, setGraceLocked] = useState(false);
  const row = (
    value: string,
    onChange: (value: string) => void,
    organization: number,
    [locked, setLocked]: [boolean, (locked: boolean) => void],
  ): ScheduleRow => ({
    value,
    onChange,
    days: value === "" ? organization : daysIn(value),
    inherited: value === "" && "Organization default",
    errors: value !== "" && daysIn(value) === null ? ["Enter a whole number of days."] : [],
    // As on a Team's Defaults tab: seen once, in the box while it's blank.
    source: (
      <span className={value === "" ? "sr-only" : undefined}>
        {`Organization default: ${String(organization)}.`}
      </span>
    ),
    placeholder: `Organization default: ${String(organization)}`,
    width: "max-w-48",
    lock: { locked, onChange: setLocked },
    follow: value !== "" &&
      !locked && {
        text: "Follow the Organization default",
        onPress: () => {
          onChange("");
        },
      },
  });
  return (
    <RotationScheduleFields
      saving={false}
      lifetime={{
        ...row(lifetime, setLifetime, 180, [false, () => undefined]),
        longest: 730,
      }}
      headsUp={row(headsUp, setHeadsUp, 40, [headsUpLocked, setHeadsUpLocked])}
      threshold={row(rotation, setRotation, 30, [rotationLocked, setRotationLocked])}
      deletionWarning={{
        value: "15",
        days: 15,
        lockedAbove: "Locked by the Organization defaults. Every Team uses 15 days.",
        width: "max-w-48",
        onChange: () => undefined,
      }}
      gracePeriod={row(grace, setGrace, 0, [graceLocked, setGraceLocked])}
    />
  );
}

/** A Rotation binding's: a value that differs from what a new one has says so, with a link that uses it. */
function BindingScheduleDemo() {
  const [lifetime, setLifetime] = useState("365");
  const [headsUp, setHeadsUp] = useState("40");
  const [rotation, setRotation] = useState("30");
  const [warning, setWarning] = useState("15");
  const [grace, setGrace] = useState("0");
  const row = (
    value: string,
    onChange: (value: string) => void,
    now: number,
    more?: string,
  ): ScheduleRow => ({
    value,
    onChange,
    days: daysIn(value),
    errors: daysIn(value) === null ? ["Enter a whole number of days."] : [],
    source: daysIn(value) !== now && (
      <span className="block">{more ?? `New bindings use ${String(now)} days.`}</span>
    ),
    follow: daysIn(value) !== now && {
      text: `Use ${String(now)} days`,
      onPress: () => {
        onChange(String(now));
      },
    },
  });
  return (
    <RotationScheduleFields
      saving={false}
      lockColumn={false}
      lifetime={{
        ...row(
          lifetime,
          setLifetime,
          180,
          lifetime === "365"
            ? "New bindings use 180 days, and 200 at most. This binding can keep 365 days; to change it, choose 200 or less."
            : undefined,
        ),
        longest: 200,
      }}
      headsUp={row(headsUp, setHeadsUp, 60)}
      threshold={row(rotation, setRotation, 30)}
      deletionWarning={{
        ...row(warning, setWarning, 10),
        lockedAbove:
          warning === "10"
            ? "Locked by the Organization defaults."
            : "New bindings use 10 days, Locked by the Organization defaults. This binding can keep 15 days.",
      }}
      gracePeriod={row(grace, setGrace, 0)}
    />
  );
}

function VaultPickers() {
  const refused = "Payments can’t bind to this vault. Ask an Organization admin.";
  return (
    <Section
      title="Vault picker"
      description="A Rotation binding’s vault, in its dialogs: those shared with its Team, or another by its URI where the Organization allows it."
    >
      <div className="grid items-start gap-6 min-[760px]:grid-cols-2">
        <VaultPickerDemo
          label="Nothing chosen"
          vaults={[productionVault, platformVault]}
          start={null}
          error="Choose a Key Vault."
        />
        <VaultPickerDemo
          label="A vault chosen"
          vaults={[productionVault, platformVault]}
          start={{ kind: "registered", id: platformVault.id }}
        />
        <VaultPickerDemo
          label="Another vault"
          vaults={[productionVault]}
          start={{ kind: "uri" }}
          startUri="https://kv-contoso-legacy.vault.azure.net/"
        />
        <VaultPickerDemo
          label="Another vault, refused"
          vaults={[productionVault]}
          start={{ kind: "uri" }}
          startUri="https://kv-contoso-x.vault.azure.net/"
          uriError={refused}
        />
        <VaultPickerDemo
          label="No longer shared, and refused"
          vaults={[platformVault]}
          kept={productionVault}
          start={{ kind: "registered", id: productionVault.id }}
          error={refused}
        />
        <VaultPickerDemo
          label="Many, starting with one further down"
          vaults={manyVaults}
          start={{ kind: "registered", id: "vault-9" }}
        />
        <VaultPickerDemo label="Nothing shared" vaults={[]} start={{ kind: "uri" }} />
        <VaultPickerDemo
          label="Starting on the Team default"
          vaults={[productionVault, platformVault]}
          start={{ kind: "registered", id: productionVault.id }}
          badges={{ [productionVault.id]: "Team default" }}
        />
        <VaultPickerDemo
          label="Starting on the Team default, a vault URI"
          vaults={[productionVault]}
          start={{ kind: "uri" }}
          startUri="https://kv-contoso-legacy.vault.azure.net/"
          anotherBadge="Team default"
        />
        <VaultPickerDemo
          label="Locked to the Team default, on another vault"
          vaults={[platformVault, productionVault]}
          anotherAllowed={false}
          start={{ kind: "registered", id: platformVault.id }}
          badges={{ [platformVault.id]: "Where it is now", [productionVault.id]: "Team default" }}
        />
        <VaultPickerDemo
          label="Registered vaults only, keeping an unregistered one"
          vaults={[productionVault]}
          anotherAllowed={false}
          keptUri="https://kv-contoso-legacy.vault.azure.net/"
          start={{ kind: "uri" }}
        />
        <div
          role="group"
          aria-label="Registered vaults only, and none shared"
          className="flex min-w-0 flex-col gap-3"
        >
          <p className="text-xs text-fg-3">Registered vaults only, and none shared</p>
          <NoVaultShared orgSlug="contoso" orgName="Contoso" teamName="Payments" isAdmin={false} />
        </div>
      </div>
    </Section>
  );
}

function PalettePickers() {
  return (
    <Section
      title="Colour scheme picker"
      description="The Account page’s: a Radio row for each colour scheme, with its preview as the Radio’s aside, beside the label where there’s room and under it where there isn’t. Choosing one changes this page’s too."
    >
      <div className="grid items-start gap-6 min-[760px]:grid-cols-2">
        <div>
          <p className="mb-2 text-xs text-fg-3">As wide as a card</p>
          <PalettePicker label="Colour scheme, as wide as a card" />
        </div>
        <div className="max-w-[300px]">
          <p className="mb-2 text-xs text-fg-3">Narrow, as on a phone</p>
          <PalettePicker label="Colour scheme, narrow" />
        </div>
      </div>
    </Section>
  );
}
