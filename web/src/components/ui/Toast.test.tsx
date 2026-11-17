import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Button } from "./Button";
import { ToastProvider, toastDurationMs } from "./Toast";
import { useToast } from "./useToast";

function Saver() {
  const toast = useToast();
  return (
    <Button
      onClick={() => {
        toast.show({ title: "Saved", description: "Your Defaults are saved." });
      }}
    >
      Save
    </Button>
  );
}

function renderToasts() {
  render(
    <ToastProvider>
      <Saver />
    </ToastProvider>,
  );
  return screen.getByRole("region", { name: "Notifications" });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("Toast", () => {
  it("appears in a polite live region", async () => {
    const region = renderToasts();
    expect(region).toHaveAttribute("aria-live", "polite");
    expect(region).toBeEmptyDOMElement();

    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(region).toHaveTextContent("Saved");
    expect(region).toHaveTextContent("Your Defaults are saved.");
  });

  it("dismisses from its button", async () => {
    const region = renderToasts();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await userEvent.click(within(region).getByRole("button", { name: "Dismiss: Saved" }));
    await waitFor(() => {
      expect(region).toBeEmptyDOMElement();
    });
  });

  it("dismisses itself after 6 seconds, but not while the pointer is on it", () => {
    vi.useFakeTimers();
    const region = renderToasts();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    const toast = within(region).getByText("Saved");

    fireEvent.pointerEnter(toast);
    act(() => {
      vi.advanceTimersByTime(toastDurationMs * 2);
    });
    expect(region).toHaveTextContent("Saved");

    fireEvent.pointerLeave(toast);
    act(() => {
      vi.advanceTimersByTime(toastDurationMs - 100);
    });
    expect(region).toHaveTextContent("Saved");
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(region).toBeEmptyDOMElement();
  });

  it("needs a ToastProvider", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    expect(() => render(<Saver />)).toThrow(/ToastProvider/);
  });
});
