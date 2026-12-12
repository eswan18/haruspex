package db

import (
	"context"
	"fmt"
	"strings"
)

// CheckRole is the fail-closed startup check behind trap 1 in the package
// comment: it refuses a connection whose role row-level security would not
// apply to. It returns the role's name when the role passes, so the caller
// can log which role the server runs as.
//
// A role escapes every policy, silently, when it
//
//   - is a superuser (rolsuper),
//   - has BYPASSRLS (rolbypassrls), or
//   - owns a table that has row-level security enabled, directly or by
//     inheriting the privileges of a role that does. Nothing here is FORCE
//     ROW LEVEL SECURITY, and Postgres decides "owner" for this purpose the
//     way pg_has_role(..., 'USAGE') does: membership with INHERIT counts,
//     membership without it does not.
//
// The two attributes are never inherited through membership, so only the
// role's own are read.
//
// Views are deliberately not part of the check. Every v_ view over a table
// with policies is security_invoker, so its policies apply to whoever
// queries it, whoever owns it; and a view that were not security_invoker
// would apply them as its owner, so owning it would not exempt the current
// role either. What would exempt a reader is a non-invoker view owned by a
// role that bypasses: a property of the schema, not of this connection.
//
// It asks about current_user, never a fixed name: the question is what this
// connection can do. One plain query, no session state, so it behaves the
// same through Neon's transaction-mode pooler. A failure to ask is a
// refusal too, never a pass.
func CheckRole(ctx context.Context, q Querier) (string, error) {
	var r RoleError
	err := q.QueryRow(ctx, roleQuery).Scan(&r.Role, &r.Superuser, &r.BypassRLS, &r.OwnedTables, &r.Owners)
	if err != nil {
		return "", fmt.Errorf(strings.Join([]string{
			"Could not read the database role's attributes, so it cannot be",
			"verified that row-level security applies to this server's connection.",
			"",
			"  Cause: %w",
		}, "\n"), err)
	}
	if r.Superuser || r.BypassRLS || len(r.OwnedTables) > 0 {
		return "", &r
	}
	return r.Role, nil
}

// roleQuery reads, for current_user, the two attributes and every table
// with row-level security whose owner's privileges it has. The system
// schemas are left out; no table there has row-level security.
const roleQuery = `
SELECT r.rolname, r.rolsuper, r.rolbypassrls,
       coalesce(t.tables, '{}'), coalesce(t.owners, '{}')
FROM pg_roles r
LEFT JOIN LATERAL (
  SELECT array_agg(format('%I.%I', n.nspname, c.relname) ORDER BY n.nspname, c.relname) AS tables,
         array_agg(pg_get_userbyid(c.relowner) ORDER BY n.nspname, c.relname) AS owners
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE c.relrowsecurity
    AND n.nspname NOT IN ('pg_catalog', 'information_schema')
    AND n.nspname NOT LIKE 'pg\_toast%'
    AND pg_has_role(current_user, c.relowner, 'USAGE')
) t ON true
WHERE r.rolname = current_user`

// RoleError says the connection's role is exempt from row-level security,
// and every reason why.
type RoleError struct {
	// Role is current_user.
	Role      string
	Superuser bool
	BypassRLS bool
	// OwnedTables are the tables with row-level security whose owner's
	// privileges Role has, schema-qualified; Owners[i] owns OwnedTables[i].
	OwnedTables []string
	Owners      []string
}

// Error is the operator-facing explanation, laid out like the schema
// check's. It names roles and tables, never the connection string.
func (e *RoleError) Error() string {
	lines := []string{
		"The database role this server connects as is exempt from row-level security.",
		"Every policy would be skipped: every reader would see every private",
		"competition, and nothing would report an error.",
		"",
		fmt.Sprintf("  Connected as role %q, which:", e.Role),
	}
	if e.Superuser {
		lines = append(lines, "    - is a superuser (rolsuper)")
	}
	if e.BypassRLS {
		lines = append(lines, "    - has the BYPASSRLS attribute (rolbypassrls)")
	}
	if len(e.OwnedTables) > 0 {
		lines = append(lines, fmt.Sprintf(
			"    - owns, or is a member of a role that owns, %d table(s) with row-level security:",
			len(e.OwnedTables)))
		for i, table := range e.OwnedTables {
			owner := ""
			if i < len(e.Owners) {
				owner = e.Owners[i]
			}
			lines = append(lines, fmt.Sprintf("        - %s (owner %q)", table, owner))
		}
	}
	lines = append(lines, "",
		"  Fix: DATABASE_URL must be the application role's connection string",
		"  (app_user), not the owner's. In staging and prod it is the app's own",
		"  secret, haruspex_<env>_database_url; the owner's belongs only in",
		"  haruspex_<env>_migrate_database_url, for the migrate initContainer.",
		"  In a bifrost preview it is the role: of haruspex's registry entry.",
		"  If the role is right, give it no superuser, no BYPASSRLS, and no",
		"  membership (with INHERIT) in the role that owns the tables.",
	)
	return strings.Join(lines, "\n")
}
