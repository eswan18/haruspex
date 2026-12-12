import { useParams } from "react-router";

import { useCategories } from "@/api/hooks/categories";
import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { useCompetition } from "@/api/hooks/competitions";
import { useMe } from "@/api/hooks/session";
import { useSuggestedProp } from "@/api/hooks/suggested-props";
import { NewPropForm } from "@/components/forms/new-prop-form";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import ErrorPage from "@/components/pages/error-page";
import { newPropAudience } from "@/lib/competition-status";
import { useSearchParams } from "@/lib/navigation";
import { canCreateProps } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";

/**
 * `/competitions/:competitionId/props/new` (frontend.md §2.2, page 14; was
 * `app/competitions/[competitionId]/props/new/page.tsx`).
 *
 * Deliberately NOT behind `CompetitionGate`: the old page never called
 * `competitionAccess`. It decided for itself, in this order:
 *
 *   id is not an integer         error      `Invalid competition ID '<raw>'`
 *   E3 fails                     error      the API's message
 *   E8 fails                     error      the API's message
 *   `canCreateProps` is false    forbidden  Unauthorized / (the two wordings)
 *   otherwise                    the form
 *
 * `?from=<id>` seeds the claim and notes from a suggestion (E37, a site
 * admin's read). Seeding is a convenience: a bad id, or a read that fails
 * (anyone but a site admin cannot read suggestions), just gives an empty
 * form. The categories read is the same: a failure is an empty list.
 *
 * All four reads start together, since none needs another's answer; the
 * decisions above are still taken in that order, so a failed role read is
 * not shown before the competition read has succeeded.
 */
export default function NewCompetitionPropPage() {
  const { competitionId: raw = "" } = useParams();
  const { user } = useMe();
  const params = useSearchParams();
  const competitionId = parseInt(raw, 10);
  const valid = !isNaN(competitionId);

  const competition = useCompetition(valid ? competitionId : undefined);
  const role = useCurrentUserRole(valid ? competitionId : undefined);
  const categories = useCategories({ enabled: valid });
  const from = params.get("from");
  const fromId = from ? Number(from) : NaN;
  const suggestion = useSuggestedProp(
    Number.isInteger(fromId) ? fromId : undefined,
    { enabled: valid },
  );

  if (!valid) return <ErrorPage title={`Invalid competition ID '${raw}'`} />;
  if (competition.error) {
    return <ApiErrorPage error={competition.error} notFoundAsError />;
  }
  if (!competition.data) return loading.competition;
  if (role.error) return <ApiErrorPage error={role.error} notFoundAsError />;
  if (!competition.data || !role.data || !user) return loading.competition;

  // A private competition is governed by its members, a public one by whoever
  // runs the site; canCreateProps holds that distinction for both this route
  // and the open-props page.
  if (
    !canCreateProps({
      isPrivate: competition.data.is_private,
      role: role.data.role,
      isSiteAdmin: user.is_admin,
    })
  ) {
    return (
      <InaccessiblePage
        title="Unauthorized"
        message={
          competition.data.is_private
            ? "Only competition admins can create propositions."
            : "Only site admins can create propositions in a public competition."
        }
      />
    );
  }

  // Wait for the two optional reads to settle (either way) before the form
  // mounts: it takes its starting values once.
  const seedPending = suggestion.isLoading;
  if (categories.isLoading || seedPending) return loading.competition;
  const seed = suggestion.data ?? null;

  return (
    <NewPropForm
      target={{
        kind: "competition",
        id: competitionId,
        name: competition.data.name,
        audience: newPropAudience(competition.data),
      }}
      categories={categories.data ?? []}
      initialText={seed?.prop_text ?? ""}
      initialNotes={seed?.notes ?? null}
    />
  );
}
