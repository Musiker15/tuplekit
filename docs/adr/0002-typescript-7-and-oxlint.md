# 2. TypeScript 7 with oxlint, OpenAPI generator on TypeScript 5

Date: 2026-12-05
Status: Accepted

## Context

The project uses the newest stable version of each dependency. For TypeScript
that is 7.0, the native compiler. Two tools do not support it yet:

- typescript-eslint 8.74 accepts TypeScript below 6.1 only.
- openapi-typescript 7.13 uses the compiler API of TypeScript 5 and fails with
  TypeScript 7.

eslint-plugin-jsx-a11y also does not support ESLint 10 yet.

## Decision

- The frontend type-checks with TypeScript 7.
- Linting uses oxlint instead of ESLint. oxlint needs no TypeScript package and
  ships the rules of typescript-eslint, eslint-plugin-react,
  eslint-plugin-react-hooks and eslint-plugin-jsx-a11y.
- openapi-typescript lives in its own package under `web/tools/openapi` with
  TypeScript 5.9. It only generates `web/src/api/schema.d.ts`; the CI checks
  that the generated file is current.

## Consequences

oxlint has no type-aware rules. Type errors are caught by `tsc`. When
openapi-typescript supports TypeScript 7, the separate package can go away.
Dependabot watches both package directories.
