import * as Sentry from "@sentry/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { getBugReporter, setBugReporter } from "./bug-report";
import {
  captureException,
  isReportingEnabled,
  resetErrorReporter,
} from "./monitoring";
import { initSentry, loadReplay } from "./sentry";

vi.mock("@sentry/react", () => ({
  init: vi.fn(),
  addIntegration: vi.fn(),
  captureException: vi.fn(),
  sendFeedback: vi.fn().mockResolvedValue("id"),
  replayIntegration: vi.fn(() => ({ name: "Replay" })),
  reactRouterBrowserTracingIntegration: vi.fn(() => ({ name: "RRTracing" })),
  wrapCreateBrowserRouter: vi.fn((f: unknown) => f),
}));

const DSN = "https://key@o1.ingest.us.sentry.io/2";

beforeEach(() => vi.clearAllMocks());
afterEach(() => {
  resetErrorReporter();
  setBugReporter(null);
});

describe("initSentry", () => {
  it("does nothing without a DSN", async () => {
    expect(initSentry({}, "haruspex.fyi")).toBe(false);
    expect(initSentry({ VITE_SENTRY_DSN: "" }, "haruspex.fyi")).toBe(false);
    expect(Sentry.init).not.toHaveBeenCalled();
    expect(isReportingEnabled()).toBe(false);
    await expect(
      getBugReporter().send({
        message: "x", name: "n", email: "e", url: "u", source: "s", userId: 1,
      }),
    ).rejects.toThrow();
  });

  it("starts Sentry with the old options, environment from the hostname", () => {
    expect(
      initSentry(
        { VITE_SENTRY_DSN: DSN, VITE_SENTRY_RELEASE: "abc123", PROD: true },
        "staging.haruspex.fyi",
      ),
    ).toBe(true);
    const opts = vi.mocked(Sentry.init).mock.calls[0][0]!;
    expect(opts).toMatchObject({
      dsn: DSN,
      environment: "staging",
      release: "abc123",
      tracesSampleRate: 0.2,
      replaysSessionSampleRate: 0.1,
      replaysOnErrorSampleRate: 1,
      debug: false,
    });
    // Router tracing only: replay arrives later, from loadReplay.
    expect(opts.integrations).toHaveLength(1);
    expect(Sentry.replayIntegration).not.toHaveBeenCalled();
  });

  it("defaults to full tracing and debug outside production, omits an unset release, clamps bad rates", () => {
    initSentry(
      { VITE_SENTRY_DSN: DSN, VITE_SENTRY_TRACES_SAMPLE_RATE: "7" },
      "localhost",
    );
    const opts = vi.mocked(Sentry.init).mock.calls[0][0]!;
    expect(opts.tracesSampleRate).toBe(1);
    expect(opts.debug).toBe(true);
    expect(opts.environment).toBe("local");
    expect("release" in opts).toBe(false);
  });

  it("forwards captureException to Sentry", () => {
    initSentry({ VITE_SENTRY_DSN: DSN }, "haruspex.fyi");
    expect(isReportingEnabled()).toBe(true);
    const err = new Error("boom");
    captureException(err);
    expect(Sentry.captureException).toHaveBeenCalledWith(err);
  });

  it("sends bug reports as user feedback exactly as the old button did", async () => {
    initSentry({ VITE_SENTRY_DSN: DSN }, "haruspex.fyi");
    await getBugReporter().send({
      message: "broken", name: "Ada", email: "ada@example.com",
      url: "https://haruspex.fyi/x", source: "navbar-bug-button", userId: 7,
    });
    expect(Sentry.sendFeedback).toHaveBeenCalledWith(
      {
        message: "broken", name: "Ada", email: "ada@example.com",
        url: "https://haruspex.fyi/x", source: "navbar-bug-button",
        tags: { user_id: 7 },
      },
      { includeReplay: true },
    );
  });

  it("surfaces a rejected sendFeedback", async () => {
    initSentry({ VITE_SENTRY_DSN: DSN }, "haruspex.fyi");
    vi.mocked(Sentry.sendFeedback).mockRejectedValueOnce(new Error("no client"));
    await expect(
      getBugReporter().send({
        message: "m", name: "n", email: "e", url: "u", source: "s", userId: 1,
      }),
    ).rejects.toThrow("no client");
  });
});

describe("loadReplay", () => {
  it("adds the replay integration to the running client", async () => {
    initSentry({ VITE_SENTRY_DSN: DSN }, "haruspex.fyi");
    await loadReplay();
    expect(Sentry.replayIntegration).toHaveBeenCalledTimes(1);
    expect(Sentry.addIntegration).toHaveBeenCalledWith({ name: "Replay" });
  });
});
