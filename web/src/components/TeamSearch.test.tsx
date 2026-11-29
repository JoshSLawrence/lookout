import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { contoso, fabrikam, handlers, manyTeams } from "../test/handlers";
import { server } from "../test/server";
import { TeamSearch, type TeamRef } from "./TeamSearch";

function renderWithQueries(ui: React.ReactNode) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>);
}

/** A choose-one TeamSearch, which shows the Team chosen. */
function ChooseOne({ initial, manageable = false }: { initial?: TeamRef; manageable?: boolean }) {
  const [team, setTeam] = useState(initial);
  return (
    <>
      <TeamSearch
        orgSlug={manageable ? "fabrikam" : "contoso"}
        label="Team"
        manageable={manageable}
        value={team}
        onChange={setTeam}
      />
      <p data-testid="chosen">{team?.name ?? "none"}</p>
      <button type="button">After</button>
    </>
  );
}

const combobox = () => screen.getByRole("combobox", { name: "Team" });
const options = () =>
  within(screen.getByRole("listbox", { name: "Team" }))
    .getAllByRole("option")
    .map((o) => o.textContent);
const settled = () =>
  waitFor(() => {
    expect(screen.getByRole("listbox", { name: "Team" })).not.toHaveAttribute("aria-busy");
  });

describe("TeamSearch", () => {
  it("asks for the best matches, at most 8, and says when more match", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(30);
    server.use(handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)));
    renderWithQueries(<ChooseOne />);

    await userEvent.type(combobox(), "team 00");
    expect(await screen.findByRole("option", { name: "Team 0001" })).toBeInTheDocument();
    await settled();
    expect(options()).toHaveLength(8);
    // Under the options, and in the live region.
    expect(
      screen.getAllByText("Showing 8 of 30 Teams. Type more of a name to find the others."),
    ).toHaveLength(2);
    // Nothing was asked for before anything was typed, nor for the first
    // letters alone.
    expect(asked.map((q) => [q.get("q"), q.get("match"), q.get("limit")])).toEqual([
      ["team 00", "fuzzy", "8"],
    ]);
  });

  it("lists the chosen Team first on ↓, then the first by name, with no search typed", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(20);
    const chosen = teams[14] as TeamRef;
    server.use(handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)));
    renderWithQueries(<ChooseOne initial={{ id: chosen.id, name: chosen.name }} />);
    expect(combobox()).toHaveValue("Team 0015");
    expect(combobox()).toHaveAttribute("data-picked");

    await userEvent.click(combobox());
    // Focus alone opens nothing, and asks for nothing.
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    expect(asked).toEqual([]);
    await userEvent.keyboard("{ArrowDown}");
    await settled();
    expect(options()).toEqual([
      "Team 0015",
      ...["0001", "0002", "0003", "0004", "0005", "0006", "0007"].map((n) => `Team ${n}`),
    ]);
    expect(screen.getByRole("option", { name: "Team 0015" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(asked.map((q) => q.get("q"))).toEqual([null]);
  });

  it("clears the choice once its name changes, and chooses an exact name as focus leaves", async () => {
    server.use(handlers.teams({ teams: manyTeams(20) }));
    renderWithQueries(<ChooseOne initial={{ id: "x", name: "Team 0015" }} />);
    await userEvent.click(combobox());
    await userEvent.keyboard("team 0003");
    expect(screen.getByTestId("chosen")).toHaveTextContent("none");
    expect(combobox()).not.toHaveAttribute("data-picked");
    await screen.findByRole("option", { name: "Team 0003" });
    await settled();
    await userEvent.tab();
    expect(screen.getByTestId("chosen")).toHaveTextContent("Team 0003");
    expect(combobox()).toHaveValue("Team 0003");

    // Anything else is cleared as focus leaves.
    await userEvent.click(combobox());
    await userEvent.keyboard("team 00");
    await screen.findByRole("option", { name: "Team 0001" });
    await userEvent.tab();
    expect(screen.getByTestId("chosen")).toHaveTextContent("none");
    expect(combobox()).toHaveValue("");
  });

  it("offers a Team owner only the Teams they own, matched by the API", async () => {
    const asked: URLSearchParams[] = [];
    const on = manyTeams(12).map((t, i) => ({
      ...t,
      myRole: i % 3 === 0 ? ("owner" as const) : ("member" as const),
      canManage: i % 3 === 0,
    }));
    server.use(
      handlers.getOrganization(fabrikam),
      handlers.teams({ teams: on }, (r) => asked.push(new URL(r.url).searchParams)),
    );
    renderWithQueries(<ChooseOne manageable />);
    await userEvent.type(combobox(), "team");
    expect(await screen.findByRole("option", { name: "Team 0001" })).toBeInTheDocument();
    await settled();
    expect(options()).toEqual(["Team 0001", "Team 0004", "Team 0007", "Team 0010"]);
    expect(screen.getByText("4 Teams match.")).toBeInTheDocument();
    expect(asked.map((q) => [q.get("q"), q.get("mine"), q.get("match"), q.get("limit")])).toEqual([
      ["team", "true", "fuzzy", "500"],
    ]);
  });

  it("asks an Organization admin's search for as many more as it leaves out", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(20);
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)),
    );
    renderWithQueries(
      <TeamSearch
        orgSlug="contoso"
        label="Team"
        clearOnPick
        exclude={new Set([teams[0]?.id ?? "", teams[2]?.id ?? ""])}
        onChange={() => undefined}
      />,
    );
    await userEvent.type(combobox(), "team");
    await screen.findByRole("option", { name: "Team 0002" });
    await settled();
    expect(options()).toEqual(
      ["0002", "0004", "0005", "0006", "0007", "0008", "0009", "0010"].map((n) => `Team ${n}`),
    );
    expect(asked.map((q) => q.get("limit"))).toEqual(["10"]);
    // Those left out aren't counted.
    expect(
      screen.getAllByText("Showing 8 of 18 Teams. Type more of a name to find the others."),
    ).toHaveLength(2);
  });

  it("says when nothing matches, and when there's nothing to choose from", async () => {
    server.use(handlers.teams({ teams: manyTeams(3) }));
    renderWithQueries(
      <TeamSearch
        orgSlug="contoso"
        label="Team"
        clearOnPick
        exclude={new Set(manyTeams(3).map((t) => t.id))}
        onChange={() => undefined}
      />,
    );
    await userEvent.type(combobox(), "zebra");
    expect(await screen.findAllByText("No Teams match “zebra”.")).toHaveLength(2);
    expect(combobox()).toHaveAttribute("aria-expanded", "false");

    await userEvent.clear(combobox());
    await userEvent.keyboard("{ArrowDown}");
    expect(await screen.findAllByText("No Teams to choose from.")).toHaveLength(2);
  });

  it("shows why the search failed under the input, with no list", async () => {
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams", () =>
        HttpResponse.json(
          { code: "bad_request", message: "Lookout couldn't search the Teams. Try again." },
          { status: 400 },
        ),
      ),
    );
    renderWithQueries(<ChooseOne />);
    await userEvent.type(combobox(), "pay");
    expect(await screen.findByText(/couldn't search the Teams/)).toBeInTheDocument();
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(screen.queryByText("Searching…")).toBeNull();
  });
});
