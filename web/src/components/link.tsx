import type { AnchorHTMLAttributes, Ref } from "react";
import { Link as RouterLink, useInRouterContext } from "react-router";

import { isServerPath } from "@/lib/navigation";

/**
 * `next/link`'s shape over React Router's, so a ported component keeps its
 * JSX: `<Link href="/competitions/3" className="...">`.
 *
 * A link to something the server answers itself (`/oauth/login`, `/api/...`,
 * another site) renders a plain anchor and so loads the page for real. So
 * does any link rendered outside the router, which is how `StopSheet` can
 * still offer "Return home" from the app-level error boundary.
 */
export interface LinkProps
  extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  href: string;
  replace?: boolean;
  /** Next's `scroll={false}`: keep the scroll position. */
  scroll?: boolean;
  /** Accepted and ignored: there is nothing to prefetch. */
  prefetch?: boolean | null;
  ref?: Ref<HTMLAnchorElement>;
}

export function Link({
  href,
  replace,
  scroll,
  prefetch: _prefetch,
  ...anchor
}: LinkProps) {
  void _prefetch;
  const inRouter = useInRouterContext();
  if (!inRouter || isServerPath(href)) {
    return <a href={href} {...anchor} />;
  }
  return (
    <RouterLink
      to={href}
      replace={replace}
      preventScrollReset={scroll === false}
      {...anchor}
    />
  );
}

export default Link;
