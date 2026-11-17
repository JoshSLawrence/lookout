import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Button } from "./Button";
import { Card } from "./Card";

describe("Card", () => {
  it("is a region named by its heading, with its actions and footer", () => {
    render(
      <Card
        title="Profile"
        description="From your Entra account."
        actions={<Button>Edit</Button>}
        footer={<Button>Save</Button>}
      >
        <p>Avery Operator</p>
      </Card>,
    );
    const card = screen.getByRole("region", { name: "Profile" });
    expect(within(card).getByRole("heading", { level: 2, name: "Profile" })).toBeInTheDocument();
    expect(card).toHaveTextContent("From your Entra account.");
    expect(within(card).getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Save" })).toBeInTheDocument();
  });

  it("without a title, has no heading and isn't a named region", () => {
    render(<Card>Avery Operator</Card>);
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
    expect(screen.queryByRole("region")).not.toBeInTheDocument();
  });
});
