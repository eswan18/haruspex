/*
 * The replacement for the old hooks/use-server-action.ts.
 *
 * Old components call this constantly, so the name, the options, the return
 * value and the default toasts are the old ones. A ported form changes only
 * what it passes as `action`.
 *
 * DIFFERENCES FROM THE OLD HOOK
 *
 * 1. `action` is an API call, not a server action. It returns the bare
 *    result and THROWS `ApiError` on failure:
 *
 *      old:  useServerAction(createForecast, {...})        // returned a result
 *      new:  useServerAction(                               // throws ApiError
 *              (input: ForecastCreate) => api.post<IdResponse>("/forecasts", input),
 *              {...})
 *
 *    The hook turns that into the old result for you: `execute` still
 *    resolves (never rejects) to `{ success: true, data }` or
 *    `{ success: false, error, code?, validationErrors? }`.
 *
 * 2. One new option, `invalidates`: query keys (from `@/api/keys`) to
 *    invalidate after a success. This is what `revalidatePath` on the server
 *    and `router.refresh()` in `onSuccess` used to do. It runs after the
 *    success toast and before `onSuccess`. A ported `onSuccess: () =>
 *    router.refresh()` can simply be deleted in favour of it (though
 *    `useRouter().refresh()` from `@/lib/navigation` also still works: it
 *    invalidates every query).
 *
 * 3. The failure path is one path, not two. The old hook toasted either the
 *    result's error or, on a throw, `describeThrownError(err, "An unexpected
 *    error occurred")`. Every failure is now a throw, described the same
 *    way; the API client has already chosen the old sentences for "signed
 *    out", "no connection" and "stale page" (see `@/api/client`).
 *    `onError(message, code)` gets the API's error code whenever there is
 *    one; the old hook passed no code on a throw.
 *
 * 4. `validationErrors` is the API's `error.fields`.
 *
 * 5. It is a TanStack mutation underneath, so `isLoading` is the mutation's
 *    pending flag. `error` holds the last failure until the next `execute`,
 *    as before. The hook must be rendered under a `QueryClientProvider`.
 *
 * Unchanged: `showToast` (default true) governs both toasts; the success
 * toast is "Success" / `successMessage` (default "Operation completed
 * successfully"); the failure toast is "Error" / the message, destructive;
 * the toast comes before the callback.
 *
 * 6. One more new option, `showSuccessToast` (default: `showToast`): `false`
 *    keeps the failure toast but drops the success one, for a surface that
 *    saves many times in a row and says so itself (the forecasting run).
 */
import { useCallback } from "react";
import {
  useMutation,
  useQueryClient,
  type QueryKey,
} from "@tanstack/react-query";

import { isApiError } from "@/api/errors";
import { useToast } from "@/hooks/use-toast";
import type {
  ServerActionResult,
  ServerActionResultWithValidation,
} from "@/lib/server-action-result";
import { describeThrownError } from "@/lib/thrown-error";

type ActionFunction<TParams, TResult> = (params: TParams) => Promise<TResult>;

export interface UseServerActionOptions<TResult = void> {
  onSuccess?: (data: TResult) => void;
  onError?: (error: string, code?: string) => void;
  showToast?: boolean;
  /** Whether a success is toasted. Default: `showToast`. */
  showSuccessToast?: boolean;
  successMessage?: string;
  /** Query keys to invalidate after a success (API.md §4 "Invalidates"). */
  invalidates?: readonly QueryKey[];
}

const THROWN_FALLBACK = "An unexpected error occurred";

export function useServerAction<TParams = void, TResult = void>(
  action: ActionFunction<TParams, TResult>,
  options: UseServerActionOptions<TResult> = {},
) {
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const mutation = useMutation<TResult, unknown, TParams>({
    mutationFn: action,
  });
  const { mutateAsync } = mutation;

  const {
    onSuccess,
    onError,
    showToast = true,
    showSuccessToast = showToast,
    successMessage = "Operation completed successfully",
    invalidates,
  } = options;

  const execute = useCallback(
    async (
      params: TParams,
    ): Promise<
      ServerActionResult<TResult> | ServerActionResultWithValidation<TResult>
    > => {
      let data: TResult;
      try {
        data = await mutateAsync(params);
      } catch (err) {
        const message = describeThrownError(err, THROWN_FALLBACK);
        const code = isApiError(err) ? err.code : undefined;

        if (showToast) {
          toast({
            title: "Error",
            description: message,
            variant: "destructive",
          });
        }

        if (onError) {
          onError(message, code);
        }

        return {
          success: false,
          error: message,
          code,
          validationErrors: isApiError(err) ? err.fields : undefined,
        };
      }

      if (showSuccessToast) {
        toast({
          title: "Success",
          description: successMessage,
        });
      }

      if (invalidates) {
        for (const queryKey of invalidates) {
          void queryClient.invalidateQueries({ queryKey });
        }
      }

      if (onSuccess) {
        onSuccess(data);
      }

      return { success: true, data };
    },
    [
      mutateAsync,
      onSuccess,
      onError,
      showToast,
      showSuccessToast,
      successMessage,
      invalidates,
      queryClient,
      toast,
    ],
  );

  const failure = mutation.error;
  return {
    execute,
    isLoading: mutation.isPending,
    error:
      failure === null ? null : describeThrownError(failure, THROWN_FALLBACK),
    validationErrors: (isApiError(failure) && failure.fields) || null,
  };
}

/** For actions that take no parameters: `execute()` has no argument. */
export function useServerActionNoParams<TResult = void>(
  action: () => Promise<TResult>,
  options: UseServerActionOptions<TResult> = {},
) {
  const serverAction = useServerAction<void, TResult>(() => action(), options);
  const { execute: run } = serverAction;

  const execute = useCallback(() => run(undefined), [run]);

  return {
    ...serverAction,
    execute,
  };
}
