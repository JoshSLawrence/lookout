import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { datesOf } from "../rotationSchedule";
import { scheduleColour, scheduleShapes } from "../test/schedule";
import { RotationSchedule } from "./RotationSchedule";
import { RotationScheduleFields } from "./RotationScheduleFields";

// jsdom lays nothing out: the line is 720px wide here, which leaves 658px
// after the first point and the break.
beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe = vi.fn();
      disconnect = vi.fn();
    },
  );
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 720, 100));
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const defaults = {
  lifetime: { days: 180 },
  headsUp: { days: 40 },
  rotation: { days: 30 },
  deletionWarning: { days: 15 },
  gracePeriod: { days: 0 },
};

function left(point: string) {
  const el = document.querySelector<HTMLElement>(`[data-point="${point}"]`);
  return el && Math.round(parseFloat(el.style.left));
}

describe("RotationSchedule", () => {
  it("draws the last 60 days to scale, after a break", () => {
    render(<RotationSchedule {...defaults} />);
    expect(document.querySelector("[data-break]")).not.toBeNull();
    expect(["created", "headsUp", "rotation", "deletionWarning", "gracePeriod"].map(left)).toEqual([
      9, 272, 382, 547, 711,
    ]);
  });

  it("has no break when the whole life fits", () => {
    render(<RotationSchedule {...defaults} lifetime={{ days: 45 }} />);
    expect(document.querySelector("[data-break]")).toBeNull();
    expect(left("rotation")).toBe(243);
  });

  it("keeps its scale while a number is typed, and fits it once it's finished", () => {
    const { rerender } = render(<RotationSchedule {...defaults} />);
    rerender(<RotationSchedule {...defaults} headsUp={{ days: 100 }} typing />);
    // Past the scale, it waits at its start, and nothing else moves.
    expect([left("headsUp"), left("rotation")]).toEqual([53, 382]);
    rerender(<RotationSchedule {...defaults} headsUp={{ days: 100 }} />);
    // 180 days, so the whole life is on the line.
    expect([left("headsUp"), left("rotation")]).toEqual([321, 594]);
  });

  it("draws a value from the level above hollow, one set here filled, and a Locked one as a lock", () => {
    render(
      <RotationSchedule
        lifetime={{ days: 180, inherited: true }}
        headsUp={{ days: 40 }}
        rotation={{ days: 30, locked: "here" }}
        deletionWarning={{ days: 15, locked: "above" }}
        gracePeriod={{ days: 0 }}
      />,
    );
    expect(scheduleShapes()).toEqual({
      created: "hollow",
      headsUp: "filled",
      rotation: "lock",
      deletionWarning: "lock",
      gracePeriod: "filled",
    });
    // Locked here keeps its colour; Locked above is grey.
    expect(["rotation", "deletionWarning"].map((point) => scheduleColour(point))).toEqual([
      "text-accent",
      "text-fg-2",
    ]);
  });

  it("marks today by a client secret's own dates: on the break while it's left out, then to scale", () => {
    const days = { headsUp: 40, rotation: 30, deletionWarning: 15, gracePeriod: 0 };
    const today = (now: string) => {
      const dates = datesOf("2026-09-01T09:00:00Z", "2026-12-31T09:00:00Z", days, Date.parse(now));
      if (!dates) throw new Error("no dates");
      const { unmount } = render(
        <RotationSchedule {...defaults} lifetime={{ days: dates.lifetime }} dates={dates} />,
      );
      const mark = document.querySelector<HTMLElement>("[data-today]");
      const at = mark && Math.round(parseFloat(mark.style.left));
      const says = screen.queryByText(/Applications have/) !== null;
      unmount();
      return { at, says };
    };
    expect(today("2026-10-01T09:00:00Z")).toEqual({ at: 35, says: true });
    // Between the Heads-up email, at 272, and the rotation, at 382.
    expect(today("2026-11-26T09:00:00Z")).toEqual({ at: 327, says: true });
    // Late: right of the rotation, and they no longer have 30 days.
    expect(today("2026-12-11T09:00:00Z")).toEqual({ at: 492, says: false });
  });

  it("draws the days after expiry at their own scale, with only the room they use", () => {
    render(<RotationSchedule {...defaults} gracePeriod={{ days: 3, inherited: true }} />);
    // 14px a day, from where it expires.
    expect(["expires", "gracePeriod"].map(left)).toEqual([669, 711]);
    expect(scheduleShapes()).toMatchObject({ expires: "filled", gracePeriod: "hollow" });
    expect(screen.getByText("Deleted")).toBeVisible();
    expect(screen.getByText("3 days later")).toBeVisible();
    expect(document.querySelector("[data-tail]")).toBeNull();
  });

  it("takes no focus, and is hidden from screen readers, which get the rows", () => {
    const { container } = render(<RotationSchedule {...defaults} />);
    expect(container.querySelector("[tabindex], button, [role]")).toBeNull();
    expect(container.querySelector("[data-point]")?.closest("[aria-hidden]")).not.toBeNull();
  });
});

/** A form whose longest Lifetime is as given, and whose Heads-up email and Grace period follow the Organization, which Locks its Deletion warning. */
function Form({ longest = 365 }: { longest?: number }) {
  const [grace, setGrace] = useState("");
  const [headsUp, setHeadsUp] = useState("");
  const [rotation, setRotation] = useState("30");
  const setsNothing = () => undefined;
  return (
    <RotationScheduleFields
      saving={false}
      lifetime={{ value: "180", days: 180, longest, onChange: setsNothing }}
      headsUp={{
        value: headsUp,
        days: headsUp === "" ? 40 : Number(headsUp),
        inherited: headsUp === "" && "Organization default",
        onChange: setHeadsUp,
      }}
      threshold={{ value: rotation, days: Number(rotation), onChange: setRotation }}
      deletionWarning={{ value: "15", days: 15, lockedAbove: "Locked.", onChange: setsNothing }}
      gracePeriod={{
        value: grace,
        days: grace === "" ? 0 : Number(grace),
        inherited: grace === "" && "Organization default",
        onChange: setGrace,
      }}
    />
  );
}

describe("RotationScheduleFields", () => {
  it("moves a point with keys, as typing its number does, and stops it a day short of the next", async () => {
    render(<Form />);
    const headsUp = screen.getByRole("slider", { name: "Heads-up email" });
    expect(headsUp).toHaveAttribute(
      "aria-valuetext",
      "40 days before expiry, Organization default",
    );
    headsUp.focus();

    await userEvent.keyboard("{ArrowLeft}");
    expect(screen.getByRole("textbox", { name: "Heads-up email" })).toHaveValue("41");
    expect(headsUp).toHaveAttribute("aria-valuetext", "41 days before expiry");
    await userEvent.keyboard("{ArrowDown}{PageUp}");
    expect(headsUp).toHaveAttribute("aria-valuenow", "47");

    await userEvent.keyboard("{End}{ArrowRight}");
    expect(headsUp).toHaveAttribute("aria-valuenow", "31");
    expect(headsUp).toHaveFocus();
  });

  it("moves the last point right for more days after expiry, from 0 to 7", async () => {
    render(<Form />);
    const last = screen.getByRole("slider", { name: "Grace period" });
    expect(last).toHaveAttribute("aria-valuetext", "0 days after expiry, Organization default");
    expect(last).toHaveAttribute("aria-valuemin", "0");
    expect(last).toHaveAttribute("aria-valuemax", "7");
    // Room for the 7 days it can have, at 14px each.
    expect(left("gracePeriod")).toBe(613);
    last.focus();

    await userEvent.keyboard("{ArrowLeft}");
    expect(last).toHaveAttribute("aria-valuenow", "0");
    await userEvent.keyboard("{ArrowRight}{ArrowRight}{ArrowUp}");
    expect(screen.getByRole("textbox", { name: "Grace period" })).toHaveValue("3");
    expect(last).toHaveAttribute("aria-valuetext", "3 days after expiry");
    // Expiry itself hasn't moved.
    expect(["expires", "gracePeriod"].map(left)).toEqual([613, 655]);
    await userEvent.keyboard("{ArrowLeft}{ArrowDown}");
    expect(last).toHaveAttribute("aria-valuenow", "1");
    await userEvent.keyboard("{PageUp}{ArrowRight}");
    expect(last).toHaveAttribute("aria-valuenow", "7");
    await userEvent.keyboard("{Home}");
    expect(last).toHaveAttribute("aria-valuenow", "0");
    await userEvent.keyboard("{End}");
    expect(last).toHaveAttribute("aria-valuenow", "7");
    expect(last).toHaveFocus();
  });

  it("offers no common Lifetimes where the longest is under all of them", () => {
    render(<Form longest={60} />);
    expect(screen.queryByRole("group", { name: "Common Lifetimes" })).not.toBeInTheDocument();
  });

  it("has no slider for a point Locked from above, nor for Created", () => {
    render(<Form />);
    expect(screen.getAllByRole("slider").map((el) => el.getAttribute("aria-label"))).toEqual([
      "Heads-up email",
      "Rotation",
      "Grace period",
    ]);
  });
});
