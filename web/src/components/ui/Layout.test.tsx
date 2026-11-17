import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Time } from "./Layout";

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
});
