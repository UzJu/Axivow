# Frontend 开发约定

## Project

Axivow Console — React enterprise console built from the Ant Design Pro 6 template on Umi Max v4, antd v6, ProComponents v3. This repository is the Axivow console source, not a distribution of the upstream Ant Design Pro template.

> **Attribution**: The "AI Skills", "Architecture Essentials" and "Page Co-location" sections below are adapted from the upstream Ant Design Pro `CLAUDE.md` (MIT License, Copyright (c) 2019-present Alipay.inc, https://github.com/ant-design/ant-design-pro). The full MIT license text is in `frontend/LICENSE`.

## Commands

`npm start` (dev+mock), `npm run dev` (no mock), `npm run build` (utoopack), `npm run lint` (Biome+tsc), `npm run test` (Vitest), `npx antd lint ./src` (antd-specific checks).

Other: `npm run openapi` (regenerate the Pro-generated files in `src/services/ant-design-pro/` from `config/oneapi.json`), `npm run simple` (**irreversible** — commit first), `npm run biome` (auto-fix), `npm run tsc` (type-check only).

## Critical Rules

- **Never edit the generated files in `src/services/ant-design-pro/`** (`login.ts`, `index.ts`, ...) — auto-generated from `config/oneapi.json`, regenerate with `npm run openapi`. **Exception: `api.ts` in that directory is the hand-written Axivow API client, not generated — never let `npm run openapi` overwrite it.**
- **Biome only** — no ESLint, no Prettier. Both `npm run lint` and `npx antd lint ./src` must pass before commit
- **Always `npx antd info <Component>` before writing antd code** — don't guess APIs from memory. When the antd MCP is available in-session, `antd_info`/`antd_doc` are equivalent to `npx antd info`; `npx antd lint ./src` must still pass before commit.
- **`npm run simple` is irreversible** — always commit/branch first
- **Conventional commits** required (commitlint enforced)
- **TypeScript strict** · **Node ≥ 22** · **`package-lock.json`** (not yarn/pnpm)
- **`.umi` dir is auto-generated** — delete `src/.umi` and restart if dev server acts up
- **One dev server per checkout** — utoopack holds `frontend/.turbopack/lock`; a second instance corrupts the cache, after which the server answers JS requests with `index.html` and the console shows `Unexpected token '<'` while the page stays on 正在加载资源. The same symptom can appear after long HMR sessions with a single instance; check with `curl -sI http://localhost:8000/umi.js` (must be `text/javascript`). If you see `Unable to acquire utoo pack dev persistent cache lock`, stop the listed PID; then stop every `utoopack-dev-server`, run `rm -rf .turbopack src/.umi node_modules/@utoo/pack/cjs/.turbopack`, then start exactly one `npm run dev`. The dev port is fixed at 8000 via `PORT=8000`; if 8000 is already in use, stop the existing dev server instead of letting Umi fall back to 8001.

## List Pagination (mandatory)

- **Collections are server-paginated.** List APIs return `{items, next_cursor}` (keyset) or `{items, total, page, page_size}`; never fetch a whole organization-level collection and paginate locally.
- **Cursor lists**: use `usePagedList` (`src/hooks/usePagedList.ts`) plus `PagedFooter` (`src/components/PagedFooter`), which follow `next_cursor` for forward paging and keep visited pages for back navigation. Put server-side filters into the hook `key` so a filter change resets to page 1.
- **ProTable pages** may pass `dataSource` directly; they must not rely on ProTable's built-in `request` paging unless the endpoint is `page/page_size` based.
- **`pagination={false}`** is only for bounded detail/config tables (one resource's snapshot, fixed-size form previews). It is not acceptable for growing collections such as findings, assessments, policies, audit records, sandboxes or sessions.
- **Hard caps must be visible.** If an endpoint can only return a bounded window, show the truncation ("仅显示最近 N 条") instead of silently dropping rows.

## Explanation Copy & Status Color (mandatory)

- **Never use a colored banner, full-width notice box or large color block to carry explanatory copy.** This applies to pages, modals, drawers, forms, tables and empty states, and covers feature descriptions, field meanings, rule logic, effective timing, default behavior and static operational guidance.
- **Never implement this with antd `Alert`, `Banner`, or a colored `Card`/`div`.** Changing the color or the component name does not make a full-width explanation box acceptable.
- **Put the explanation next to the content it explains**: field help in `Form.Item extra`, section help in `Typography.Text type="secondary"` under the heading, key/value facts in `Descriptions`, long supplementary notes in `Collapse` or a details entry. Information needed for the current action stays visible by default.
- **Color expresses concrete state and action**: `Tag`, `Badge`, primary buttons and field validation feedback are appropriate.
- **`Alert` is reserved for real, current exceptions, failed operations, or blocking problems the user must handle now.** Its copy states the cause and the actionable next step.
- **Secondary explanations use an antd help affordance**: place a `Tooltip` + `QuestionCircleOutlined` next to the heading, field or control, with the explanation shown on hover. Keep information required for the current action visible; move only supplementary description into hover help.

## UI Terminology (mandatory)

- **Execution boundary copy is fixed**: say「AI Gateway 执行运行规则；端点检测后脱敏上报。」Never imply that endpoints execute run rules; endpoints only detect, redact and report.

- **User-facing state and mode labels are Chinese.** Render `observe` as「观察」and `block` as「拦截」. Never show `Observe`, `Obs`, `Block` or similar English shorthand in titles, tags, buttons, table cells, alerts, tooltips or toasts.
- Keep enum values, permission names and protocol identifiers (`observe`, `block`, `policies:publish_block`, event names) unchanged in code.
- Use one Chinese term per concept: the execution mode is「观察」/「拦截」; rule actions remain「阻断」/「改写」.

## Component Usage (mandatory)

- **Do not hand-roll UI primitives.** Every frontend component must be built from official Ant Design components (`Flex`, `Space`, `Card`, `Listy`, `Descriptions`, `Table`, `Tabs`, `Collapse`, `Tag`, `Typography`, `Alert`, `Modal`, `Drawer`, `Form`, etc.).
- **Do not recreate layout, list, card, table, notice or dialog primitives with raw `div`/`span` plus custom CSS.** Use the antd component and its props for spacing, borders, grouping and feedback.
- Custom CSS (`createStyles` / CSS Modules / Tailwind) is only for page-level layout or visual treatment that antd props cannot express; never as a substitute for an existing antd component.

## Architecture Essentials

**Config**: `config/config.ts` (defineConfig), `config/routes.ts` (declarative routes). Route `name` → `menu.xxx` i18n key; `access` field gates visibility.

**Convention files** (`src/`): `app.tsx` (runtime config + `getInitialState`), `access.ts` (permissions), `global.tsx` (side effects), `loading.tsx`, `typings.d.ts`.

**Auth**: `getInitialState()` calls `fetchCurrentUser` → `GET /api/v1/auth/me`; 401 → redirect login. `access.ts` derives capabilities from `currentUser.permissions` (permission strings such as `users:read`, `policies:publish_block`); there is no `currentUser.access === 'admin'`. Login submits to `/api/v1/auth/login`. Write requests carry an in-memory CSRF token (`X-CSRF-Token`, re-fetched from `/auth/me` after a full reload; see `src/services/ant-design-pro/api.ts`). The `admin`/`ant.design` mock credentials belong to the upstream Pro template only and do not apply to Axivow login.

**State**: server/bootstrap state stays on `useModel('@@initialState')` (currentUser/settings). Do not add a `src/models/` layer without documenting its conventions here first. ProTable `request` prop for most data loading. `@tanstack/react-query` for complex server state.

**Styling priority**: Tailwind CSS v4 (layout) → antd-style v4 / `createStyles` (theme tokens) → CSS Modules → Less (legacy only).

**Request**: built-in `request` from `@umijs/max`, configured in `src/requestErrorConfig.ts`. Cross-page/domain APIs live in `src/services/axivow/`; only one-off requests private to a single page may go in that page's `service.ts`. The boundary between generated files and the hand-written `api.ts` is defined under Critical Rules.

**i18n**: 8 locales in `src/locales/`. `useIntl().formatMessage({ id, defaultMessage })`.

**Mock**: `mock/` (global) + `src/pages/**/_mock.ts` (co-located). Express-style handlers.

**Cloudflare Worker**: `cloudflare-worker/` — separate Hono app, own `package.json`, not an npm workspace.

## AI Skills

This project ships with two built-in Claude Code Skills in `.claude/skills/`, both originating from the Ant Design Pro template and vendored into this repository. No installation is needed — run them directly. To update, review the upstream skill definitions (https://github.com/ant-design/ant-design-pro) and manually sync the matching files into `.claude/skills/`.

### `/pro-upgrade` — Project Upgrade

Run `/pro-upgrade` in Claude Code to auto-upgrade the project to the latest Ant Design Pro version. It diffs the latest template against this project and merges framework changes while preserving business code. Works for any version gap (v5→v6, v6.x→latest, etc.).

### `/antd` — Ant Design CLI

Run `/antd` in Claude Code for any antd-related work. It provides access to `@ant-design/cli` with offline metadata for antd v3/v4/v5/v6. Key commands:

- `npx antd info <Component>` — look up props/API before writing code (mandatory)
- `npx antd lint ./src` — check for deprecated or problematic usage (must pass before commit)
- `npx antd demo <Component> <demo>` — get working code examples
- `npx antd migrate <from> <to>` — migration checklist between major versions

## Page Co-location

Each page dir: `index.tsx`, optional `service.ts`, `_mock.ts`, `data.d.ts`, style files. Keep page-specific code with the page.

## General Coding Discipline

> **Attribution**: This section is adapted from the Karpathy Guidelines skill (MIT License), derived from Andrej Karpathy's public observations (original post: https://x.com/karpathy/status/2015883857489522876; skill source: https://github.com/multica-ai/andrej-karpathy-skills/blob/main/skills/karpathy-guidelines/SKILL.md). The full third-party license text is in `frontend/THIRD_PARTY_NOTICES.md`.

> 与用户全局 `~/.claude/CLAUDE.md` 冲突时，以全局沟通规则和项目根 `CLAUDE.md` 为准，本节仅作实现纪律参考。

Behavioral guidelines to reduce common LLM coding mistakes. Merge with project-specific instructions as needed.

**Tradeoff:** These guidelines bias toward caution over speed. For trivial tasks, use judgment.

### 1. Think Before Coding

**Don't assume. Don't hide confusion. Surface tradeoffs.**

Before implementing:
- State your assumptions explicitly. If uncertain, ask.
- If multiple interpretations exist, present them - don't pick silently.
- If a simpler approach exists, say so. Push back when warranted.
- If something is unclear, stop. Name what's confusing. Ask.

### 2. Simplicity First

**Minimum code that solves the problem. Nothing speculative.**

- No features beyond what was asked.
- No abstractions for single-use code.
- No "flexibility" or "configurability" that wasn't requested.
- No error handling for impossible scenarios.
- If you write 200 lines and it could be 50, rewrite it.

Ask yourself: "Would a senior engineer say this is overcomplicated?" If yes, simplify.

### 3. Surgical Changes

**Touch only what you must. Clean up only your own mess.**

When editing existing code:
- Don't "improve" adjacent code, comments, or formatting.
- Don't refactor things that aren't broken.
- Match existing style, even if you'd do it differently.
- If you notice unrelated dead code, mention it - don't delete it.

When your changes create orphans:
- Remove imports/variables/functions that YOUR changes made unused.
- Don't remove pre-existing dead code unless asked.

The test: Every changed line should trace directly to the user's request.

### 4. Goal-Driven Execution

**Define success criteria. Loop until verified.**

Transform tasks into verifiable goals:
- "Add validation" → "Write tests for invalid inputs, then make them pass"
- "Fix the bug" → "Write a test that reproduces it, then make it pass"
- "Refactor X" → "Ensure tests pass before and after"

For multi-step tasks, state a brief plan:
```
1. [Step] → verify: [check]
2. [Step] → verify: [check]
3. [Step] → verify: [check]
```

Strong success criteria let you loop independently. Weak criteria ("make it work") require constant clarification.

---

**These guidelines are working if:** fewer unnecessary changes in diffs, fewer rewrites due to overcomplication, and clarifying questions come before implementation rather than after mistakes.

---