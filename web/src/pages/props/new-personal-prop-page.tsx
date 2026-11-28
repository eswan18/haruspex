import { useCategories } from "@/api/hooks/categories";
import { useFeatureFlag } from "@/api/hooks/feature-flags";
import { useMe } from "@/api/hooks/session";
import { NewPropForm } from "@/components/forms/new-prop-form";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { loading } from "@/routes/loading";

/**
 * `/props/new` (frontend.md §2.2, page 18; was `app/props/new/page.tsx`).
 *
 * The same form as a competition's, aimed at the reader's own list. Gated on
 * the `personal-props` flag: without it, "Not available". A categories read
 * that fails gives an empty list, as it did.
 */
export default function NewPersonalPropPage() {
  const { user } = useMe();
  const flag = useFeatureFlag("personal-props");
  const categories = useCategories({ enabled: flag.enabled });

  if (flag.isLoading || user === undefined) return loading.props;
  // A failed flag read is "off" here (the old page printed its message).
  if (!flag.enabled) {
    return (
      <InaccessiblePage
        title="Not available"
        message="Personal props are not turned on for your account."
      />
    );
  }
  if (categories.isLoading) return loading.props;

  return (
    <NewPropForm target={{ kind: "personal" }} categories={categories.data ?? []} />
  );
}
