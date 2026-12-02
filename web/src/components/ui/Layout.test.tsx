import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { PageHeader, Time } from "./Layout";

describe("Time", () => {
  it("shows the date and time to the minute, with the full timestamp and ISO value", () => {
    const at = "2026-11-16T09:46:30Z";
    const format = (options: Intl.DateTimeFormatOptions) =>
      new Intl.DateTimeFormat(undefined, options).format(new Date(at));
    render(<Time at={at} />);
    const time = screen.getByText(format({ dateStyle: "medium", timeStyle: "short" }));
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("datetime", at);
    expect(time).toHaveAttribute("title", format({ dateStyle: "full", timeStyle: "long" }));
  });

  it("shows it in a time zone it's given, naming the zone, and keeps the hover local", () => {
    const at = "2026-11-23T13:00:00Z";
    render(<Time at={at} timeZone="America/New_York" />);
    const shown = new Intl.DateTimeFormat(undefined, {
      dateStyle: "medium",
      timeStyle: "short",
      timeZone: "America/New_York",
    }).format(new Date(at));
    const time = screen.getByText(`${shown} EST`);
    expect(time.textContent).toMatch(/8:00/);
    expect(time).toHaveAttribute(
      "title",
      new Intl.DateTimeFormat(undefined, { dateStyle: "full", timeStyle: "long" }).format(
        new Date(at),
      ),
    );
  });
});

describe("PageHeader", () => {
  // jsdom applies no media queries: the sizes themselves are checked in
  // e2e/scale.spec.ts, at 1280px and 390px.
  it("makes a title that's an identifier 18px on a phone, breaking anywhere", () => {
    render(<PageHeader title="contoso-payroll-api-client-secret" identifier />);
    const title = screen.getByRole("heading", { level: 1 });
    expect(title).toHaveClass("text-title", "max-[640px]:text-lg/6", "[overflow-wrap:anywhere]");
  });

  it("leaves any other title 22px on a phone too", () => {
    render(<PageHeader title="Payments Platform" />);
    expect(screen.getByRole("heading", { level: 1 })).not.toHaveClass("max-[640px]:text-lg/6");
  });

  it("puts what's above the title inside its heading, first, and the pills outside it", () => {
    render(
      <PageHeader
        above={
          <>
            Key Vault <a href="/vault">contoso-prod</a>
          </>
        }
        title="test-secret"
        identifier
        pills={<span>Active</span>}
      />,
    );
    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading).toHaveAccessibleName("Key Vault contoso-prod test-secret");
    expect(heading.firstElementChild).toHaveTextContent(/^Key Vault contoso-prod$/);
    expect(heading.lastChild?.textContent).toBe("test-secret");
    expect(heading).not.toHaveTextContent("Active");
    // The heading is inline, so the pills follow the title's last line.
    expect(heading).toHaveClass("inline");
    const pills = screen.getByText("Active").parentElement;
    expect(pills).toHaveClass("inline-flex");
    // After a space 4px wider, which collapses where the pills start a line.
    const space = pills?.previousElementSibling;
    expect(space).toHaveTextContent(/^ $/, { normalizeWhitespace: false });
    expect(space).toHaveClass("[word-spacing:4px]");
    expect(space?.previousElementSibling).toBe(heading);
    expect(pills).not.toHaveClass("ml-1");
  });

  it("has nothing above a title without it", () => {
    render(<PageHeader title="Payments Platform" />);
    expect(screen.getByRole("heading", { level: 1 }).childNodes).toHaveLength(1);
  });
});
