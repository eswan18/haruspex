import { Suspense } from "react";
import {
  createMemoryRouter,
  type RouteObject,
} from "react-router";

import { browserRouterFactory } from "@/lib/sentry";
import NotFound from "@/pages/not-found";

import { Guard } from "./guard";
import { RootLayout } from "./root-layout";
import { RouteError } from "./route-error";
import { routes, type AppRoute } from "./route-table";

function toRouteObject(route: AppRoute): RouteObject {
  const { Component } = route;
  return {
    path: route.path,
    element: (
      <Guard access={route.access} loading={route.loading}>
        <Suspense fallback={route.loading}>
          <Component />
        </Suspense>
      </Guard>
    ),
  };
}

/**
 * The route tree: the shell, then every row of the route table, then
 * "not found" for everything else.
 *
 * `errorElement` sits on a pathless route INSIDE the shell, so a page that
 * throws is replaced by the error sheet while the navbar stays (the point of
 * the old `app/error.tsx`).
 *
 * An unknown URL is guarded as "signed-in": the old proxy sent an anonymous
 * visitor to `/login` for any path it did not list as public, real or not,
 * and only a signed-in reader ever saw the 404 sheet.
 */
export const routeObjects: RouteObject[] = [
  {
    element: <RootLayout />,
    children: [
      {
        errorElement: <RouteError />,
        children: [
          ...routes.map(toRouteObject),
          {
            path: "*",
            element: (
              <Guard access="signed-in">
                <NotFound />
              </Guard>
            ),
          },
        ],
      },
    ],
  },
];

export function createAppRouter() {
  return browserRouterFactory()(routeObjects);
}

/** The same routes at a URL of the caller's choosing, for tests and stories. */
export function createTestRouter(initialEntry: string) {
  return createMemoryRouter(routeObjects, { initialEntries: [initialEntry] });
}
