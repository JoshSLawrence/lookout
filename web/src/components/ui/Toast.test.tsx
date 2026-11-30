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

  it("stays until it's dismissed when it's persistent, and its action dismisses it too", () => {
    vi.useFakeTimers();
    const refresh = vi.fn();
    let dismiss: () => void = () => undefined;
    function Changed() {
      const toast = useToast();
      return (
        <Button
          onClick={() => {
            dismiss = toast.show({
              title: "This list has changed since it loaded.",
              tone: "info",
              persistent: true,
              action: { label: "Refresh list", onClick: refresh },
            });
          }}
        >
          Check
        </Button>
      );
    }
    render(
      <ToastProvider>
        <Changed />
      </ToastProvider>,
    );
    const region = screen.getByRole("region", { name: "Notifications" });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    act(() => {
      vi.advanceTimersByTime(toastDurationMs * 10);
    });
    expect(region).toHaveTextContent("This list has changed since it loaded.");

    fireEvent.click(within(region).getByRole("button", { name: "Refresh list" }));
    expect(refresh).toHaveBeenCalledOnce();
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(region).toBeEmptyDOMElement();

    // What show answers dismisses it, as a list that's left does.
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(region).toHaveTextContent("This list has changed since it loaded.");
    act(() => {
      dismiss();
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(region).toBeEmptyDOMElement();
  });

  it("tells who showed it when the person dismisses it, not when it goes otherwise", () => {
    vi.useFakeTimers();
    const dismissed = vi.fn();
    let hide: () => void = () => undefined;
    function Shower() {
      const toast = useToast();
      return (
        <Button
          onClick={() => {
            hide = toast.show({ title: "Changed.", persistent: true, onDismiss: dismissed });
          }}
        >
          Show
        </Button>
      );
    }
    render(
      <ToastProvider>
        <Shower />
      </ToastProvider>,
    );
    const region = screen.getByRole("region", { name: "Notifications" });
    fireEvent.click(screen.getByRole("button", { name: "Show" }));
    act(() => {
      hide();
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(region).toBeEmptyDOMElement();
    expect(dismissed).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Show" }));
    fireEvent.click(within(region).getByRole("button", { name: "Dismiss: Changed." }));
    expect(dismissed).toHaveBeenCalledOnce();
  });

  it("needs a ToastProvider", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    expect(() => render(<Saver />)).toThrow(/ToastProvider/);
  });
});
