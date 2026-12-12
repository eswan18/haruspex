import { screen, waitFor } from "@testing-library/react";
import type { HttpHandler } from "msw";
import { describe, expect, it } from "vitest";

import { competitionMembersHandlers } from "@/mocks/competition-members";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { holdRequests, recordRequests } from "@/test/request-log";
import { renderApp } from "@/test/render";

/*
 * The competition pages start the reads their bodies need together with the
 * gate's own, rather than once the gate has decided: none of them needs the
 * competition row, only its id from the URL. Each case holds one of the gate's
 * reads and checks that the body's reads have already gone out, that nothing
 * but the loading sheet is drawn meanwhile, and that each read is made once.
 */

const loadingSheet = () => screen.queryByRole("status", { name: "Loading competition" });

interface Case {
  url: string;
  /** The gate's read to hold. */
  hold: string;
  /** Reads that must already be on their way while it is held. */
  during: string[];
  /** Reads that genuinely wait for the held one (made once it answers). */
  after?: string[];
  handlers?: HttpHandler[];
  user?: typeof users.member;
}

const member = (role: "admin" | "forecaster" | null) =>
  competitionMembersHandlers({ role });

const cases: Case[] = [
  {
    url: "/competitions/1",
    hold: "/competitions/1",
    during: ["/competitions/1/scores", "/props/with-forecasts", "/competitions/1/role"],
  },
  {
    url: "/competitions/2",
    hold: "/competitions/2",
    during: ["/competitions/2/scores", "/props/with-forecasts", "/competitions/2/role"],
    // Only a private competition has members to count: that waits for E3.
    after: ["/competitions/2/member-count"],
    handlers: member("forecaster"),
  },
  {
    url: "/competitions/1/standings",
    hold: "/competitions/1",
    during: ["/competitions/1/scores", "/categories", "/competitions/1/benchmarks"],
  },
  {
    url: "/competitions/1/forecast-stats",
    hold: "/competitions/1",
    during: ["/forecasts"],
  },
  {
    url: "/competitions/1/props/open",
    hold: "/competitions/1",
    during: ["/props/with-forecasts", "/competitions/1/role"],
  },
  {
    url: "/competitions/1/props/awaiting",
    hold: "/competitions/1",
    during: ["/props/with-forecasts"],
  },
  {
    url: "/competitions/1/props/resolved",
    hold: "/competitions/1",
    during: ["/props/with-forecasts"],
  },
  {
    url: "/competitions/1/props/11",
    hold: "/competitions/1",
    during: ["/props/11", "/forecasts", "/competitions/1/role"],
  },
  {
    url: "/competitions/1/forecast",
    hold: "/competitions/1",
    during: ["/props/with-forecasts"],
  },
  {
    // A private competition's roster waits for E3 (only a private one has
    // one) but not for the gate's role read.
    url: "/competitions/2/members",
    hold: "/competitions/2/role",
    during: ["/competitions/2/members"],
    handlers: member("admin"),
  },
  {
    // Not behind the gate, but the same waterfall: E3, then E8, then the rest.
    url: "/competitions/1/props/new",
    hold: "/competitions/1",
    during: ["/competitions/1/role", "/categories"],
    user: users.admin,
  },
];

describe("competition pages start their reads beside the gate's", () => {
  for (const c of cases) {
    it(c.url, async () => {
      const requests = recordRequests();
      const held = holdRequests(c.hold);
      renderApp(c.url, {
        handlers: [
          held.handler,
          ...(c.handlers ?? []),
          ...sessionHandlers({ user: c.user ?? users.member }),
        ],
      });

      await waitFor(() => {
        for (const path of c.during) expect(requests.paths()).toContain(path);
      });
      expect(requests.count(c.hold)).toBe(1);
      for (const path of c.after ?? []) expect(requests.count(path)).toBe(0);
      // Nothing of the page is drawn before the gate has decided.
      expect(loadingSheet()).toBeInTheDocument();

      held.release();
      await waitFor(() => expect(loadingSheet()).not.toBeInTheDocument());
      await waitFor(() => {
        for (const path of c.after ?? []) expect(requests.count(path)).toBe(1);
      });
      for (const path of [c.hold, ...c.during]) {
        expect(requests.count(path), path).toBe(1);
      }
    });
  }
});

describe("refusals are unchanged by the early reads", () => {
  it("a reader who is not a member of a private competition gets the one refusal sheet and no toast", async () => {
    const requests = recordRequests();
    renderApp("/competitions/2", {
      handlers: [...member(null), ...sessionHandlers({ user: users.member })],
    });
    await screen.findByRole("heading", { level: 1, name: "Private Competition" });
    expect(screen.getByText("You are not a member of this competition.")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /Office Pool/ })).not.toBeInTheDocument();
    expect(document.querySelectorAll(".hxstop")).toHaveLength(1);
    expect(document.querySelector(".riso-toast")).toBeNull();
    // The body's reads went out beside the gate's (the API answers them as it
    // sees fit) and nothing was drawn from them; the role was read once.
    expect(requests.count("/competitions/2/role")).toBe(1);
  });

  it("a failed body read is reported once, after the gate opens, and not read again on the way in", async () => {
    const requests = recordRequests();
    const held = holdRequests("/competitions/1");
    renderApp("/competitions/1", {
      handlers: [
        held.handler,
        failEndpoint("get", "/competitions/1/scores", 500, "DATABASE_ERROR", "Failed to retrieve scores"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    // The failing read (tests do not retry) fails while the gate is undecided.
    await waitFor(() => expect(requests.count("/competitions/1/scores")).toBe(1));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(loadingSheet()).toBeInTheDocument();
    expect(screen.queryByText("Failed to retrieve scores")).not.toBeInTheDocument();

    held.release();
    expect(await screen.findByText("Failed to retrieve scores")).toBeInTheDocument();
    expect(document.querySelectorAll(".hxstop")).toHaveLength(1);
    expect(document.querySelector(".riso-toast")).toBeNull();
    // The body did not ask again on mounting over the failed read.
    expect(requests.count("/competitions/1/scores")).toBe(1);
  });

  it("on the new-prop page a failed role read waits for the competition read, as before", async () => {
    const held = holdRequests("/competitions/99");
    renderApp("/competitions/99/props/new", {
      handlers: [
        held.handler,
        failEndpoint("get", "/competitions/99/role", 403, "UNAUTHORIZED", "Nope"),
        ...sessionHandlers({ user: users.admin }),
      ],
    });
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(screen.queryByText("Nope")).not.toBeInTheDocument();
    expect(loadingSheet()).toBeInTheDocument();
    held.release();
    // The competition read's own refusal decides, as when E8 waited for E3.
    expect(await screen.findByRole("heading", { level: 1, name: "Competition not found" })).toBeInTheDocument();
    expect(screen.queryByText("Nope")).not.toBeInTheDocument();
  });
});
