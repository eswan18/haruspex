import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { config } from "@/mocks/fixtures";
import { sessionHandlers } from "@/mocks/handlers";
import { users } from "@/mocks/fixtures";
import { renderApp } from "@/test/render";

describe("/help", () => {
  it("renders from the default mock API, with the MCP URL from /config", async () => {
    renderApp("/help");
    expect(await screen.findByRole("heading", { level: 1, name: "Help" })).toBeInTheDocument();
    expect(await screen.findByText(config.mcp_url!)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "suggest ideas" })).toHaveAttribute("href", "/props/suggest");
    expect(screen.getByRole("link", { name: "Account Settings" })).toHaveAttribute("href", "/account");
  });

  it("is open to a signed-out visitor", async () => {
    renderApp("/help", { handlers: sessionHandlers({ user: null }) });
    expect(await screen.findByRole("heading", { level: 1, name: "Help" })).toBeInTheDocument();
  });

  it("says the assistant setup is not set up when the site has no MCP URL", async () => {
    renderApp("/help", {
      handlers: sessionHandlers({
        user: users.member,
        config: { ...config, mcp_url: null },
      }),
    });
    expect(await screen.findByText(/not set up on this site/i)).toBeInTheDocument();
    expect(screen.queryByText(/support\.claude\.com/)).not.toBeInTheDocument();
  });
});
