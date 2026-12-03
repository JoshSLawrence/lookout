import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import type { AccountSummary } from "../api/client";
import { handlers } from "../test/handlers";
import { trackQueryClient } from "../test/queryClients";
import { server } from "../test/server";
import { MemberSearch } from "./MemberSearch";

function person(n: number, displayName: string, email: string | null = null): AccountSummary {
  return {
    id: `99999999-0000-4000-8000-${String(n).padStart(12, "0")}`,
    displayName,
    email,
    username: null,
  };
}

const ana = person(1, "Ana Andersson", "ana@contoso.example");
const anders = person(2, "Anders Berg");
const ian = person(3, "Ian Brook");
const lookout = { id: "system", displayName: "Lookout (system)", email: null, username: null };

function renderWithQueries(ui: React.ReactNode) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>);
}

/** A MemberSearch for a filter: it empties on picking, and shows who's picked. */
function Filter({ also }: { also?: AccountSummary[] }) {
  const [picked, setPicked] = useState<AccountSummary>();
  return (
    <>
      <MemberSearch
        orgSlug="contoso"
        label="Actor"
        also={also}
        value={undefined}
        clearOnPick
        onChange={setPicked}
      />
      <p data-testid="picked">{picked?.displayName ?? "nobody"}</p>
    </>
  );
}

const box = () => screen.getByRole("combobox", { name: "Actor" });
const optionNames = () =>
  within(screen.getByRole("listbox", { name: "Actor", hidden: true }))
    .queryAllByRole("option", { hidden: true })
    .map((o) => o.querySelector(".font-medium")?.textContent);
const marks = (name: RegExp) =>
  [...screen.getByRole("option", { name }).querySelectorAll("mark")].map((m) => m.textContent);

describe("MemberSearch", () => {
  it("lists close matches after the matches, unmarked, and says so", async () => {
    server.use(handlers.searchMembers({ accounts: [anders], closeMatches: [ana] }));
    renderWithQueries(<Filter />);
    await userEvent.type(box(), "anders");
    expect(await screen.findByText("1 member matches, and 1 more is close.")).toBeInTheDocument();
    expect(optionNames()).toEqual(["Anders Berg", "Ana Andersson"]);
    expect(marks(/Anders Berg/)).toEqual(["Anders"]);
    expect(marks(/Ana Andersson/)).toEqual([]);
  });

  it("says when every result is only close", async () => {
    server.use(handlers.searchMembers({ accounts: [], closeMatches: [ana, anders] }));
    renderWithQueries(<Filter />);
    await userEvent.type(box(), "andersn");
    expect(
      await screen.findByText("Nothing matches “andersn” exactly. These are close."),
    ).toBeInTheDocument();
    expect(optionNames()).toEqual(["Ana Andersson", "Anders Berg"]);
  });

  it("says no members match exactly when someone else listed may", async () => {
    server.use(handlers.searchMembers({ accounts: [], closeMatches: [ana] }));
    renderWithQueries(<Filter also={[lookout]} />);
    await userEvent.type(box(), "look");
    expect(
      await screen.findByText("No members match “look” exactly. These are close."),
    ).toBeInTheDocument();
    expect(optionNames()).toEqual(["Lookout (system)", "Ana Andersson"]);
  });

  it("narrows what's listed to what's typed while the server answers it", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/member-search", async ({ request }) => {
        const q = new URL(request.url).searchParams.get("q");
        if (q === "and") await held;
        return HttpResponse.json({
          accounts: q === "and" ? [ana, anders] : [ana, ian],
          closeMatches: [],
        });
      }),
    );
    renderWithQueries(<Filter />);
    await userEvent.type(box(), "an");
    await screen.findByText("2 members match.");
    expect(optionNames()).toEqual(["Ana Andersson", "Ian Brook"]);

    // Ian Brook hasn't "and" in him, so he goes at once; Ana stays, marked
    // as typed now.
    await userEvent.type(box(), "d");
    expect(optionNames()).toEqual(["Ana Andersson"]);
    expect(marks(/Ana Andersson/)).toEqual(["And"]);
    expect(screen.getByText("Searching…")).toBeInTheDocument();

    release();
    await screen.findByText("2 members match.");
    expect(optionNames()).toEqual(["Ana Andersson", "Anders Berg"]);
  });

  it("offers who else may be picked, first, while what's typed is in their name", async () => {
    server.use(handlers.searchMembers({ accounts: [] }));
    renderWithQueries(<Filter also={[lookout]} />);
    await userEvent.type(box(), "sys");
    // Lookout is listed, but isn't a member, so isn't counted as one.
    await screen.findByText("No members match “sys”.");
    expect(optionNames()).toEqual(["Lookout (system)"]);
    await userEvent.clear(box());
    await userEvent.type(box(), "anders");
    await screen.findByText("No members match “anders”.");
  });

  it("empties the box on picking, for a filter that shows who's picked", async () => {
    server.use(handlers.searchMembers({ accounts: [ana] }));
    renderWithQueries(<Filter />);
    await userEvent.type(box(), "ana");
    await userEvent.click(await screen.findByRole("option", { name: /Ana Andersson/ }));
    expect(screen.getByTestId("picked")).toHaveTextContent("Ana Andersson");
    expect(box()).toHaveValue("");
    await waitFor(() => {
      expect(box()).toHaveAttribute("aria-expanded", "false");
    });
    expect(box()).toHaveFocus();
  });
});
