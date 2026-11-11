# Project MEAL-PLANNER

This application allow people to configure their attendance to meals.
People belongs to groups and they can apply for lunches or dinners on a weekly basis.
In addition, for each meal, they can attach a comment.

## Design
- Durable product truth (users, purpose, positioning, brand commitments): `PRODUCT.md`.
  Read it before product or copy decisions.
- The visual design system — tokens, typography, components, named rules (the "Ardoise"
  chalkboard world): `DESIGN.md`. Read it before any visual/UI work. Machine-readable
  extensions (tonal ramps, motion, component snippets) live alongside it in
  `.impeccable/design.json`.
- The UI is a React-based PWA styled with Tailwind CSS v4 (dark "Ardoise" chalkboard theme; no MUI).
- The backend is AWS Lambda written in Golang.
- Infrastructure is managed with Terraform: `packages/infrastructure`.
- Everything is deployed on AWS.
- The project is a monorepo. It does NOT use yarn workspaces: each JS package
  manages its own `node_modules` / `yarn.lock`. Run package commands with
  `yarn --cwd packages/<pkg> ...`. Root-level orchestration lives in a `Makefile`
  (targets mirror the old npm script names with `:` replaced by `-`, e.g.
  `make frontend-serve`, `make backend-deploy`); there is no root `package.json`.

## Area context (path-scoped)
Per-area docs live in `.claude/rules/` with a `paths:` frontmatter, so each loads only
when working on matching files — keeps unrelated context out of every session:
- `.claude/rules/frontend.md` — `packages/web-client-v2/**`
- `.claude/rules/backend.md` — `packages/functions/**`, `packages/infrastructure/**`
- `.claude/rules/cli.md` — `packages/cli/**`

Runbook-level infra detail lives in `docs/infrastructure/`.

## Guidelines
- Update the md files according to changes:
  - `.claude/rules/frontend.md` for frontend
  - `.claude/rules/backend.md` for API / infrastructure
  - `.claude/rules/cli.md` for CLI
  - `DESIGN.md` when the visual system itself changes (tokens, typography, a new
    primitive, a new rule) — keep `.impeccable/design.json` in sync with it
  - `PRODUCT.md` only when durable product truth changes; never for visual decisions
- Keep these docs to current state: no removed-feature history, no task checklists.
  Long operational detail goes to `docs/` with a one-line pointer.
- Never use `@path` imports here — they load eagerly into every session.
