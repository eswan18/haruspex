import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setBugReporter, type BugReport } from "@/lib/bug-report";
import { config, meFor, users } from "@/mocks/fixtures";
import { apiPath, noContent, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

const address = (router: { state: { location: { pathname: string; search: string } } }) =>
  router.state.location.pathname + router.state.location.search;

/** The desktop link bar (the drawer holds the same links below `md`). */
const linkBar = () => document.querySelector<HTMLElement>(".riso-navlinks");

/** The link bar's top-level entries, left to right. */
const barLabels = () =>
  Array.from(
    linkBar()?.querySelectorAll(":scope ul > li > a, :scope ul > li > button") ??
      [],
  ).map((element) => element.textContent?.trim());

describe("status banners", () => {
  it("names a non-production environment, in capitals", async () => {
    renderApp("/", { handlers: sessionHandlers({ user: null }) });
    const banner = await screen.findByText("LOCAL ENVIRONMENT");
    expect(banner).toHaveClass("riso-banner", "alarm");
  });

  it("names staging the same way", async () => {
    renderApp("/", {
      handlers: sessionHandlers({
        user: null,
        config: { ...config, environment: "staging" },
      }),
    });
    expect(await screen.findByText("STAGING ENVIRONMENT")).toBeInTheDocument();
  });

  it("prints nothing in production", async () => {
    renderApp("/", {
      handlers: sessionHandlers({
        user: users.member,
        config: { ...config, environment: "prod" },
      }),
    });
    await screen.findByRole("button", { name: "User menu" });
    expect(screen.queryByText(/ENVIRONMENT/)).not.toBeInTheDocument();
  });

  it("marks the admin area for a site admin, and only there", async () => {
    const { router } = renderApp("/admin", {
      handlers: sessionHandlers({ user: users.admin }),
    });
    const banner = await screen.findByText("Admin Panel");
    expect(banner).toHaveClass("riso-banner");
    expect(banner).not.toHaveClass("alarm");
    await router.navigate("/account");
    await screen.findByRole("heading", { name: "Account" });
    expect(screen.queryByText("Admin Panel")).not.toBeInTheDocument();
  });

  it("says who an admin is viewing as, and stops on request", async () => {
    let impersonating = true;
    const stopped = vi.fn();
    const { router } = renderApp("/account", {
      handlers: [
        http.get(apiPath("/me"), () =>
          HttpResponse.json(
            impersonating ? meFor(users.member, true) : meFor(users.admin),
          ),
        ),
        http.delete(apiPath("/impersonation"), () => {
          stopped();
          impersonating = false;
          return noContent();
        }),
        ...sessionHandlers({ user: users.admin }),
      ],
    });

    const stop = await screen.findByRole("button", { name: "Stop impersonating" });
    expect(stop.closest(".riso-banner")).toHaveTextContent("Viewing as Mel Member");

    await userEvent.click(stop);
    await waitFor(() => expect(address(router)).toBe("/admin/users"));
    expect(stopped).toHaveBeenCalledOnce();
    // The session was re-read: the banner is gone and the admin is back.
    await screen.findByRole("heading", { level: 1, name: "Users" });
    expect(screen.queryByText(/Viewing as/)).not.toBeInTheDocument();
  });

  it("toasts the old message when stopping fails", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    renderApp("/account", {
      handlers: [
        http.delete(apiPath("/impersonation"), () => HttpResponse.error()),
        ...sessionHandlers({ user: users.member, impersonating: true }),
      ],
    });
    await userEvent.click(
      await screen.findByRole("button", { name: "Stop impersonating" }),
    );
    expect(
      await screen.findByText("Failed to stop impersonation. Please try again."),
    ).toBeInTheDocument();
    expect(screen.getByText("Error")).toBeInTheDocument();
  });
});

describe("navbar: signed out", () => {
  it("offers the wordmark, a plain sign-in link and the theme toggle, and nothing else", async () => {
    // Not "/": the signed-out landing page hides the navbar with CSS
    // (body:has(.hx3) nav), as it always did.
    renderApp("/help", { handlers: sessionHandlers({ user: null }) });
    const signIn = await screen.findByRole("link", { name: "Sign in" });
    // Straight to the provider, as a real page load.
    expect(signIn).toHaveAttribute("href", "/oauth/login");
    expect(signIn).toHaveClass("riso-btn");
    expect(screen.getByRole("link", { name: "Haruspex home" })).toHaveAttribute("href", "/");
    expect(screen.getByRole("button", { name: "Toggle theme" })).toBeInTheDocument();
    expect(linkBar()).toBeNull();
    expect(screen.queryByRole("button", { name: "Menu" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Report a problem" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "User menu" })).not.toBeInTheDocument();
  });
});

describe("navbar: a signed-in reader", () => {
  it("gets Competitions and Calibration, without Admin or Your props", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.member }) });
    const bar = within(await waitFor(() => {
      const element = linkBar();
      expect(element).not.toBeNull();
      return element!;
    }));
    expect(await bar.findByRole("button", { name: "Competitions" })).toBeInTheDocument();
    expect(bar.getByRole("link", { name: "Calibration" })).toHaveAttribute(
      "href",
      "/standalone/calibration",
    );
    expect(bar.queryByRole("button", { name: "Admin" })).not.toBeInTheDocument();
    expect(bar.queryByRole("link", { name: "Your props" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Report a problem" })).toBeInTheDocument();
  });

  it("gets Your props when the personal-props flag is on", async () => {
    renderApp("/account", {
      handlers: sessionHandlers({
        user: users.member,
        flags: { "personal-props": true },
      }),
    });
    const link = await screen.findByRole("link", { name: "Your props" });
    expect(link).toHaveAttribute("href", "/props");
    // In display order.
    await waitFor(() =>
      expect(barLabels()).toEqual(["Competitions", "Your props", "Calibration"]),
    );
  });

  it("lists private and public competitions, hiding upcoming ones", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.member }) });
    await userEvent.click(await screen.findByRole("button", { name: "Competitions" }));
    const pool = await screen.findByRole("link", { name: "Office Pool" });
    expect(pool).toHaveAttribute("href", "/competitions/2");
    expect(screen.getByRole("heading", { name: "Private" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Public" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "2026 Public Season" })).toHaveAttribute(
      "href",
      "/competitions/1",
    );
    expect(screen.queryByRole("link", { name: "2999 Future Season" })).not.toBeInTheDocument();
  });

  it("has no Competitions menu when there are none, or the list fails to load", async () => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
    renderApp("/account", {
      handlers: [
        http.get(apiPath("/competitions"), () => HttpResponse.error()),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("link", { name: "Calibration" });
    await waitFor(() =>
      expect(console.warn).toHaveBeenCalledWith(
        "Failed to load competitions:",
        expect.any(String),
      ),
    );
    expect(screen.queryByRole("button", { name: "Competitions" })).not.toBeInTheDocument();
  });

  it("opens a user menu naming them, with Account Settings, Help and Log out", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.member }) });
    await userEvent.click(await screen.findByRole("button", { name: "User menu" }));
    const menu = await screen.findByRole("menu");
    expect(menu).toHaveTextContent("Mel Member");
    expect(menu).toHaveTextContent("User");
    expect(
      within(menu).getAllByRole("menuitem").map((item) => item.textContent),
    ).toEqual(["Account Settings", "Help", "Log out"]);
    expect(within(menu).getByText("Account Settings").closest("a")).toHaveAttribute(
      "href",
      "/account",
    );
    expect(within(menu).getByText("Help").closest("a")).toHaveAttribute("href", "/help");
  });

  it("signs out: POST /logout, the session re-read, then /login, with no toast", async () => {
    vi.spyOn(console, "log").mockImplementation(() => {});
    let signedIn = true;
    const loggedOut = vi.fn();
    const { router } = renderApp("/help", {
      handlers: [
        http.get(apiPath("/me"), () =>
          HttpResponse.json(meFor(signedIn ? users.member : null)),
        ),
        http.post(apiPath("/logout"), () => {
          loggedOut();
          signedIn = false;
          return noContent();
        }),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await userEvent.click(await screen.findByRole("button", { name: "User menu" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Log out" }));

    await waitFor(() => expect(address(router)).toBe("/login"));
    expect(loggedOut).toHaveBeenCalledOnce();
    expect(console.log).toHaveBeenCalledWith("Logged out");
    expect(await screen.findByRole("link", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "User menu" })).not.toBeInTheDocument();
    expect(screen.queryByText("Success")).not.toBeInTheDocument();
  });

  it.each([
    ["never answered", () => HttpResponse.error(), "Couldn't reach Haruspex. Check your connection and try again."],
    [
      "was refused",
      () =>
        HttpResponse.json(
          { error: { code: "UNKNOWN_ERROR", message: "Something went wrong" } },
          { status: 500 },
        ),
      "Something went wrong",
    ],
  ])("says so when sign-out %s, and leaves the reader where they were, signed in", async (_, reply, message) => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const { router } = renderApp("/help", {
      handlers: [http.post(apiPath("/logout"), reply), ...sessionHandlers({ user: users.member })],
    });
    await userEvent.click(await screen.findByRole("button", { name: "User menu" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Log out" }));

    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.getByText("Failed to sign out")).toBeInTheDocument();
    expect(address(router)).toBe("/help");
    expect(screen.getByRole("button", { name: "User menu" })).toBeInTheDocument();
  });

  it("signs out of a signed-in page without asking for anything that needs a session (F2)", async () => {
    vi.spyOn(console, "log").mockImplementation(() => {});
    let signedIn = true;
    const { router, queryClient } = renderApp("/account", {
      handlers: [
        http.get(apiPath("/me"), () =>
          HttpResponse.json(meFor(signedIn ? users.member : null)),
        ),
        http.post(apiPath("/logout"), () => {
          signedIn = false;
          return noContent();
        }),
        ...sessionHandlers({ user: users.member, flags: { "personal-props": true } }),
      ],
    });
    // On screen: the navbar's flag and competitions, the account page's
    // notification preferences, all asked for as the reader.
    await screen.findByRole("link", { name: "Your props" });
    await screen.findByRole("heading", { name: "Account" });
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));

    const fetchSpy = vi.spyOn(globalThis, "fetch");
    await userEvent.click(await screen.findByRole("button", { name: "User menu" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Log out" }));
    await waitFor(() => expect(address(router)).toBe("/login"));
    await screen.findByRole("link", { name: "Sign in" });
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));

    const sent = fetchSpy.mock.calls.map(
      ([url, init]) =>
        `${init?.method ?? "GET"} ${new URL(String(url)).pathname.replace(/^\/api\/v1/, "")}`,
    );
    // Sign-out, who the reader is now, and the deployment's settings: nothing
    // that only a session may ask for.
    expect(new Set(sent)).toEqual(new Set(["POST /logout", "GET /me", "GET /config"]));
    // Still the plain sign-in page, not the guard's /login?redirect=%2Faccount.
    expect(address(router)).toBe("/login");
  });
});

describe("navbar: a site admin", () => {
  it("gets the Admin menu first, with its seven sections", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.admin }) });
    const adminMenu = await screen.findByRole("button", { name: "Admin" });
    await waitFor(() =>
      expect(barLabels()).toEqual(["Admin", "Competitions", "Calibration"]),
    );
    await userEvent.click(adminMenu);
    const links = [
      ["Users", "/admin/users"],
      ["Competitions", "/admin/competitions"],
      ["Announcements", "/admin/announcements"],
      ["Feature Flags", "/admin/feature-flags"],
      ["Suggested Props", "/admin/suggested-props"],
      ["Stats", "/admin/stats"],
      ["Forecast Progress", "/admin/forecast-progress"],
    ] as const;
    for (const [label, href] of links) {
      expect(await screen.findByRole("link", { name: label })).toHaveAttribute("href", href);
    }
  });

  it("sees upcoming competitions in the menu", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.admin }) });
    await userEvent.click(await screen.findByRole("button", { name: "Competitions" }));
    expect(
      await screen.findByRole("link", { name: "2999 Future Season" }),
    ).toHaveAttribute("href", "/competitions/3");
  });

  it("is labelled Administrator in the user menu", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.admin }) });
    await userEvent.click(await screen.findByRole("button", { name: "User menu" }));
    expect(await screen.findByRole("menu")).toHaveTextContent("Administrator");
  });
});

describe("theme", () => {
  afterEach(() => {
    document.documentElement.className = "";
    document.documentElement.removeAttribute("style");
  });

  it("toggles the class on <html> and remembers it under localStorage['theme']", async () => {
    renderApp("/", { handlers: sessionHandlers({ user: null }) });
    const toggle = await screen.findByRole("button", { name: "Toggle theme" });
    // jsdom's matchMedia stub says "not dark", so the system theme is light.
    await waitFor(() => expect(document.documentElement).toHaveClass("light"));

    await userEvent.click(toggle);
    await waitFor(() => expect(document.documentElement).toHaveClass("dark"));
    expect(window.localStorage.getItem("theme")).toBe("dark");

    await userEvent.click(toggle);
    await waitFor(() => expect(document.documentElement).toHaveClass("light"));
    expect(window.localStorage.getItem("theme")).toBe("light");
  });

  it("starts from a theme saved by the old app", async () => {
    window.localStorage.setItem("theme", "dark");
    renderApp("/", { handlers: sessionHandlers({ user: null }) });
    await screen.findByRole("button", { name: "Toggle theme" });
    await waitFor(() => expect(document.documentElement).toHaveClass("dark"));
  });
});

describe("bug report button (stubbed behind an interface)", () => {
  afterEach(() => setBugReporter(null));

  const openAndWrite = async () => {
    await userEvent.click(
      await screen.findByRole("button", { name: "Report a problem" }),
    );
    const dialog = await screen.findByRole("dialog");
    await userEvent.type(
      within(dialog).getByLabelText("What went wrong?"),
      "The chart was empty",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: /Send/ }));
    return dialog;
  };

  it("says the report did not send, and keeps the text, until a reporter is registered", async () => {
    renderApp("/account", { handlers: sessionHandlers({ user: users.member }) });
    const dialog = await openAndWrite();
    expect(
      await within(dialog).findByText(
        "That didn’t send. Your text is still here; try again in a moment.",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText("What went wrong?")).toHaveValue(
      "The chart was empty",
    );
  });

  it("hands the registered reporter the report the old button sent to Sentry", async () => {
    const sent: BugReport[] = [];
    setBugReporter({
      send: async (report) => {
        sent.push(report);
      },
    });
    renderApp("/account", { handlers: sessionHandlers({ user: users.member }) });
    const dialog = await openAndWrite();
    expect(
      await within(dialog).findByText("Thanks — your report is in."),
    ).toBeInTheDocument();
    expect(sent).toEqual([
      {
        message: "The chart was empty",
        name: "Mel Member",
        email: "mel.member@example.com",
        url: window.location.href,
        source: "navbar-bug-button",
        userId: users.member.id,
      },
    ]);
  });
});
