import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";

import { browser } from "@/lib/navigation";
import { NETWORK_MESSAGE } from "@/lib/thrown-error";
import { meFor, users } from "@/mocks/fixtures";
import { apiPath, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { loginPath } from "./login-redirect";
import { routes } from "./route-table";

const anonymous = () => sessionHandlers({ user: null });
const member = () => sessionHandlers({ user: users.member });
const admin = () => sessionHandlers({ user: users.admin });

const publicRoutes = routes.filter((route) => route.access === "public");
const guardedRoutes = routes.filter((route) => route.access !== "public");
const adminRoutes = routes.filter((route) => route.access === "admin");

/** Where the router ended up, as the address bar would show it. */
const address = (router: { state: { location: { pathname: string; search: string } } }) =>
  router.state.location.pathname + router.state.location.search;

describe("loginPath", () => {
  it("encodes the wanted path and query once", () => {
    expect(
      loginPath({ pathname: "/competitions/1/standings", search: "?showIncomplete=1" }),
    ).toBe("/login?redirect=%2Fcompetitions%2F1%2Fstandings%3FshowIncomplete%3D1");
  });

  it("adds no redirect for the home page", () => {
    expect(loginPath({ pathname: "/", search: "" })).toBe("/login");
  });
});

describe("guard: anonymous visitor", () => {
  it("has exactly the four public pages", () => {
    expect(publicRoutes.map((route) => route.path)).toEqual([
      "/",
      "/login",
      "/help",
      "/unsubscribe",
    ]);
  });

  it.each(publicRoutes.map((route) => [route.path, route] as const))(
    "renders the public page %s without redirecting",
    async (_path, route) => {
      const { router } = renderApp(route.example, { handlers: anonymous() });
      // `/` is the signed-out landing page now, whose h1 is the big score.
      await screen.findByRole("heading", {
        level: 1,
        name: route.path === "/" ? /never wrong/ : route.name,
      });
      expect(address(router)).toBe(route.example);
    },
  );

  it("is sent to /login with the page they wanted", async () => {
    const { router } = renderApp("/account", { handlers: anonymous() });
    await screen.findByRole("heading", { name: "Sign in" });
    expect(address(router)).toBe("/login?redirect=%2Faccount");
  });

  it("keeps the query string, encoded once (not twice, as Next's proxy did)", async () => {
    const { router } = renderApp("/competitions/1/standings?showIncomplete=1", {
      handlers: anonymous(),
    });
    await screen.findByRole("heading", { name: "Sign in" });
    expect(router.state.location.search).toBe(
      "?redirect=%2Fcompetitions%2F1%2Fstandings%3FshowIncomplete%3D1",
    );
    // One decode gives the path back.
    expect(
      new URLSearchParams(router.state.location.search).get("redirect"),
    ).toBe("/competitions/1/standings?showIncomplete=1");
  });

  it("hands that path to /oauth/login as returnUrl when they sign in", async () => {
    const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
    renderApp("/competitions/1/standings?showIncomplete=1", {
      handlers: anonymous(),
    });
    await userEvent.click(await screen.findByRole("button", { name: /Continue/ }));
    expect(assign).toHaveBeenCalledExactlyOnceWith(
      "/oauth/login?returnUrl=%2Fcompetitions%2F1%2Fstandings%3FshowIncomplete%3D1",
    );
    expect(screen.getByRole("button", { name: /Redirecting…/ })).toBeDisabled();
  });

  it.each(guardedRoutes.map((route) => [route.path, route] as const))(
    "is redirected away from %s",
    async (_path, route) => {
      const { router } = renderApp(route.example, { handlers: anonymous() });
      await screen.findByRole("heading", { name: "Sign in" });
      expect(address(router)).toBe(
        `/login?redirect=${encodeURIComponent(route.example)}`,
      );
      expect(screen.queryByText(route.path)).not.toBeInTheDocument();
    },
  );

  it("is sent to /login from a URL that does not exist, as the proxy did", async () => {
    const { router } = renderApp("/no/such/page", { handlers: anonymous() });
    await screen.findByRole("heading", { name: "Sign in" });
    expect(address(router)).toBe("/login?redirect=%2Fno%2Fsuch%2Fpage");
  });
});

describe("guard: signed-in reader", () => {
  it("sees a signed-in page", async () => {
    const { router } = renderApp("/account", { handlers: member() });
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(address(router)).toBe("/account");
  });

  it("sees /login too: there is no redirect away from it", async () => {
    const { router } = renderApp("/login", { handlers: member() });
    await screen.findByRole("heading", { name: "Sign in" });
    expect(address(router)).toBe("/login");
  });

  it("gets the 404 sheet for a URL that does not exist", async () => {
    renderApp("/no/such/page", { handlers: member() });
    await screen.findByRole("heading", { name: "Page not found" });
    expect(screen.getByText("404", { selector: ".top-ink" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Return home" })).toHaveAttribute(
      "href",
      "/",
    );
  });

  it("sees the route's loading sheet while the session is being read", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    renderApp("/account", {
      handlers: [
        http.get(apiPath("/me"), async () => {
          await held;
          return HttpResponse.json(meFor(users.member));
        }),
        ...member(),
      ],
    });
    expect(
      await screen.findByRole("status", { name: "Loading your account" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Account" })).not.toBeInTheDocument();
    release();
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(screen.queryByRole("status", { name: "Loading your account" })).not.toBeInTheDocument();
  });

  it("is shown an error, not the login page, when the session cannot be read", async () => {
    const { router } = renderApp("/account", {
      handlers: [http.get(apiPath("/me"), () => HttpResponse.error()), ...member()],
    });
    await screen.findByRole("heading", { name: NETWORK_MESSAGE });
    expect(address(router)).toBe("/account");
  });
});

describe("guard: the admin area", () => {
  it.each(adminRoutes.map((route) => [route.path, route] as const))(
    "refuses a signed-in non-admin at %s, in place",
    async (_path, route) => {
      const { router } = renderApp(route.example, { handlers: member() });
      await screen.findByRole("heading", { name: "No access" });
      expect(screen.getByText("Only admins can see this page.")).toBeInTheDocument();
      expect(screen.getByText("Locked", { selector: ".top-ink" })).toBeInTheDocument();
      // A refusal, not a redirect.
      expect(address(router)).toBe(route.example);
      expect(screen.queryByText(route.path)).not.toBeInTheDocument();
    },
  );

  it("lets a site admin in", async () => {
    renderApp("/admin", { handlers: admin() });
    await screen.findByRole("heading", { level: 1, name: "Admin" });
    expect(screen.queryByRole("heading", { name: "No access" })).not.toBeInTheDocument();
  });

  it("refuses an admin who is viewing as someone else", async () => {
    // While impersonating, /me is the target, with is_admin false.
    renderApp("/admin/users", {
      handlers: sessionHandlers({ user: users.member, impersonating: true }),
    });
    await screen.findByRole("heading", { name: "No access" });
  });

  it("sends an anonymous visitor to /login before the admin gate is asked", async () => {
    const { router } = renderApp("/admin/users", { handlers: anonymous() });
    await screen.findByRole("heading", { name: "Sign in" });
    await waitFor(() =>
      expect(address(router)).toBe("/login?redirect=%2Fadmin%2Fusers"),
    );
    expect(screen.queryByRole("heading", { name: "No access" })).not.toBeInTheDocument();
  });
});
