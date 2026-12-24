import { render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { scheduleShapes } from "../test/schedule";
import { RotationSchedule } from "./RotationSchedule";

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
        rotation={{ days: 30, locked: true }}
        deletionWarning={{ days: 15, inherited: true, locked: true }}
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
    const colour = (point: string) =>
      /text-\S+/.exec(document.querySelector(`[data-point="${point}"]`)?.className ?? "")?.[0];
    expect([colour("rotation"), colour("deletionWarning")]).toEqual(["text-accent", "text-fg-2"]);
  });

  it("takes no focus, and is hidden from screen readers, which get the rows", () => {
    const { container } = render(<RotationSchedule {...defaults} />);
    expect(container.querySelector("[tabindex], button, [role]")).toBeNull();
    expect(container.querySelector("[data-point]")?.closest("[aria-hidden]")).not.toBeNull();
  });
});
