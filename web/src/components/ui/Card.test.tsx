import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Card } from "./Card";

describe("Card", () => {
  it("is a region named by its title only when asked", () => {
    render(
      <>
        <Card region title="Contoso production" />
        <Card title="Notifications" />
      </>,
    );
    expect(screen.getByRole("region", { name: "Contoso production" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Notifications" })).not.toBeInTheDocument();
  });

  it("marks a danger zone with the danger border token and a red title", () => {
    const { container } = render(<Card tone="danger" title="Delete this Team" />);
    expect(container.firstElementChild).toHaveClass("border-danger-border");
    expect(screen.getByRole("heading", { name: "Delete this Team" })).toHaveClass("text-danger");
  });
});
