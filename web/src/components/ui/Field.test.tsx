import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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

  it("describes its control with more text it names, after the help and error", () => {
    render(
      <>
        <Field
          label="Replacement Team owner"
          help="Type a name."
          error="Pick someone."
          describedBy="why"
        >
          <Input />
        </Field>
        <p id="why">Every Team keeps at least one Team owner.</p>
      </>,
    );
    expect(
      screen.getByRole("textbox", { name: "Replacement Team owner" }),
    ).toHaveAccessibleDescription(
      "Type a name. Pick someone. Every Team keeps at least one Team owner.",
    );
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

describe("a Radio with an aside", () => {
  const preview = <span data-testid="preview">Preview</span>;

  it("is chosen by a press on its help or its aside, as on its label", async () => {
    render(
      <>
        <Radio name="scheme" label="One" help="The first." aside={preview} defaultChecked />
        <Radio name="scheme" label="Two" help="The second." aside={<span>Second preview</span>} />
      </>,
    );
    await userEvent.click(screen.getByText("Second preview"));
    expect(screen.getByRole("radio", { name: "Two" })).toBeChecked();
    await userEvent.click(screen.getByText("The first."));
    expect(screen.getByRole("radio", { name: "One" })).toBeChecked();
  });

  it("isn't chosen when it's disabled", async () => {
    render(<Radio name="scheme" label="Off" help="Can't be chosen." aside={preview} disabled />);
    await userEvent.click(screen.getByText("Can't be chosen."));
    await userEvent.click(screen.getByTestId("preview"));
    expect(screen.getByRole("radio", { name: "Off" })).not.toBeChecked();
  });

  it("puts its className on the row around the grid", () => {
    const { container } = render(<Radio label="One" aside={preview} className="mark-row" />);
    const row = container.firstElementChild;
    expect(row).toHaveClass("mark-row", "@container", "has-disabled:opacity-60");
    expect(row?.firstElementChild).not.toHaveClass("mark-row");
    expect(row?.firstElementChild).not.toHaveClass("has-disabled:opacity-60");
  });

  it("leaves the input focused after a press on its aside, as a press on its label does", async () => {
    render(<Radio name="scheme" label="One" help="The first." aside={preview} />);
    await userEvent.click(screen.getByTestId("preview"));
    expect(screen.getByRole("radio", { name: "One" })).toHaveFocus();
  });

  it("isn't chosen by a control in its aside, or a press something else handled", async () => {
    render(
      <Radio
        name="scheme"
        label="One"
        aside={
          <span>
            <button type="button">More</button>
            <span
              data-testid="handled"
              onClick={(ev) => {
                ev.preventDefault();
              }}
            >
              Handled
            </span>
          </span>
        }
      />,
    );
    await userEvent.click(screen.getByRole("button", { name: "More" }));
    await userEvent.click(screen.getByTestId("handled"));
    expect(screen.getByRole("radio", { name: "One" })).not.toBeChecked();
  });

  it.each([null, false])("is left out for an aside of %s", (aside) => {
    const { container } = render(<Radio label="One" aside={aside} className="mark-row" />);
    const row = container.firstElementChild;
    expect(row).toHaveClass("mark-row", "grid");
    expect(row?.children).toHaveLength(2);
  });
});
