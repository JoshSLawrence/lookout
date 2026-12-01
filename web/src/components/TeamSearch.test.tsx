import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { contoso, fabrikam, handlers, manyTeams } from "../test/handlers";
import { trackQueryClient } from "../test/queryClients";
import { server } from "../test/server";
import { TeamSearch, type TeamRef } from "./TeamSearch";

function renderWithQueries(ui: React.ReactNode) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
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
    // letters alone. It's the one search: no match=fuzzy.
    expect(asked.map((q) => [q.get("q"), q.get("match"), q.get("limit")])).toEqual([
      ["team 00", null, "8"],
    ]);
    // Each word typed is marked where it matched.
    const first = screen.getByRole("option", { name: "Team 0001" });
    expect([...first.querySelectorAll("mark")].map((m) => m.textContent)).toEqual(["Team", "00"]);
  });

  it("offers the closest Teams, unmarked, when none matches, and says so", async () => {
    const teams = manyTeams(2).map((t, i) => ({
      ...t,
      name: ["Payments Platform", "Identity"][i] ?? t.name,
    }));
    server.use(
      handlers.teams({
        teams,
        close: (q) => (q === "paymnts" ? teams.slice(0, 1) : []),
      }),
    );
    renderWithQueries(<ChooseOne />);

    await userEvent.type(combobox(), "paymnts");
    const option = await screen.findByRole("option", { name: "Payments Platform" });
    await settled();
    expect(option.querySelector("mark")).toBeNull();
    // Under the options, and in the live region.
    expect(screen.getAllByText("Nothing matches “paymnts” exactly. These are close.")).toHaveLength(
      2,
    );
    expect(screen.queryByText(/No Teams match/)).toBeNull();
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

  it("chooses an exact name left before its results arrive, once they do", async () => {
    server.use(handlers.teams({ teams: manyTeams(20) }));
    renderWithQueries(<ChooseOne />);
    // Tab within the wait before searching.
    await userEvent.type(combobox(), "team 0015");
    await userEvent.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
    expect(combobox()).toHaveValue("team 0015");
    await waitFor(() => {
      expect(screen.getByTestId("chosen")).toHaveTextContent("Team 0015");
    });
    expect(combobox()).toHaveValue("Team 0015");
    expect(combobox()).toHaveAttribute("data-picked");
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });

  it("waits for an exact name's own results, not those listed for what was typed before", async () => {
    server.use(handlers.teams({ teams: manyTeams(20) }));
    renderWithQueries(<ChooseOne />);
    await userEvent.type(combobox(), "team 00");
    await screen.findByRole("option", { name: "Team 0001" });
    await settled();
    // The first 8 are listed, and Team 0015 isn't one of them.
    expect(options()).not.toContain("Team 0015");
    await userEvent.type(combobox(), "15");
    await userEvent.tab();
    await waitFor(() => {
      expect(screen.getByTestId("chosen")).toHaveTextContent("Team 0015");
    });
  });

  it("clears text that isn't a Team's name once its results arrive", async () => {
    server.use(handlers.teams({ teams: manyTeams(20) }));
    renderWithQueries(<ChooseOne />);
    await userEvent.type(combobox(), "team 0099");
    await userEvent.tab();
    await waitFor(() => {
      expect(combobox()).toHaveValue("");
    });
    expect(screen.getByTestId("chosen")).toHaveTextContent("none");
  });

  it("chooses nothing once focus is back before the results arrive, nor after Escape clears it", async () => {
    const asked: string[] = [];
    server.use(handlers.teams({ teams: manyTeams(20) }, (r) => asked.push(r.url)));
    renderWithQueries(<ChooseOne />);
    await userEvent.type(combobox(), "team 0015");
    await userEvent.tab();
    // Back in it, the text is left to the person, who may type on.
    await userEvent.tab({ shift: true });
    expect(combobox()).toHaveFocus();
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByTestId("chosen")).toHaveTextContent("none");
    expect(combobox()).toHaveValue("team 0015");

    // Escape closes the list, then clears the text, so there's nothing to choose.
    await userEvent.clear(combobox());
    await userEvent.type(combobox(), "team 0016{Escape}{Escape}");
    expect(combobox()).toHaveValue("");
    await userEvent.tab();
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(screen.getByTestId("chosen")).toHaveTextContent("none");
    expect(combobox()).toHaveValue("");

    // With the list closed but the text kept, focus leaving still chooses it.
    await userEvent.click(combobox());
    await userEvent.type(combobox(), "team 0016{Escape}");
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    await userEvent.tab();
    await waitFor(() => {
      expect(screen.getByTestId("chosen")).toHaveTextContent("Team 0016");
    });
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
      ["team", "true", null, "100"],
    ]);
  });

  it("reads a Team owner's Teams a page at a time, so one they own past the first 100 is offered", async () => {
    const asked: URLSearchParams[] = [];
    // On 230 Teams, owning only the last.
    const on = manyTeams(230).map((t, i) => ({
      ...t,
      myRole: i === 229 ? ("owner" as const) : ("member" as const),
      canManage: i === 229,
    }));
    server.use(
      handlers.getOrganization(fabrikam),
      handlers.teams({ teams: on }, (r) => asked.push(new URL(r.url).searchParams)),
    );
    renderWithQueries(<ChooseOne manageable />);
    await userEvent.type(combobox(), "team");
    expect(await screen.findByRole("option", { name: "Team 0230" })).toBeInTheDocument();
    await settled();
    expect(options()).toEqual(["Team 0230"]);
    expect(asked.map((q) => [q.get("limit"), q.get("cursor")])).toEqual([
      ["100", null],
      ["100", "at100"],
      ["100", "at200"],
    ]);
  });

  it("reads past a page of 100 for as many more as it leaves out", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(150);
    server.use(
      handlers.getOrganization(contoso),
      handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)),
    );
    // The first 120 are chosen already.
    renderWithQueries(
      <TeamSearch
        orgSlug="contoso"
        label="Team"
        clearOnPick
        exclude={new Set(teams.slice(0, 120).map((t) => t.id))}
        onChange={() => undefined}
      />,
    );
    await userEvent.type(combobox(), "team");
    await screen.findByRole("option", { name: "Team 0121" });
    await settled();
    expect(options()).toEqual(
      ["0121", "0122", "0123", "0124", "0125", "0126", "0127", "0128"].map((n) => `Team ${n}`),
    );
    expect(asked.map((q) => [q.get("limit"), q.get("cursor")])).toEqual([
      ["100", null],
      ["28", "at100"],
    ]);
    // Those left out aren't counted: shown, and announced.
    expect(screen.getAllByText(/^Showing 8 of 30 Teams/)).not.toHaveLength(0);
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
