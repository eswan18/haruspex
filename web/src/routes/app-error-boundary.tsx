import { Component, type ReactNode } from "react";

import { StopSheet } from "@/components/stop-sheet/stop-sheet";
import { captureException, isReportingEnabled } from "@/lib/monitoring";

/**
 * The last boundary (was `app/global-error.tsx`): for a failure outside any
 * route, in the providers or the shell itself. It sits above the router and
 * the theme, so it assumes nothing: `StopSheet` carries its own styles and
 * its "Return home" is a plain link, a full page load.
 */
export class AppErrorBoundary extends Component<
  { children: ReactNode },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  componentDidCatch(error: unknown): void {
    captureException(error);
  }

  render(): ReactNode {
    if (!this.state.failed) return this.props.children;
    return (
      <StopSheet
        code="Error"
        title="The app failed to load"
        message={
          isReportingEnabled()
            ? "Something went wrong before the page could be built. The failure has been reported."
            : "Something went wrong before the page could be built."
        }
        actions={[{ label: "Return home", href: "/", primary: true }]}
      />
    );
  }
}
