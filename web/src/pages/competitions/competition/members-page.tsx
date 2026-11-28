import { useState } from "react";

import { useCompetitionMembers } from "@/api/hooks/competition-members";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { InviteMemberDialog } from "@/components/members";
import { MembersSheet, membersCss } from "@/components/members/members-sheet";
import { sheetCss } from "@/components/prop-list/sheet";
import Link from "@/components/link";
import { describeThrownError } from "@/lib/thrown-error";

import { CompetitionGate, type GrantedAccess } from "../competition-gate";

const ownCss = `
.hxp .failed { color: var(--red-text); padding-top: 1.5rem; }
`;

/**
 * `/competitions/:competitionId/members` (frontend.md §2.2, page 10; was
 * `app/competitions/[competitionId]/members/page.tsx` and `members-panel.tsx`).
 *
 * Only a private competition has a roster; a public one gets the "No
 * membership list" sheet. As the old panel did, the roster is read after the
 * page's first paint: the masthead shows at once with "Loading the roster…",
 * and a failed read prints the API's message in red inside the panel (not an
 * error sheet).
 */
export default function MembersPage() {
  return (
    <CompetitionGate>
      {(access) => <MembersBody access={access} />}
    </CompetitionGate>
  );
}

function MembersBody({ access }: { access: GrantedAccess }) {
  const { competition } = access;
  if (!competition.is_private) {
    return (
      <InaccessiblePage
        title="No membership list"
        message="This competition is public, so it has no members list."
      />
    );
  }
  return (
    <MembersPanel
      competitionId={competition.id}
      competitionName={competition.name}
      currentUserId={access.user.id}
      // The gate resolves this from the membership role for a private
      // competition (or the site admin flag), which is exactly who may manage
      // the roster.
      canManage={access.isAdmin}
      backHref={`/competitions/${competition.id}`}
    />
  );
}

function MembersPanel({
  competitionId,
  competitionName,
  currentUserId,
  canManage,
  backHref,
}: {
  competitionId: number;
  competitionName: string;
  currentUserId: number;
  canManage: boolean;
  backHref: string;
}) {
  const query = useCompetitionMembers(competitionId);
  const [inviting, setInviting] = useState(false);

  const members = query.data ?? null;
  const count = members?.length ?? 0;
  return (
    <div className="hxp">
      <style
        dangerouslySetInnerHTML={{ __html: sheetCss + membersCss + ownCss }}
      />
      <div className="col">
        <header className="masthead">
          <h1>
            <Link href={backHref}>{competitionName}</Link>
          </h1>
        </header>

        <h2 className="kicker">
          <span>
            Members
            {members !== null && <span className="aside num"> · {count}</span>}
          </span>
          <Link className="aside" href={backHref}>
            ← Overview
          </Link>
        </h2>

        {query.error ? (
          <p className="failed">{describeThrownError(query.error)}</p>
        ) : members === null ? (
          <p className="lede">Loading the roster…</p>
        ) : (
          <>
            <div className="rosterhead">
              <span>Forecaster</span>
              {canManage && (
                <button
                  type="button"
                  className="add"
                  onClick={() => setInviting(true)}
                >
                  + Add member
                </button>
              )}
            </div>
            <MembersSheet
              members={members}
              competitionId={competitionId}
              currentUserId={currentUserId}
              canManage={canManage}
            />
          </>
        )}
      </div>

      {canManage && inviting && (
        <InviteMemberDialog
          competitionId={competitionId}
          isOpen
          onClose={() => setInviting(false)}
        />
      )}
    </div>
  );
}
