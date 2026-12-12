import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";

import {
  NETWORK_MESSAGE,
  SIGNED_OUT_MESSAGE,
  STALE_PAGE_MESSAGE,
} from "@/lib/thrown-error";
import { apiError, apiPath, noContent } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { api } from "./client";
import { ApiError } from "./errors";

/** Runs the call and hands back the ApiError it must throw. */
async function failure(call: () => Promise<unknown>): Promise<ApiError> {
  try {
    await call();
  } catch (err) {
    expect(err).toBeInstanceOf(ApiError);
    return err as ApiError;
  }
  throw new Error("expected the call to throw");
}

const html = (status: number) =>
  new HttpResponse("<!doctype html><title>Haruspex</title>", {
    status,
    headers: { "Content-Type": "text/html; charset=utf-8" },
  });

describe("api client: success", () => {
  it("returns the bare JSON result", async () => {
    server.use(
      http.get(apiPath("/thing"), () =>
        HttpResponse.json({ id: 7, name: "x" }),
      ),
    );
    await expect(api.get("/thing")).resolves.toEqual({ id: 7, name: "x" });
  });

  it("resolves a 204 to undefined", async () => {
    server.use(http.post(apiPath("/logout"), () => noContent()));
    await expect(api.post("/logout")).resolves.toBeUndefined();
  });

  it("passes a JSON null through", async () => {
    server.use(http.get(apiPath("/users/9"), () => HttpResponse.json(null)));
    await expect(api.get("/users/9")).resolves.toBeNull();
  });

  it("revives timestamps into Dates", async () => {
    server.use(
      http.get(apiPath("/competitions"), () =>
        HttpResponse.json([
          {
            id: 1,
            name: "2026-11-27T12:34:56Z",
            created_at: "2026-11-27T12:34:56.789Z",
            end_date: null,
          },
        ]),
      ),
    );
    const [row] =
      await api.get<
        { name: string; created_at: Date; end_date: Date | null }[]
      >("/competitions");
    expect(row.created_at).toBeInstanceOf(Date);
    expect(row.created_at.toISOString()).toBe("2026-11-27T12:34:56.789Z");
    expect(row.end_date).toBeNull();
    // A string that merely looks like a timestamp, under a non-date name.
    expect(row.name).toBe("2026-11-27T12:34:56Z");
  });
});

describe("api client: what it sends", () => {
  it("sends same-origin credentials and asks for JSON", async () => {
    const seen = vi.spyOn(globalThis, "fetch");
    server.use(http.get(apiPath("/me"), () => HttpResponse.json({})));
    await api.get("/me");
    const [url, init] = seen.mock.calls[0];
    expect(url).toBe(`${window.location.origin}/api/v1/me`);
    expect(init?.credentials).toBe("same-origin");
    expect(new Headers(init?.headers).get("Accept")).toBe("application/json");
    // A GET carries no Content-Type: there is no body to describe.
    expect(new Headers(init?.headers).has("Content-Type")).toBe(false);
  });

  it("sends Content-Type: application/json on every non-GET, body or not", async () => {
    const types: Record<string, string | null> = {};
    const record = ({ request }: { request: Request }) => {
      types[request.method] = request.headers.get("content-type");
      return noContent();
    };
    server.use(
      http.post(apiPath("/logout"), record),
      http.delete(apiPath("/impersonation"), record),
      http.patch(apiPath("/users/3"), record),
    );
    await api.post("/logout");
    await api.delete("/impersonation");
    await api.patch("/users/3", { name: "New" });
    expect(types).toEqual({
      POST: "application/json",
      DELETE: "application/json",
      PATCH: "application/json",
    });
  });

  it("writes the body as JSON, with Dates as RFC 3339 strings", async () => {
    let body: unknown;
    server.use(
      http.post(apiPath("/competitions"), async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ id: 1 });
      }),
    );
    await api.post("/competitions", {
      name: "Season",
      end_date: new Date("2027-01-31T23:59:00Z"),
      forecasts_open_date: null,
    });
    expect(body).toEqual({
      name: "Season",
      end_date: "2027-01-31T23:59:00.000Z",
      forecasts_open_date: null,
    });
  });

  it("writes query parameters, leaving out undefined and keeping null", async () => {
    let search = "";
    server.use(
      http.get(apiPath("/props/with-forecasts"), ({ request }) => {
        search = new URL(request.url).search;
        return HttpResponse.json([]);
      }),
    );
    await api.get("/props/with-forecasts", {
      query: { user_id: 2, competition_id: null, prop_id: undefined },
    });
    expect(search).toBe("?user_id=2&competition_id=null");
  });

  it("repeats a parameter given as an array", async () => {
    let search = "";
    server.use(
      http.get(apiPath("/forecasts"), ({ request }) => {
        search = new URL(request.url).search;
        return HttpResponse.json([]);
      }),
    );
    await api.get("/forecasts", {
      query: { resolution: [true, null], prop_id: [] },
    });
    expect(search).toBe("?resolution=true&resolution=null");
  });
});

describe("api client: the error envelope", () => {
  it("becomes an ApiError with status, code, message and fields", async () => {
    server.use(
      http.post(apiPath("/props"), () =>
        apiError(400, "VALIDATION_ERROR", "Please fix the validation errors", {
          text: ["Proposition text must be at least 8 characters long"],
        }),
      ),
    );
    const err = await failure(() => api.post("/props", { text: "short" }));
    expect(err.status).toBe(400);
    expect(err.code).toBe("VALIDATION_ERROR");
    expect(err.message).toBe("Please fix the validation errors");
    expect(err.fields).toEqual({
      text: ["Proposition text must be at least 8 characters long"],
    });
  });

  it("leaves fields undefined when the envelope has none", async () => {
    server.use(
      http.get(apiPath("/competitions/9"), () =>
        apiError(404, "NOT_FOUND", "Competition not found"),
      ),
    );
    const err = await failure(() => api.get("/competitions/9"));
    expect(err).toMatchObject({
      status: 404,
      code: "NOT_FOUND",
      message: "Competition not found",
    });
    expect(err.fields).toBeUndefined();
  });

  it("keeps a 403's own message", async () => {
    server.use(
      http.post(apiPath("/competitions"), () =>
        apiError(403, "UNAUTHORIZED", "Only admins can create competitions"),
      ),
    );
    const err = await failure(() => api.post("/competitions", {}));
    expect(err.status).toBe(403);
    expect(err.message).toBe("Only admins can create competitions");
  });

  it("keeps a 401's own message on a GET", async () => {
    server.use(
      http.get(apiPath("/competitions/writable"), () =>
        apiError(401, "UNAUTHORIZED", "You must be logged in"),
      ),
    );
    const err = await failure(() => api.get("/competitions/writable"));
    expect(err.status).toBe(401);
    expect(err.message).toBe("You must be logged in");
  });
});

describe("api client: the three fixed messages", () => {
  it("says the reader was signed out for a 401 on any write", async () => {
    server.use(
      http.post(apiPath("/competitions"), () =>
        apiError(401, "UNAUTHORIZED", "Only admins can create competitions"),
      ),
    );
    const err = await failure(() => api.post("/competitions", {}));
    expect(err.status).toBe(401);
    expect(err.code).toBe("UNAUTHORIZED");
    expect(err.message).toBe(SIGNED_OUT_MESSAGE);
    expect(err.message).toBe(
      "You've been signed out. Sign in again to send this.",
    );
  });

  it("says so too when the 401 is not JSON", async () => {
    server.use(
      http.delete(
        apiPath("/competitions/1"),
        () =>
          new HttpResponse(SIGNED_OUT_MESSAGE, {
            status: 401,
            headers: { "Content-Type": "text/plain" },
          }),
      ),
    );
    const err = await failure(() => api.delete("/competitions/1"));
    expect(err).toMatchObject({ status: 401, message: SIGNED_OUT_MESSAGE });
  });

  it("names the network when the request never got an answer", async () => {
    server.use(http.get(apiPath("/me"), () => HttpResponse.error()));
    const err = await failure(() => api.get("/me"));
    expect(err.status).toBe(0);
    expect(err.code).toBe("UNKNOWN_ERROR");
    expect(err.message).toBe(NETWORK_MESSAGE);
    expect(err.message).toBe(
      "Couldn't reach Haruspex. Check your connection and try again.",
    );
  });

  it.each([502, 503, 504])(
    "names the network for a %i that is not JSON",
    async (status) => {
      server.use(http.get(apiPath("/me"), () => html(status)));
      const err = await failure(() => api.get("/me"));
      expect(err).toMatchObject({ status, message: NETWORK_MESSAGE });
    },
  );

  it("calls the page stale when a 200 is HTML, not JSON", async () => {
    // What a path this bundle believes in, but the server does not, returns:
    // the frontend's own index.html.
    server.use(http.get(apiPath("/brand-new-endpoint"), () => html(200)));
    const err = await failure(() => api.get("/brand-new-endpoint"));
    expect(err.status).toBe(200);
    expect(err.code).toBe("UNKNOWN_ERROR");
    expect(err.message).toBe(STALE_PAGE_MESSAGE);
    expect(err.message).toBe(
      "Haruspex was updated while this page was open. Copy anything you want to keep, reload the page, and try again.",
    );
  });

  it("calls the page stale for an error that is not an envelope", async () => {
    server.use(
      http.post(apiPath("/forecasts"), () => html(404)),
      http.get(apiPath("/odd"), () =>
        HttpResponse.json({ detail: "not our envelope" }, { status: 500 }),
      ),
      http.get(
        apiPath("/cut-short"),
        () =>
          new HttpResponse('{"id":', {
            headers: { "Content-Type": "application/json" },
          }),
      ),
    );
    expect(await failure(() => api.post("/forecasts", {}))).toMatchObject({
      status: 404,
      code: "NOT_FOUND",
      message: STALE_PAGE_MESSAGE,
    });
    expect(await failure(() => api.get("/odd"))).toMatchObject({
      status: 500,
      message: STALE_PAGE_MESSAGE,
    });
    expect(await failure(() => api.get("/cut-short"))).toMatchObject({
      status: 200,
      message: STALE_PAGE_MESSAGE,
    });
  });

  it("lets the caller's own abort through untouched", async () => {
    server.use(http.get(apiPath("/me"), () => HttpResponse.json({})));
    const controller = new AbortController();
    controller.abort();
    await expect(
      api.get("/me", { signal: controller.signal }),
    ).rejects.toMatchObject({ name: "AbortError" });
  });
});

function gate() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

describe("browser session renewal", () => {
  it("finishes a shared rotation when one caller is cancelled and only resumes the live caller", async () => {
    const seen = vi.spyOn(globalThis, "fetch");
    const started = gate();
    const release = gate();
    let rotations = 0;
    let writes = 0;
    let ready = false;
    let challenges = 0;
    const bothChallenged = gate();
    server.use(
      http.post(apiPath("/thing"), () => {
        if (!ready) {
          if (++challenges === 2) bothChallenged.resolve();
          return new HttpResponse(null, {
            status: 428,
            headers: { "Haruspex-Session": "renew" },
          });
        }
        ++writes;
        return noContent();
      }),
      http.post(apiPath("/session/renew"), async () => {
        ++rotations;
        started.resolve();
        await release.promise;
        ready = true;
        return noContent();
      }),
    );
    const controller = new AbortController();
    const cancelled = api.post("/thing", undefined, {
      signal: controller.signal,
    });
    const live = api.post("/thing");
    await Promise.all([started.promise, bothChallenged.promise]);
    controller.abort();
    const rejected = expect(cancelled).rejects.toMatchObject({
      name: "AbortError",
    });
    release.resolve();
    await Promise.all([rejected, live]);
    const call = seen.mock.calls.find(([input]) =>
      String(input).endsWith("/session/renew"),
    );
    expect(call?.[1]?.keepalive).toBe(true);
    // Its own timeout signal, never the cancelled caller's.
    expect(call?.[1]?.signal).not.toBe(controller.signal);
    expect(call?.[1]?.signal?.aborted).toBe(false);
    expect(rotations).toBe(1);
    expect(writes).toBe(1);
  });

  it("carries the real and effective account from /me on a write", async () => {
    let expected: string | null = null;
    server.use(
      http.get(apiPath("/me"), () =>
        HttpResponse.json(
          { user: { id: 12 }, impersonating: true },
          { headers: { "Haruspex-Account": "3/12" } },
        ),
      ),
      http.post(apiPath("/thing"), ({ request }) => {
        expected = request.headers.get("Haruspex-Account");
        return noContent();
      }),
    );
    await api.get("/me");
    await api.post("/thing");
    expect(expected).toBe("3/12");
  });
});

const challenge = () =>
  new HttpResponse(null, {
    status: 428,
    headers: { "Haruspex-Session": "renew" },
  });

/** Swaps `window.location` for one whose `reload` is a spy, for the test's duration. */
function stubReload(): { reload: ReturnType<typeof vi.fn>; restore: () => void } {
  const real = Object.getOwnPropertyDescriptor(window, "location");
  if (!real) throw new Error("window.location has no descriptor");
  const reload = vi.fn();
  const location = window.location;
  Object.defineProperty(window, "location", {
    configurable: true,
    value: { origin: location.origin, href: location.href, reload },
  });
  return {
    reload,
    restore: () => Object.defineProperty(window, "location", real),
  };
}

/** Settles `promise` into a tag, or "pending" if it has not settled by the next macrotask. */
async function state(promise: Promise<unknown>): Promise<string> {
  const settled = promise.then(
    () => "resolved",
    (err: unknown) => `rejected: ${err instanceof Error ? err.message : String(err)}`,
  );
  const pending = new Promise<string>((resolve) =>
    setTimeout(() => resolve("pending"), 0),
  );
  return Promise.race([settled, pending]);
}

describe("browser session: the account changed (409)", () => {
  const changed = () =>
    HttpResponse.json(
      { error: { code: "UNAUTHORIZED", message: "The signed-in account changed" } },
      { status: 409, headers: { "Haruspex-Session": "changed" } },
    );

  it("reloads the page and settles nothing the page would show meanwhile", async () => {
    const { reload, restore } = stubReload();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      server.use(http.post(apiPath("/thing"), changed));
      const call = api.post("/thing");
      // Give the response time to arrive without letting fake time pass.
      await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
      const tag = state(call);
      await vi.advanceTimersByTimeAsync(1);
      expect(await tag).toBe("pending");
    } finally {
      vi.useRealTimers();
      restore();
    }
  });

  it("still fails, with the server's message, if the reload never happens", async () => {
    const { reload, restore } = stubReload();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      server.use(http.get(apiPath("/thing"), changed));
      const call = failure(() => api.get("/thing"));
      await vi.waitFor(() => expect(reload).toHaveBeenCalled());
      await vi.advanceTimersByTimeAsync(10_000);
      const err = await call;
      expect(err).toMatchObject({
        status: 409,
        code: "UNAUTHORIZED",
        message: "The signed-in account changed",
      });
    } finally {
      vi.useRealTimers();
      restore();
    }
  });

  it("lets the caller's own abort through while it waits for the reload", async () => {
    const { reload, restore } = stubReload();
    try {
      server.use(http.get(apiPath("/thing"), changed));
      const controller = new AbortController();
      const call = api.get("/thing", { signal: controller.signal });
      await vi.waitFor(() => expect(reload).toHaveBeenCalled());
      controller.abort();
      await expect(call).rejects.toMatchObject({ name: "AbortError" });
    } finally {
      restore();
    }
  });
});

describe("browser session renewal: failures", () => {
  it("a refused renewal is the request's failure, with the renewal's message, and is not retried", async () => {
    let writes = 0;
    let rotations = 0;
    server.use(
      http.post(apiPath("/thing"), () => {
        ++writes;
        return challenge();
      }),
      http.post(apiPath("/session/renew"), () => {
        ++rotations;
        return apiError(503, "UNKNOWN_ERROR", "Sign-in is temporarily unavailable. Try again shortly.");
      }),
    );
    const err = await failure(() => api.post("/thing"));
    expect(err).toMatchObject({
      status: 503,
      message: "Sign-in is temporarily unavailable. Try again shortly.",
    });
    expect(writes).toBe(1);
    expect(rotations).toBe(1);
  });

  it("a renewal that never got an answer is a network failure", async () => {
    server.use(
      http.get(apiPath("/thing"), challenge),
      http.post(apiPath("/session/renew"), () => HttpResponse.error()),
    );
    const err = await failure(() => api.get("/thing"));
    expect(err).toMatchObject({ status: 0, message: NETWORK_MESSAGE });
  });

  it("gives up on a renewal after a timeout, frees the lock, and fails as the network", async () => {
    const timeout = new AbortController();
    const timed = vi.spyOn(AbortSignal, "timeout").mockReturnValue(timeout.signal);
    let rotations = 0;
    server.use(
      http.get(apiPath("/thing"), challenge),
      http.post(apiPath("/session/renew"), async () => {
        ++rotations;
        // Hangs until the request is aborted.
        await new Promise(() => {});
        return noContent();
      }),
    );
    const call = failure(() => api.get("/thing"));
    await vi.waitFor(() => expect(rotations).toBe(1));
    expect(timed).toHaveBeenCalledWith(25_000);
    timeout.abort(new DOMException("signal timed out", "TimeoutError"));
    expect(await call).toMatchObject({ status: 0, message: NETWORK_MESSAGE });
    timed.mockRestore();

    // The cross-tab lock was released: sign-out, which takes it, goes through.
    server.use(http.post(apiPath("/logout"), () => noContent()));
    await expect(api.post("/logout")).resolves.toBeUndefined();
  });

  it("sends the renewal as a keepalive with its own timeout, never the caller's signal", async () => {
    const seen = vi.spyOn(globalThis, "fetch");
    let ready = false;
    server.use(
      http.get(apiPath("/thing"), () =>
        ready ? HttpResponse.json({ ok: true }) : challenge(),
      ),
      http.post(apiPath("/session/renew"), () => {
        ready = true;
        return noContent();
      }),
    );
    const controller = new AbortController();
    await api.get("/thing", { signal: controller.signal });
    const call = seen.mock.calls.find(([input]) =>
      String(input).endsWith("/session/renew"),
    );
    expect(call?.[1]?.keepalive).toBe(true);
    expect(call?.[1]?.signal).toBeInstanceOf(AbortSignal);
    expect(call?.[1]?.signal).not.toBe(controller.signal);
  });

  it("retries once after a successful renewal: a second 428 is the request's failure", async () => {
    let reads = 0;
    let rotations = 0;
    server.use(
      http.get(apiPath("/thing"), () => {
        ++reads;
        return HttpResponse.json(
          { error: { code: "UNAUTHORIZED", message: "Session renewal required" } },
          { status: 428, headers: { "Haruspex-Session": "renew" } },
        );
      }),
      http.post(apiPath("/session/renew"), () => {
        ++rotations;
        return noContent();
      }),
    );
    const err = await failure(() => api.get("/thing"));
    expect(err.status).toBe(428);
    expect(reads).toBe(2);
    expect(rotations).toBe(1);
  });

  it("concurrent requests share one renewal", async () => {
    let ready = false;
    let rotations = 0;
    const release = gate();
    server.use(
      http.get(apiPath("/thing/:n"), ({ params }) =>
        ready ? HttpResponse.json({ n: Number(params.n) }) : challenge(),
      ),
      http.post(apiPath("/session/renew"), async () => {
        ++rotations;
        await release.promise;
        ready = true;
        return noContent();
      }),
    );
    const calls = [1, 2, 3].map((n) => api.get(`/thing/${n}`));
    await vi.waitFor(() => expect(rotations).toBe(1));
    release.resolve();
    await expect(Promise.all(calls)).resolves.toEqual([{ n: 1 }, { n: 2 }, { n: 3 }]);
    expect(rotations).toBe(1);
  });
});
