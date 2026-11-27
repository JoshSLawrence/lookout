import type { ReactNode } from "react";

import type { KeyVaultConnection, RegisteredVault, VaultHealth } from "../api/client";
import { plural } from "../labels";
import { Callout, Pill, Time, type PillTone } from "./ui";

// How a Registered vault, or a Key Vault connection, is doing, by its last test,
// which Lookout also runs itself. People test; Lookout checks.

const pills: Record<VaultHealth, { label: string; tone: PillTone; dot: boolean }> = {
  healthy: { label: "Healthy", tone: "success", dot: true },
  failing: { label: "Failing", tone: "danger", dot: true },
  retrying: { label: "Check failed, retrying", tone: "warning", dot: true },
  not_tested: { label: "Not checked yet", tone: "neutral", dot: false },
  unknown: { label: "Unknown", tone: "outline", dot: false },
};

/** A vault's or connection's health, in a Pill. */
export function HealthPill({ health }: { health: VaultHealth }) {
  const { label, tone, dot } = pills[health];
  return (
    <Pill tone={tone} dot={dot}>
      {label}
    </Pill>
  );
}

/** What has a health: a Registered vault, or a Key Vault connection. */
type Checked = Pick<RegisteredVault, "health" | "failingSince"> & {
  lastTest: { ok: boolean; problem: string | null; message: string; testedAt: string } | null;
};

/** A vault's health in a table: its Pill over when that was found. */
export function HealthSummary({ of }: { of: Checked }) {
  return (
    <>
      <HealthPill health={of.health} />
      <span className="block text-xs text-fg-3">
        <When of={of} />
      </span>
    </>
  );
}

function When({ of: { health, failingSince, lastTest } }: { of: Checked }) {
  if (failingSince !== null) {
    return (
      <>
        Since <Time at={failingSince} />
      </>
    );
  }
  if (!lastTest) return null;
  return (
    <>
      {health === "unknown" ? "Last checked " : "Checked "}
      <Time at={lastTest.testedAt} ago />
    </>
  );
}

/**
 * When something was last tested, what that found, and how often Lookout checks
 * it. children follow.
 */
export function LastTested({
  of: { health, lastTest },
  what,
  children,
}: {
  of: Checked;
  what: "vault" | "connection";
  children?: ReactNode;
}) {
  return (
    <>
      {lastTest ? <Time at={lastTest.testedAt} /> : "Not tested yet"}
      <span className="block text-xs text-fg-3">
        {health === "healthy" &&
          `${lastTest?.message ?? ""} Lookout checks this ${what} every 6 hours.`}
        {(health === "failing" || health === "retrying") &&
          `Lookout checks this ${what} every 6 hours, and every hour while it’s failing.`}
        {health === "unknown" && lastTest && (
          <>
            It passed, but that was <Time at={lastTest.testedAt} ago />: Lookout checks every 6
            hours, so its worker may not be running.
          </>
        )}
        {health === "not_tested" &&
          (what === "vault"
            ? "Its connection’s client ID may have changed since the last test. Lookout checks within 10 minutes, or press Test vault."
            : "Lookout checks within 10 minutes, or press Test connection.")}
        {children !== undefined && <> {children}</>}
      </span>
    </>
  );
}

/**
 * What the last check found, if it failed, and when Lookout checks again:
 * nothing if it passed.
 */
function FailedCheck({
  of: { health, failingSince, lastTest },
  what,
  className = "mt-4",
  children,
}: {
  of: Checked;
  what: "vault" | "connection";
  className?: string;
  /** What its failing means. */
  children: ReactNode;
}) {
  if (!lastTest || lastTest.ok) return null;
  if (health === "failing" && failingSince !== null) {
    return (
      <Callout
        tone="danger"
        role="none"
        className={className}
        title={
          <>
            Failing since <Time at={failingSince} />
          </>
        }
      >
        <p>
          Lookout’s last check failed at <Time at={lastTest.testedAt} />. {lastTest.message}
        </p>
        <p className="mt-1">{children}</p>
      </Callout>
    );
  }
  return (
    <Callout
      tone="warning"
      role="none"
      className={className}
      title={
        <>
          A check failed at <Time at={lastTest.testedAt} />
        </>
      }
    >
      <p>{lastTest.message}</p>
      <p className="mt-1">
        {lastTest.problem === "secret_propagating"
          ? // Its vaults' own checks say whether the previous one works.
            "Lookout checks again in about 10 minutes, and doesn’t count the connection as failing for this."
          : `This may pass by itself: Lookout checks again in about 10 minutes before it counts the ${what} as failing.`}
      </p>
    </Callout>
  );
}

/** A Registered vault's last check, if it failed. */
export function VaultFailedCheck({ vault }: { vault: RegisteredVault }) {
  return (
    <FailedCheck of={vault} what="vault">
      Lookout checks again every hour while it’s failing. Rotations into this vault fail until it
      passes.
    </FailedCheck>
  );
}

/** A Key Vault connection's last check, if it failed. */
export function ConnectionFailedCheck({
  connection: c,
  className,
}: {
  connection: KeyVaultConnection;
  className?: string;
}) {
  // That says so itself, and there's nothing to check until it's entered again.
  if (c.clientSecretUnreadable) return null;
  const vaults = c.uses.vaults.length;
  return (
    <FailedCheck of={c} what="connection" className={className}>
      Lookout checks again every hour while it’s failing.
      {vaults > 0 &&
        ` Its ${vaults === 1 ? "vault fails" : `${plural(vaults, "vault")} fail`} with it and ${vaults === 1 ? "is" : "are"} listed once, under this connection, on the Overview and in the Organization digest.`}
    </FailedCheck>
  );
}
