import { useFeatureFlag } from "@/api/hooks/feature-flags";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { useMe } from "@/api/hooks/session";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { OpenProps } from "@/components/open-props/open-props";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

/**
 * `/props` (frontend.md §2.2, page 17; was `app/props/page.tsx` and
 * `personal-props-page.tsx`).
 *
 * Props a reader wrote for themselves: no competition, no scoring, no
 * audience. The list is every one of them, settled ones included, because this
 * is the only place they exist. Gated on the `personal-props` flag: without it
 * the sheet says "Not available". Every row is editable here (you wrote these
 * props, so resolving them is yours to do).
 *
 * The old client wrapper existed to `router.refresh()` after a save; a save
 * now invalidates the list's query, so it is gone.
 */
export default function PersonalPropsPage() {
  const { user } = useMe();
  const flag = useFeatureFlag("personal-props");
  const props = usePropsWithUserForecasts(user?.id, null, {
    enabled: flag.enabled,
  });

  if (flag.isLoading || user === undefined) return loading.props;
  // The flag read cannot fail here: `useFeatureFlag` treats a failed read as
  // "off" (the old page printed the error's message instead).
  if (!flag.enabled) {
    return (
      <InaccessiblePage
        title="Not available"
        message="Personal props are not turned on for your account."
      />
    );
  }
  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending) return loading.props;

  return (
    <OpenProps
      props={props.data}
      title="Your props"
      kicker="Personal props"
      // This list holds every prop you ever wrote, so the useful cut is where
      // each one is in its life rather than whether you have forecasted it.
      tabs="stage"
      newHref="/props/new"
      isAdmin
    />
  );
}
