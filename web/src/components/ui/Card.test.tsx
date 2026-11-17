import { render, screen, within } from "@testing-library/react";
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

  it("shows its description, actions, body and footer", () => {
    render(
      <Card
        region
        title="Profile"
        description="From your Entra account."
        actions={<button type="button">Edit</button>}
        footer={<button type="button">Save</button>}
      >
        <p>Avery Operator</p>
      </Card>,
    );
    const card = screen.getByRole("region", { name: "Profile" });
    expect(within(card).getByRole("heading", { level: 2, name: "Profile" })).toBeInTheDocument();
    expect(card).toHaveTextContent("From your Entra account.");
    expect(card).toHaveTextContent("Avery Operator");
    expect(within(card).getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Save" })).toBeInTheDocument();
  });

  it("marks a danger zone with the danger border token and a red title", () => {
    const { container } = render(<Card tone="danger" title="Delete this Team" />);
    expect(container.firstElementChild).toHaveClass("border-danger-border");
    expect(screen.getByRole("heading", { name: "Delete this Team" })).toHaveClass("text-danger");
  });
});
