import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Highlight } from "./Highlight";

describe("Highlight", () => {
  it("marks each word where it was found, with weight as well as fill", () => {
    const { container } = render(<Highlight text="Zoë Müller" query="muller zo" />);
    expect(container).toHaveTextContent("Zoë Müller");
    const marks = [...container.querySelectorAll("mark")];
    expect(marks.map((m) => m.textContent)).toEqual(["Zo", "Müller"]);
    expect(marks[0]).toHaveClass("bg-surface-3", "font-semibold", "text-inherit");
  });

  it("marks nothing in a close match", () => {
    const { container } = render(<Highlight text="Jan Andersson" query="jan andersn" closeMatch />);
    expect(container).toHaveTextContent("Jan Andersson");
    expect(container.querySelector("mark")).toBeNull();
  });
});
