import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { act, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";

import { api } from "@/api/client";
import {
  NETWORK_MESSAGE,
  SIGNED_OUT_MESSAGE,
  STALE_PAGE_MESSAGE,
} from "@/lib/thrown-error";
import { apiError, apiPath } from "@/mocks/handlers";
import { server } from "@/mocks/server";
import { renderWithProviders } from "@/test/render";

import {
  useServerAction,
  useServerActionNoParams,
  type UseServerActionOptions,
} from "./use-server-action";

interface Created {
  id: number;
}
const createThing = (input: { name: string }) =>
  api.post<Created>("/things", input);

const succeed = () =>
  server.use(http.post(apiPath("/things"), () => HttpResponse.json({ id: 42 })));
const refuse = (
  status: number,
  message: string,
  fields?: Record<string, string[]>,
) =>
  server.use(
    http.post(apiPath("/things"), () =>
      apiError(
        status,
        status === 400 ? "VALIDATION_ERROR" : "UNAUTHORIZED",
        message,
        fields,
      ),
    ),
  );

/** A form in miniature: a button, the pending flag, the inline error. */
function Harness({
  options,
  onResult,
}: {
  options?: UseServerActionOptions<Created>;
  onResult?: (result: unknown) => void;
}) {
  const { execute, isLoading, error, validationErrors } = useServerAction(
    createThing,
    options,
  );
  return (
    <div>
      <button
        type="button"
        disabled={isLoading}
        onClick={async () => {
          const result = await execute({ name: "A thing" });
          onResult?.(result);
        }}
      >
        {isLoading ? "Saving…" : "Save"}
      </button>
      {error && <p role="alert">{error}</p>}
      {validationErrors && (
        <pre data-testid="fields">{JSON.stringify(validationErrors)}</pre>
      )}
    </div>
  );
}

const save = () => userEvent.click(screen.getByRole("button", { name: "Save" }));

/** The one toast on screen, as [title, description]. */
async function toastText(title: string) {
  const heading = await screen.findByText(title);
  // The toast is an <li>; the viewport that holds it is the <ol>.
  return heading.closest("li")!;
}

describe("useServerAction: success", () => {
  it("toasts Success with the default description", async () => {
    succeed();
    renderWithProviders(<Harness />);
    await save();
    const toast = await toastText("Success");
    expect(toast).toHaveTextContent("Operation completed successfully");
    expect(toast).not.toHaveClass("destructive");
  });

  it("toasts the caller's successMessage", async () => {
    succeed();
    renderWithProviders(
      <Harness options={{ successMessage: "Forecast recorded" }} />,
    );
    await save();
    expect(await toastText("Success")).toHaveTextContent("Forecast recorded");
  });

  it("calls onSuccess with the data and resolves to a successful result", async () => {
    succeed();
    const onSuccess = vi.fn();
    const onError = vi.fn();
    const onResult = vi.fn();
    renderWithProviders(
      <Harness options={{ onSuccess, onError }} onResult={onResult} />,
    );
    await save();
    await waitFor(() => expect(onResult).toHaveBeenCalled());
    expect(onSuccess).toHaveBeenCalledExactlyOnceWith({ id: 42 });
    expect(onError).not.toHaveBeenCalled();
    expect(onResult).toHaveBeenCalledWith({ success: true, data: { id: 42 } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("stays quiet with showToast: false, and still calls onSuccess", async () => {
    succeed();
    const onSuccess = vi.fn();
    renderWithProviders(<Harness options={{ showToast: false, onSuccess }} />);
    await save();
    await waitFor(() => expect(onSuccess).toHaveBeenCalled());
    expect(screen.queryByText("Success")).not.toBeInTheDocument();
  });

  it("is loading while the request is in flight", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.post(apiPath("/things"), async () => {
        await held;
        return HttpResponse.json({ id: 1 });
      }),
    );
    renderWithProviders(<Harness />);
    await save();
    expect(await screen.findByRole("button", { name: "Saving…" })).toBeDisabled();
    release();
    expect(await screen.findByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("invalidates the queries named in `invalidates`", async () => {
    succeed();
    let reads = 0;
    server.use(
      http.get(apiPath("/things"), () => HttpResponse.json({ reads: ++reads })),
    );
    function List() {
      const { data } = useQuery({
        queryKey: ["things", "list"],
        queryFn: () => api.get<{ reads: number }>("/things"),
      });
      return <p>reads: {data?.reads ?? "…"}</p>;
    }
    renderWithProviders(
      <>
        <List />
        <Harness options={{ invalidates: [["things"]] }} />
      </>,
    );
    await screen.findByText("reads: 1");
    await save();
    await screen.findByText("reads: 2");
  });
});

describe("useServerAction: failure", () => {
  it("toasts Error with the API's message, destructive, and exposes it as `error`", async () => {
    refuse(403, "Only admins can create competitions");
    renderWithProviders(<Harness />);
    await save();
    const toast = await toastText("Error");
    expect(toast).toHaveTextContent("Only admins can create competitions");
    expect(toast).toHaveClass("destructive");
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Only admins can create competitions",
    );
  });

  it("calls onError with the message and code, and resolves instead of rejecting", async () => {
    refuse(403, "Only admins can create competitions");
    const onSuccess = vi.fn();
    const onError = vi.fn();
    const onResult = vi.fn();
    renderWithProviders(
      <Harness options={{ onSuccess, onError }} onResult={onResult} />,
    );
    await save();
    await waitFor(() => expect(onResult).toHaveBeenCalled());
    expect(onError).toHaveBeenCalledExactlyOnceWith(
      "Only admins can create competitions",
      "UNAUTHORIZED",
    );
    expect(onSuccess).not.toHaveBeenCalled();
    expect(onResult).toHaveBeenCalledWith({
      success: false,
      error: "Only admins can create competitions",
      code: "UNAUTHORIZED",
      validationErrors: undefined,
    });
  });

  it("exposes field errors as validationErrors", async () => {
    refuse(400, "Please fix the validation errors", {
      name: ["Name is too short"],
    });
    const onResult = vi.fn();
    renderWithProviders(<Harness onResult={onResult} />);
    await save();
    expect(await screen.findByTestId("fields")).toHaveTextContent(
      '{"name":["Name is too short"]}',
    );
    expect(onResult.mock.calls[0][0]).toMatchObject({
      success: false,
      code: "VALIDATION_ERROR",
      validationErrors: { name: ["Name is too short"] },
    });
  });

  it("stays quiet with showToast: false, and still reports the error", async () => {
    refuse(403, "Not allowed");
    const onError = vi.fn();
    renderWithProviders(<Harness options={{ showToast: false, onError }} />);
    await save();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not allowed");
    expect(onError).toHaveBeenCalledWith("Not allowed", "UNAUTHORIZED");
    expect(screen.queryByText("Error")).not.toBeInTheDocument();
  });

  it("tells a signed-out reader so, whatever the endpoint said", async () => {
    refuse(401, "You must be logged in");
    renderWithProviders(<Harness />);
    await save();
    expect(await toastText("Error")).toHaveTextContent(SIGNED_OUT_MESSAGE);
    expect(screen.getByRole("alert")).toHaveTextContent(SIGNED_OUT_MESSAGE);
  });

  it("names the network when the request never got an answer", async () => {
    server.use(http.post(apiPath("/things"), () => HttpResponse.error()));
    const onError = vi.fn();
    renderWithProviders(<Harness options={{ onError }} />);
    await save();
    expect(await toastText("Error")).toHaveTextContent(NETWORK_MESSAGE);
    expect(onError).toHaveBeenCalledWith(NETWORK_MESSAGE, "UNKNOWN_ERROR");
  });

  it("asks for a reload when the answer is not JSON", async () => {
    server.use(
      http.post(apiPath("/things"), () =>
        new HttpResponse("<html></html>", {
          headers: { "Content-Type": "text/html" },
        }),
      ),
    );
    renderWithProviders(<Harness />);
    await save();
    expect(await toastText("Error")).toHaveTextContent(STALE_PAGE_MESSAGE);
  });

  it("uses the old fallback when what was thrown is not an Error", async () => {
    function Odd() {
      const { execute, error } = useServerAction(async () => {
        throw "nope";
      });
      return (
        <>
          <button type="button" onClick={() => execute()}>
            Save
          </button>
          {error && <p role="alert">{error}</p>}
        </>
      );
    }
    renderWithProviders(<Odd />);
    await save();
    expect(await toastText("Error")).toHaveTextContent(
      "An unexpected error occurred",
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "An unexpected error occurred",
    );
  });

  it("clears the last error when the next attempt starts", async () => {
    refuse(403, "Not allowed");
    renderWithProviders(<Harness options={{ showToast: false }} />);
    await save();
    await screen.findByRole("alert");
    succeed();
    await save();
    await waitFor(() =>
      expect(screen.queryByRole("alert")).not.toBeInTheDocument(),
    );
  });

  it("shows one toast at a time: the newest replaces the last", async () => {
    refuse(403, "Not allowed");
    renderWithProviders(<Harness />);
    await save();
    await toastText("Error");
    succeed();
    await save();
    await toastText("Success");
    expect(screen.queryByText("Error")).not.toBeInTheDocument();
  });
});

describe("useServerActionNoParams", () => {
  it("runs an action that takes no argument", async () => {
    server.use(
      http.get(apiPath("/things"), () => HttpResponse.json([{ id: 1 }])),
    );
    function Loader() {
      const [count, setCount] = useState<number | null>(null);
      const { execute } = useServerActionNoParams(
        () => api.get<Created[]>("/things"),
        { showToast: false, onSuccess: (data) => setCount(data.length) },
      );
      return (
        <button type="button" onClick={() => execute()}>
          {count === null ? "Load" : `Loaded ${count}`}
        </button>
      );
    }
    renderWithProviders(<Loader />);
    await userEvent.click(screen.getByRole("button", { name: "Load" }));
    expect(
      await screen.findByRole("button", { name: "Loaded 1" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Success")).not.toBeInTheDocument();
  });
});

// `renderHook` is imported for the one thing a harness cannot show: that the
// returned promise never rejects.
describe("execute", () => {
  it("never rejects", async () => {
    server.use(http.post(apiPath("/things"), () => HttpResponse.error()));
    const { QueryClient, QueryClientProvider } = await import(
      "@tanstack/react-query"
    );
    const client = new QueryClient();
    const { result } = renderHook(
      () => useServerAction(createThing, { showToast: false }),
      {
        wrapper: ({ children }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      },
    );
    let outcome: unknown;
    await act(async () => {
      outcome = await result.current.execute({ name: "x" });
    });
    expect(outcome).toMatchObject({ success: false, error: NETWORK_MESSAGE });
  });
});
