import { render, screen } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import { BindingName } from "./BindingName";

const onVault = {
  registeredVault: { name: "contoso-prod" },
  vaultUri: "https://kv-prod.vault.azure.net/",
  keyVaultSecretName: "test-secret",
};
const unregistered = { ...onVault, registeredVault: null };

// The one thing that draws a Rotation binding's name, vault first (#398).
describe("BindingName", () => {
  it("is the vault, a slash, then the secret's name in mono, in a line of text", () => {
    render(
      <a href="#b">
        <BindingName binding={onVault} form="inline" />
      </a>,
    );
    const link = screen.getByRole("link", { name: "contoso-prod / test-secret" });
    expect(link).toHaveTextContent("contoso-prod / test-secret");
    expect(screen.getByText("test-secret")).toHaveClass("font-mono");
    expect(screen.getByText("/")).toHaveClass("text-fg-3");
    // A Registered vault's name isn't mono.
    expect(screen.getByText("contoso-prod")).not.toHaveClass("font-mono");
  });

  it("names an unregistered vault by its host, in mono", () => {
    render(<BindingName binding={unregistered} form="inline" />);
    expect(screen.getByText("kv-prod.vault.azure.net")).toHaveClass("font-mono");
  });

  it("is the secret's name alone where its vault isn't known", () => {
    const { container } = render(
      <BindingName binding={{ ...unregistered, vaultUri: "" }} form="inline" />,
    );
    expect(container).toHaveTextContent(/^test-secret$/);
  });

  it("puts the vault on a line of its own above the secret's name, in a cell", () => {
    render(
      <BindingName binding={onVault} form="stacked">
        <a href="#b">test-secret</a>
      </BindingName>,
    );
    const vault = screen.getByText("contoso-prod");
    const name = screen.getByRole("link", { name: "test-secret" });
    expect(vault.compareDocumentPosition(name) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // One line, cut, with no width of its own, so it doesn't widen a table.
    expect(vault).toHaveAttribute("data-lines", "1");
    expect(vault).toHaveClass("text-xs", "text-fg-2", "contain-inline-size");
  });

  it("on one line, keeps no more of the vault than its own text, once it's measured", () => {
    // jsdom lays nothing out, and has no Range.getBoundingClientRect: here
    // the vault's text is 80px, narrower than 13ch.
    Object.defineProperty(Range.prototype, "getBoundingClientRect", {
      configurable: true,
      value: () => DOMRect.fromRect({ width: 79.4, height: 16 }),
    });
    onTestFinished(() => {
      Reflect.deleteProperty(Range.prototype, "getBoundingClientRect");
    });
    const { container } = render(
      <BindingName
        binding={{ ...onVault, registeredVault: { name: "kv-ui-lit-dev" } }}
        form="inline"
        oneLine
      />,
    );
    const vault = container.firstElementChild?.firstElementChild as HTMLElement;
    // At most its own width, so its box never runs past its text and no gap
    // opens before the slash.
    expect(vault.style.minWidth).toBe("min(13ch, 80px)");
    expect(vault).not.toHaveClass("min-w-[13ch]");
    expect(vault).toHaveClass("shrink-[1000]");
  });

  it("on one line, never cuts a vault of 12 characters, however wide, once it's measured", () => {
    Object.defineProperty(Range.prototype, "getBoundingClientRect", {
      configurable: true,
      value: () => DOMRect.fromRect({ width: 140, height: 16 }),
    });
    onTestFinished(() => {
      Reflect.deleteProperty(Range.prototype, "getBoundingClientRect");
    });
    const { container } = render(
      <BindingName
        binding={{ ...onVault, registeredVault: { name: "WMWMWMWMWMWM" } }}
        form="inline"
        oneLine
      />,
    );
    const vault = container.firstElementChild?.firstElementChild as HTMLElement;
    expect(vault).toHaveClass("shrink-0");
    expect(vault).not.toHaveClass("shrink-[1000]");
    expect(vault.style.minWidth).toBe("");
  });

  it("on one line, cuts the vault first, and has the whole name in its title only while cut", () => {
    const widths = vi
      .spyOn(HTMLElement.prototype, "scrollWidth", "get")
      .mockImplementation(function (this: HTMLElement) {
        return this.textContent === "contoso-production-eu" ? 200 : 10;
      });
    const client = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(100);
    const long = { ...onVault, registeredVault: { name: "contoso-production-eu" } };
    const { container, rerender } = render(<BindingName binding={long} form="inline" oneLine />);
    const line = container.firstElementChild as HTMLElement;
    expect(line).toHaveAttribute("title", "contoso-production-eu / test-secret");
    const [vault, separator, secret] = [...line.children];
    expect(vault).toHaveClass("truncate", "shrink-[1000]", "min-w-[13ch]");
    expect(separator).toHaveClass("shrink-0");
    expect(secret).toHaveClass("truncate", "min-w-0");
    // A vault of 12 characters or fewer isn't cut at all.
    rerender(<BindingName binding={onVault} form="inline" oneLine />);
    expect(line.firstElementChild).toHaveClass("shrink-0");
    expect(line).not.toHaveAttribute("title");
    widths.mockRestore();
    client.mockRestore();
  });
});
