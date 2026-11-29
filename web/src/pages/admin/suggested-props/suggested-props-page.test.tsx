import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { vSuggestedProp } from "@/mocks/builders";
import { competitionsHandlers } from "@/mocks/competitions";
import { competitions as comps, users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { suggestedPropsHandlers } from "@/mocks/suggested-props";
import { server } from "@/mocks/server";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });

const rejected = vSuggestedProp({
  id: 3,
  prop_text: "Aliens will land",
  status: "rejected",
  decided_at: new Date("2026-02-25T09:00:00Z"),
  decided_by_name: users.admin.name,
});

async function open(url = "/admin/suggested-props", handlers = admin()) {
  const user = userEvent.setup();
  const view = renderApp(url, { handlers });
  await screen.findByRole("heading", { level: 1, name: "Suggested props" });
  return { user, ...view };
}

const search = (router: { state: { location: { search: string } } }) =>
  router.state.location.search;

describe("/admin/suggested-props", () => {
  it("renders the pending queue and the closed reviewed section from the default handlers", async () => {
    await open();
    expect(await screen.findByText("The city will approve the new bike lane")).toBeInTheDocument();
    expect(screen.getByText("In review").textContent).toBe("In review · 1");
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    expect(
      screen.getByText(
        "Propositions forecasters have sent in. Accept one that is going into a season and reject one that is not; either can be changed later.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Mel Member", { selector: ".who" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Accept" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reject" })).toBeInTheDocument();
    // The reviewed one is behind its disclosure.
    expect(screen.queryByText("The league will expand by two teams")).not.toBeInTheDocument();
    const toggle = screen.getByRole("button", { name: /Reviewed · 1/ });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
  });

  it("prints its own loading line while the queue is on its way", async () => {
    renderApp("/admin/suggested-props", { handlers: admin() });
    expect(await screen.findByText("Loading suggestions…")).toBeInTheDocument();
    await screen.findByText("The city will approve the new bike lane");
  });

  it("says nobody has suggested a prop when the list is empty", async () => {
    await open("/admin/suggested-props", [...suggestedPropsHandlers([]), ...admin()]);
    expect(await screen.findByText("Nobody has suggested a prop yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Reviewed/ })).not.toBeInTheDocument();
  });

  it("says nothing is left when everything has been reviewed", async () => {
    await open("/admin/suggested-props", [...suggestedPropsHandlers([rejected]), ...admin()]);
    expect(await screen.findByText("Nothing left to review.")).toBeInTheDocument();
    expect(screen.getByText("In review").textContent).toBe("In review · 0");
  });

  it("prints the API's message in place of the queue when the read fails", async () => {
    await open("/admin/suggested-props", [
      failEndpoint("get", "/suggested-props", 500, "DATABASE_ERROR", "Failed to fetch suggested props"),
      ...admin(),
    ]);
    expect(await screen.findByText("Failed to fetch suggested props")).toHaveClass("failed");
    expect(screen.getByText("In review").textContent).toBe("In review");
  });

  it("renders a suggestion's notes as markdown under a Notes label", async () => {
    await open("/admin/suggested-props", [
      ...suggestedPropsHandlers([vSuggestedProp({ id: 9, notes: "See **this** thread" })]),
      ...admin(),
    ]);
    const notes = (await screen.findByText("Notes")).closest(".notes") as HTMLElement;
    expect(notes.querySelector("strong")?.textContent).toBe("this");
  });

  describe("the reviewed section and ?reviewed=", () => {
    it("opens to everything reviewed, writing ?reviewed=all with replace", async () => {
      const { user, router } = await open();
      await user.click(await screen.findByRole("button", { name: /Reviewed · 1/ }));
      expect(search(router)).toBe("?reviewed=all");
      expect(await screen.findByText("The league will expand by two teams")).toBeInTheDocument();
      expect(screen.getByText("accepted", { selector: ".word" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Reviewed · 1/ })).toHaveAttribute("aria-expanded", "true");
      // Opening replaced the entry rather than adding one.
      expect(router.state.historyAction).toBe("REPLACE");
    });

    it("closes again and drops the parameter", async () => {
      const { user, router } = await open("/admin/suggested-props?reviewed=all");
      await user.click(await screen.findByRole("button", { name: /Reviewed · 1/ }));
      expect(search(router)).toBe("");
      expect(screen.queryByText("The league will expand by two teams")).not.toBeInTheDocument();
    });

    it("filters to accepted or rejected and keeps the whole count", async () => {
      const { user, router } = await open("/admin/suggested-props?reviewed=all", [
        ...suggestedPropsHandlers([vSuggestedProp({ id: 1 }), vSuggestedProp({ id: 2, prop_text: "Accepted claim", status: "accepted", decided_at: new Date("2026-02-22T09:00:00Z"), decided_by_name: "Ada Admin" }), rejected]),
        ...admin(),
      ]);
      await screen.findByText("Accepted claim");
      expect(screen.getByRole("button", { name: /Reviewed · 2/ })).toBeInTheDocument();
      // Most recent decision first.
      const claims = [...document.querySelectorAll(".sug .claim")].map((n) => n.textContent);
      expect(claims.slice(1)).toEqual(["Aliens will land", "Accepted claim"]);

      await user.click(screen.getByRole("button", { name: "Rejected" }));
      expect(search(router)).toBe("?reviewed=rejected");
      expect(screen.getByRole("button", { name: "Rejected" })).toHaveAttribute("aria-pressed", "true");
      expect(screen.queryByText("Accepted claim")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Reviewed · 2/ })).toBeInTheDocument();

      await user.click(screen.getByRole("button", { name: "Accepted" }));
      expect(search(router)).toBe("?reviewed=accepted");
      expect(screen.getByText("Accepted claim")).toBeInTheDocument();
    });

    it("says Nothing accepted. when the filter matches nothing", async () => {
      await open("/admin/suggested-props?reviewed=accepted", [...suggestedPropsHandlers([vSuggestedProp({ id: 1 }), rejected]), ...admin()]);
      expect(await screen.findByText("Nothing accepted.")).toBeInTheDocument();
    });

    it("reads a stale or hand-typed value as closed", async () => {
      await open("/admin/suggested-props?reviewed=bogus");
      await screen.findByText("The city will approve the new bike lane");
      expect(screen.getByRole("button", { name: /Reviewed · 1/ })).toHaveAttribute("aria-expanded", "false");
    });
  });

  describe("deciding", () => {
    it("rejects a pending suggestion, silently, and refetches", async () => {
      const put = recorder("put", "/suggested-props/:id/status");
      const { user } = await open("/admin/suggested-props", [put.handler, ...admin()]);
      await user.click(await screen.findByRole("button", { name: "Reject" }));
      await waitFor(() => expect(put.calls).toHaveLength(1));
      expect(put.calls[0]).toMatchObject({ path: "/suggested-props/1/status", body: { status: "rejected" } });
      // No offer to write a prop for a rejection, and no toast.
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.queryByText("Success")).not.toBeInTheDocument();
    });

    it("offers to create the prop after an accept, and opens the new-prop form with ?from=", async () => {
      const put = recorder("put", "/suggested-props/:id/status");
      const { user, router } = await open("/admin/suggested-props", [put.handler, ...admin()]);
      await user.click(await screen.findByRole("button", { name: "Accept" }));
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).getByText("Create a prop now?")).toBeInTheDocument();
      expect(dialog).toHaveTextContent(
        `This will open the new prop form for ${comps.private.name}, with the claim and notes filled in.`,
      );
      expect(put.calls[0].body).toEqual({ status: "accepted" });
      await user.click(within(dialog).getByRole("button", { name: new RegExp(comps.private.name) }));
      await waitFor(() =>
        expect(router.state.location.pathname + router.state.location.search).toBe(
          `/competitions/${comps.private.id}/props/new?from=1`,
        ),
      );
    });

    it("asks where it goes when there are several writable competitions, and can be dismissed", async () => {
      const { user } = await open("/admin/suggested-props", [
        ...competitionsHandlers({ writable: [comps.private, comps.open] }),
        ...admin(),
      ]);
      await user.click(await screen.findByRole("button", { name: "Accept" }));
      const dialog = await screen.findByRole("dialog");
      expect(dialog).toHaveTextContent("Pick where it goes and the new prop form opens with the claim and notes filled in.");
      expect(within(dialog).getAllByRole("button", { name: /Season|Pool/ })).toHaveLength(2);
      await user.click(within(dialog).getByRole("button", { name: "Not now" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("makes no offer when there is nowhere to write a prop", async () => {
      const { user } = await open("/admin/suggested-props", [...competitionsHandlers({ writable: [] }), ...admin()]);
      const put = recorder("put", "/suggested-props/:id/status");
      server.use(put.handler);
      await user.click(await screen.findByRole("button", { name: "Accept" }));
      await waitFor(() => expect(put.calls).toHaveLength(1));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    it("reverses a decision with 'instead', reopens with null, and offers on the way back to accepted", async () => {
      const put = recorder("put", "/suggested-props/:id/status");
      const { user } = await open("/admin/suggested-props?reviewed=all", [
        put.handler,
        ...suggestedPropsHandlers([vSuggestedProp({ id: 1, status: "accepted", decided_at: new Date("2026-02-22T09:00:00Z"), decided_by_name: "Ada Admin" }), rejected]),
        ...admin(),
      ]);
      const accepted = (await screen.findByText("The city will approve the new bike lane")).closest(".sug") as HTMLElement;
      expect(within(accepted).getByText("accepted", { selector: ".word" }).parentElement).toHaveTextContent("accepted by Ada Admin ·");
      await user.click(within(accepted).getByRole("button", { name: "Reject instead" }));
      await waitFor(() => expect(put.calls).toHaveLength(1));
      expect(put.calls[0].body).toEqual({ status: "rejected" });
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

      const was = (screen.getByText("Aliens will land")).closest(".sug") as HTMLElement;
      await user.click(within(was).getByRole("button", { name: "Reopen" }));
      await waitFor(() => expect(put.calls).toHaveLength(2));
      expect(put.calls[1]).toMatchObject({ path: "/suggested-props/3/status", body: { status: null } });

      // The rows are redrawn after each refetch, so look the row up again.
      const again = (screen.getByText("Aliens will land")).closest(".sug") as HTMLElement;
      await user.click(within(again).getByRole("button", { name: "Accept instead" }));
      expect(await screen.findByRole("dialog")).toBeInTheDocument();
      expect(put.calls[2].body).toEqual({ status: "accepted" });
    });

    it("shows nothing when the decision is refused (as the old page did)", async () => {
      const { user } = await open("/admin/suggested-props", [
        failEndpoint("put", "/suggested-props/:id/status", 403, "UNAUTHORIZED", "Only admins can review suggested props"),
        ...admin(),
      ]);
      await user.click(await screen.findByRole("button", { name: "Reject" }));
      await waitFor(() => expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled());
      expect(screen.queryByText("Only admins can review suggested props")).not.toBeInTheDocument();
      // Still pending.
      expect(screen.getByText("In review").textContent).toBe("In review · 1");
    });
  });
});
