# 3. Roles, scopes and the second factor

Date: 2026-12-06
Status: Accepted

## Context

The plan names six roles (Owner, Admin, Developer, Editor, Viewer, Auditor)
and says that permissions apply per connection, database and schema, that
anything not allowed is forbidden, and that admin roles need a second factor.

## Decision

- A user holds any number of role assignments. Owner, Admin and Auditor always
  apply to the whole instance. Developer, Editor and Viewer apply to all
  connections or to one connection, optionally narrowed to a database and a
  schema.
- Instance permissions: Owner and Admin manage users and connections; Owner,
  Admin and Auditor read the audit log. Only an Owner can grant the owner role
  or change an Owner. The last enabled Owner cannot be removed.
- Data access is the highest level of all matching assignments: Viewer reads,
  Editor changes data, Developer, Admin and Owner change the structure. The
  Auditor sees no connections.
- A connection the user may not see answers "not found", not "forbidden".
- Owner and Admin need a passkey or TOTP. A session of such a user that was
  opened without one stays limited: with a factor on the account it must
  confirm it first; without one it can only set one up. This also applies to
  OIDC sign-ins, because Tuplekit cannot verify how the provider authenticated
  the user.
- Changing roles, creating or deleting users, resetting a second factor and
  deleting a connection need a passkey or TOTP confirmation from the last five
  minutes.
- Every route declares its access level and permission in one table. A test
  calls every route with every role and compares the result with a separate,
  hand-written expectation table.

## Consequences

The rules are simple to check and test. Data roles below the connection level
are stored now and enforced by the data features from milestone M1 on.
Accepting the second factor of an OIDC provider (`amr` claim) would be more
convenient for admins; it is a security trade-off and needs a separate
decision.
