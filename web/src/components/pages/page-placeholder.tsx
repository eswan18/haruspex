/**
 * TEMPORARY. What every page renders until its own task fills the file in:
 * the route's name, so the routing, the guard and the shell can be exercised
 * end to end. Delete this file when the last page stops using it.
 */
export function PagePlaceholder({
  name,
  pattern,
}: {
  /** The page's name, e.g. "Standings". */
  name: string;
  /** The route pattern, e.g. "/competitions/:competitionId/standings". */
  pattern: string;
}) {
  return (
    <main className="p-8" data-placeholder={pattern}>
      <h1 className="text-xl font-semibold">{name}</h1>
      <p className="riso-quiet mt-2 text-sm">
        <code>{pattern}</code> has not been ported yet.
      </p>
    </main>
  );
}
