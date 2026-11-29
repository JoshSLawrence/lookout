import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { useUrlSearchBox } from "./useUrlSearchBox";

function renderBox(inUrl?: string) {
  return renderHook(({ q }: { q: string | undefined }) => useUrlSearchBox(q), {
    initialProps: { q: inUrl },
  });
}

describe("useUrlSearchBox", () => {
  it("keeps a space typed before the URL caught up", () => {
    const { result, rerender } = renderBox();
    act(() => {
      result.current.setText("Contoso ");
    });
    expect(result.current.typed).toBe("Contoso");
    act(() => {
      result.current.sent(result.current.typed);
    });
    rerender({ q: "Contoso" });
    expect(result.current.text).toBe("Contoso ");
    act(() => {
      result.current.setText("Contoso P");
    });
    expect(result.current.text).toBe("Contoso P");
  });

  it("keeps what's typed while the URL catches up with what it sent", () => {
    const { result, rerender } = renderBox();
    act(() => {
      result.current.setText("Cont");
      result.current.sent("Cont");
    });
    act(() => {
      result.current.setText("Contoso");
    });
    rerender({ q: "Cont" });
    expect(result.current.text).toBe("Contoso");
  });

  it("follows the URL when it changes under the box, as on Back", () => {
    const { result, rerender } = renderBox("Contoso");
    expect(result.current.text).toBe("Contoso");
    rerender({ q: "Fabrikam" });
    expect(result.current.text).toBe("Fabrikam");
    rerender({ q: undefined });
    expect(result.current.text).toBe("");
  });

  it("follows the URL after an echo, the next time it changes", () => {
    const { result, rerender } = renderBox();
    act(() => {
      result.current.setText("Cont");
      result.current.sent("Cont");
    });
    rerender({ q: "Cont" });
    rerender({ q: undefined });
    expect(result.current.text).toBe("");
    rerender({ q: "Cont" });
    expect(result.current.text).toBe("Cont");
  });

  it("keeps what's typed while the URL catches up with two sends, one at a time", () => {
    const { result, rerender } = renderBox();
    act(() => {
      result.current.setText("Cont");
      result.current.sent("Cont");
    });
    act(() => {
      result.current.setText("Contoso");
      result.current.sent("Contoso");
    });
    act(() => {
      result.current.setText("Contoso P");
    });
    rerender({ q: "Cont" });
    expect(result.current.text).toBe("Contoso P");
    rerender({ q: "Contoso" });
    expect(result.current.text).toBe("Contoso P");
    // Then Back, to a search the box never sent, is followed.
    rerender({ q: "Fabrikam" });
    expect(result.current.text).toBe("Fabrikam");
  });

  it("says when an input method is composing, so nothing is sent meanwhile", () => {
    const { result } = renderBox();
    expect(result.current.composing).toBe(false);
    act(() => {
      result.current.composition.onCompositionStart();
    });
    expect(result.current.composing).toBe(true);
    act(() => {
      result.current.composition.onCompositionEnd();
    });
    expect(result.current.composing).toBe(false);
  });
});
