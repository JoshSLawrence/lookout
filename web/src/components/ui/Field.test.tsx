import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Checkbox, Field, Input, Radio, Select, Textarea } from "./Field";

describe("Field", () => {
  it("labels its control and describes it with the help text", () => {
    render(
      <Field label="Team name" help="Unique in the Organization.">
        <Input />
      </Field>,
    );
    const input = screen.getByRole("textbox", { name: "Team name" });
    expect(input).toHaveAccessibleDescription("Unique in the Organization.");
    expect(input).not.toHaveAttribute("aria-invalid");
  });

  it("marks its control invalid and describes it with the error", () => {
    render(
      <Field label="Display name" help="Shown in emails." error="Enter a display name.">
        <Textarea />
      </Field>,
    );
    const textarea = screen.getByRole("textbox", { name: "Display name" });
    expect(textarea).toHaveAttribute("aria-invalid", "true");
    expect(textarea).toHaveAccessibleDescription("Shown in emails. Enter a display name.");
  });

  it("labels a Select", () => {
    render(
      <Field label="Rotation threshold">
        <Select defaultValue="30">
          <option value="30">30 days</option>
        </Select>
      </Field>,
    );
    expect(screen.getByRole("combobox", { name: "Rotation threshold" })).toHaveValue("30");
  });

  it("stays labelled when the control sets an id of its own", () => {
    render(
      <Field label="Email">
        <Input id="email" />
      </Field>,
    );
    expect(screen.getByRole("textbox", { name: "Email" })).toBeInTheDocument();
  });
});

describe("Checkbox", () => {
  it("is labelled by its text and described by its help", () => {
    render(<Checkbox label="Locked" help="Teams can’t change it." />);
    expect(screen.getByRole("checkbox", { name: "Locked" })).toHaveAccessibleDescription(
      "Teams can’t change it.",
    );
  });
});

describe("Radio", () => {
  it("is labelled by its text, described by its help, and one of its group", () => {
    render(
      <fieldset>
        <legend>Send to</legend>
        <Radio name="to" label="All recipients" help="12 people." defaultChecked />
        <Radio name="to" label="Just me" />
      </fieldset>,
    );
    const all = screen.getByRole("radio", { name: "All recipients" });
    expect(all).toHaveAccessibleDescription("12 people.");
    expect(all).toBeChecked();
    expect(screen.getByRole("radio", { name: "Just me" })).not.toBeChecked();
  });
});
