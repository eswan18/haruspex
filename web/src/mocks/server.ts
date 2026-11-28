import { setupServer } from "msw/node";

import { defaultHandlers } from "./handlers";

/**
 * The mock API for vitest (Node). `src/test/setup.ts` starts it, resets it to
 * `defaultHandlers` after every test and fails any request no handler
 * answers, so a page that calls an endpoint nobody mocked is caught.
 */
export const server = setupServer(...defaultHandlers);
