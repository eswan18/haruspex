/**
 * Where a reader with no session is sent: the page they wanted, carried on
 * `/login` so sign-in can return them to it.
 *
 * The old proxy wrote `encodeURIComponent(pathname + search)` into a
 * `URLSearchParams`, which encoded it a second time; that double encoding was
 * a Next artefact and is dropped (DESIGN.md "The rule for behaviour", 2).
 * Here it is encoded once, and `/login` reads it with one decode. As before,
 * `/` gets no `redirect` at all.
 */
export function loginPath(location: { pathname: string; search: string }): string {
  if (location.pathname === "/") return "/login";
  const wanted = location.pathname + location.search;
  return `/login?redirect=${encodeURIComponent(wanted)}`;
}
