/*
 * The few things components imported from `next/navigation`, over React
 * Router, so a ported component changes one import line:
 *
 *   - import { useRouter, usePathname, useSearchParams } from "next/navigation";
 *   + import { useRouter, usePathname, useSearchParams } from "@/lib/navigation";
 *
 * (and `next/link` becomes `@/components/link`).
 */
import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  useLocation,
  useNavigate,
  useSearchParams as useRouterSearchParams,
} from "react-router";

export interface NavigateOptions {
  /**
   * Next scrolled to the top on every navigation unless told `scroll: false`.
   * The root layout's ScrollRestoration does the same; `false` opts out, as
   * the filter controls that only rewrite the query string do.
   */
  scroll?: boolean;
}

export interface AppRouter {
  push: (href: string, options?: NavigateOptions) => void;
  replace: (href: string, options?: NavigateOptions) => void;
  back: () => void;
  /**
   * Was: re-run the server page. Now: mark every query stale, so whatever is
   * on screen refetches. Prefer invalidating the specific keys a mutation
   * affects (`invalidates` on `useServerAction`); this is the blunt form that
   * keeps an old `router.refresh()` call correct.
   */
  refresh: () => void;
}

export function useRouter(): AppRouter {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  return useMemo(
    () => ({
      push: (href, options) =>
        void navigate(href, { preventScrollReset: options?.scroll === false }),
      replace: (href, options) =>
        void navigate(href, {
          replace: true,
          preventScrollReset: options?.scroll === false,
        }),
      back: () => void navigate(-1),
      refresh: () => void queryClient.invalidateQueries(),
    }),
    [navigate, queryClient],
  );
}

export function usePathname(): string {
  return useLocation().pathname;
}

/** Read-only, as Next's was. To write, build a URL and `router.replace` it. */
export function useSearchParams(): URLSearchParams {
  const [params] = useRouterSearchParams();
  return params;
}

/**
 * Paths the Go server answers itself. A link to one must be a real page
 * load: the client router would only render "not found" for it.
 */
export function isServerPath(href: string): boolean {
  return (
    /^[a-z][a-z0-9+.-]*:/i.test(href) ||
    href.startsWith("//") ||
    /^\/(api|oauth|mcp|\.well-known)(\/|$|\?)/.test(href)
  );
}

/**
 * Leave the single-page app for a URL the server owns (sign-in, mostly).
 * A function of its own so tests can replace it; jsdom cannot navigate.
 */
export const browser = {
  assign(href: string): void {
    window.location.assign(href);
  },
};
