import type { ReactNode } from "react";
import {
  QueryClient,
  QueryClientProvider,
  type UseQueryResult,
} from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { expect } from "vitest";

import { apiPath, noContent } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { ApiError } from "../errors";

/** One request a handler saw, with the path relative to `/api/v1`. */
export interface Recorded {
  method: string;
  path: string;
  /** `?a=1&b=2`, or `""`. */
  search: string;
  /** The parsed JSON body, or `undefined` when there was none. */
  body: unknown;
  contentType: string | null;
}

type Method = "get" | "post" | "put" | "patch" | "delete";

/**
 * Answers `METHOD /api/v1<path>` for the rest of the test and records what
 * arrives. `reply` is a JSON body, or a function giving the whole response;
 * the default is 204.
 */
export function serve(
  method: Method,
  path: string,
  reply?: unknown | (() => Response),
): Recorded[] {
  const calls: Recorded[] = [];
  server.use(
    http[method](apiPath(path), async ({ request }) => {
      const url = new URL(request.url);
      const text = await request.clone().text();
      calls.push({
        method: request.method,
        path: url.pathname.replace(/^\/api\/v1/, ""),
        search: url.search,
        body: text === "" ? undefined : JSON.parse(text),
        contentType: request.headers.get("content-type"),
      });
      if (typeof reply === "function") return (reply as () => Response)();
      if (reply === undefined) return noContent();
      return HttpResponse.json(reply);
    }),
  );
  return calls;
}

/** Runs a query hook under a fresh, non-retrying client and waits for it to settle. */
export async function runQuery<T>(
  hook: () => UseQueryResult<T>,
): Promise<UseQueryResult<T>> {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(hook, { wrapper });
  await waitFor(() => expect(result.current.isPending).toBe(false));
  return result.current;
}

/** A hook that must stay idle: renders, waits a beat, returns what it did. */
export function renderIdle<T>(hook: () => UseQueryResult<T>) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return renderHook(hook, { wrapper }).result;
}

/** The ApiError a failed call must throw. */
export async function failure(call: () => Promise<unknown>): Promise<ApiError> {
  try {
    await call();
  } catch (err) {
    expect(err).toBeInstanceOf(ApiError);
    return err as ApiError;
  }
  throw new Error("expected the call to throw");
}

/** The ApiError a failed query holds. */
export function queryError(result: UseQueryResult<unknown>): ApiError {
  expect(result.error).toBeInstanceOf(ApiError);
  return result.error as ApiError;
}
