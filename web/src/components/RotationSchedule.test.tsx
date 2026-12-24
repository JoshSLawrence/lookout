import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
};

function left(point: string) {
  const el = document.querySelector<HTMLElement>(`[data-point="${point}"]`);
  return el && Math.round(parseFloat(el.style.left));
}

describe("RotationSchedule", () => {
  it("draws the last 60 days to scale, after a break", () => {
    render(<RotationSchedule {...defaults} />);
    expect(document.querySelector("[data-break]")).not.toBeNull();
    expect(["created", "headsUp", "rotation", "deletionWarning", "expires"].map(left)).toEqual([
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
      />,
    );
    expect(scheduleShapes()).toEqual({
      created: "hollow",
      headsUp: "filled",
      rotation: "lock",
      deletionWarning: "lock",
      expires: "filled",
    });
    // Locked here keeps its colour; Locked above is grey.
    expect(["rotation", "deletionWarning"].map((point) => scheduleColour(point))).toEqual([
      "text-accent",
      "text-fg-2",
    ]);
  });

  it("takes no focus, and is hidden from screen readers, which get the rows", () => {
    const { container } = render(<RotationSchedule {...defaults} />);
    expect(container.querySelector("[tabindex], button, [role]")).toBeNull();
    expect(container.querySelector("[data-point]")?.closest("[aria-hidden]")).not.toBeNull();
  });
});

/** A form whose Heads-up email follows the Organization, which Locks its Deletion warning. */
function Form() {
  const [headsUp, setHeadsUp] = useState("");
  const [rotation, setRotation] = useState("30");
  const setsNothing = () => undefined;
  return (
    <RotationScheduleFields
      saving={false}
      lifetime={{ value: "180", days: 180, longest: 365, onChange: setsNothing }}
      headsUp={{
        value: headsUp,
        days: headsUp === "" ? 40 : Number(headsUp),
        inherited: headsUp === "" && "Organization default",
        onChange: setHeadsUp,
      }}
      threshold={{ value: rotation, days: Number(rotation), onChange: setRotation }}
      deletionWarning={{ value: "15", days: 15, lockedAbove: "Locked.", onChange: setsNothing }}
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

  it("has no slider for a point Locked from above, nor for Created and Expires", () => {
    render(<Form />);
    expect(screen.getAllByRole("slider").map((el) => el.getAttribute("aria-label"))).toEqual([
      "Heads-up email",
      "Rotation",
    ]);
  });
});
