# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this project is

Corkboard is a calm, social-media-free announcement app for high school clubs. Club leads post announcements, staff advisors approve them, and students who follow a club see them in a chronological feed and a weekly email digest.

It exists because schools increasingly push club and school updates through Instagram, which forces teens to create social media accounts just to stay informed. Corkboard is the digital version of the corkboard outside the school office: useful, quiet, and not designed to be addictive.

This is a personal side project built for learning and as a portfolio piece. The owner is an experienced engineering manager moving toward an IC role, and is using this project to deepen Go skills and demonstrate strong engineering practices: quality gates, testing, security, and a thoughtful AI-assisted workflow.

## How to work with me

These rules matter more than speed.

- **One step at a time.** Work only on the current step of the build plan below. Do not jump ahead or scaffold future features.
- **Work in PR-sized chunks.** Group the work in a step into a few PRs, each a feature I can see or try where possible, rather than one PR per small piece. Keep moving: I want to get to product features, not spend weeks on setup.
- **Plan once per PR.** Before starting a PR, give me a short plan and wait for my go-ahead, then build the whole PR without checking in on each piece. Stop and ask only for real decisions or surprises.
- **Teach the Go briefly.** I'm learning idiomatic Go. In the PR description, add a few short notes on Go idioms or standard library features worth knowing, and point out any piece that would be a good exercise to read or rewrite. Keep explanations out of the way while building.
- **Small, focused commits.** One logical change per commit, with clear messages (Conventional Commits style: `feat:`, `fix:`, `test:`, `chore:`, `docs:`, `ci:`).
- **One branch per commit.** Create a new feature branch off the latest `main` for every new commit, and open its PR from that branch into `main`. Do not reuse long-lived branches.
- **Never push, merge, or open PRs without asking.**
- **Checks pass locally first.** Run the same checks CI runs before calling a task done.
- **Log decisions.** When we make a meaningful technical choice, add a short entry to `DECISIONS.md` (date, decision, alternatives considered, reasoning).
- **Flag uncertainty.** If you're unsure about something, say so rather than guessing. If you notice a problem outside the current task, mention it instead of fixing it silently.
- **No secrets in the repo.** Configuration comes from environment variables. `.env` files stay in `.gitignore`. Provide a `.env.example` with placeholder values instead.

## Product principles

These shape design decisions, not just copy:

- **Calm by design.** No likes, view counts, streaks, infinite scroll, or engagement algorithms. The feed is chronological and ends.
- **Privacy first.** The users are teenagers. Collect the minimum data needed, never sell or share it, and prefer deleting old data over keeping it.
- **Works for people who never open the app.** The email digest is a first-class feature, not an afterthought.
- **Accessible.** Meet WCAG 2.1 AA. Accessibility checks run in CI.

## Stack

| Layer | Choice |
| --- | --- |
| Frontend | React + Vite + TypeScript, TanStack Query, installable as a PWA |
| Backend | Go, standard library `net/http` routing (or chi if needed) |
| API contract | OpenAPI spec in `openapi/`; Go server code generated with oapi-codegen, TypeScript client with openapi-typescript |
| Database | Postgres, queries with sqlc |
| Auth | Our own magic-link authentication in Go, with secure session cookies |
| Authorization | Role checks in Go middleware |
| Email | Resend |
| Testing | Go `testing` + testcontainers (real Postgres), Vitest, Playwright, axe |
| CI | GitHub Actions |
| Local dev | Postgres in Docker |
| Hosting | Later, only when sharing the app: Cloudflare Pages (frontend), Render (API), separate managed Postgres. Until then, everything runs locally. |

## Repo layout

```
corkboard/
  api/          Go backend
  web/          React frontend
  openapi/      shared API contract (source of truth)
  .github/      CI workflows
  CLAUDE.md
  DECISIONS.md
  README.md
```

## API contract rules

- `openapi/openapi.yaml` is the single source of truth for the API.
- Change the spec first, then regenerate code. Never hand-edit generated files.
- CI fails if generated code is out of date with the spec.
- Every endpoint requires sign-in unless it has `security: []`. To limit an endpoint to some base roles, add `x-allowed-roles: [admin]`. The API enforces both from the spec before the handler runs, and `TestEveryOperationEnforcesItsAccessRule` checks every endpoint automatically. Checks that depend on a specific club, like "leads this club", belong in the handler.

## Security expectations

- Magic-link tokens: cryptographically random, stored hashed, short expiry, single use.
- Session cookies: `HttpOnly`, `Secure`, `SameSite`.
- Every endpoint enforces authorization in middleware, and has tests proving that roles without access are rejected.
- Parameterized queries only (sqlc handles this). Validate all input at the API boundary.

## Roles

| Role | Can do |
| --- | --- |
| Student | Browse clubs, follow and unfollow, read published announcements, manage digest settings |
| Club lead | Everything a student can, plus draft and submit announcements for their own club |
| Staff advisor | Approve or return announcements for clubs they advise |
| School admin | Manage clubs, assign club leads and advisors |

## Announcement states

`draft` → `pending_review` → `published`, or `pending_review` → `returned` (with a note) → back to `draft`. Every valid and invalid transition is tested.

## v1 scope

**In:** one school, the four roles above, club directory with following, announcements with optional event date/time/location, the approval workflow, a chronological feed, a weekly email digest.

**Out (do not build yet):** comments, DMs, images, multiple schools, push notifications, native apps, calendar (ICS) feeds, Postgres row-level security.

## Build plan

Current step: **3. Clubs and following**

1. **Foundation.** Monorepo structure, Go health-check endpoint, React page that calls it, OpenAPI spec with code generation, local Postgres in Docker. CI runs Go tests, `go vet`, linting, TypeScript checks, and an OpenAPI drift check, all blocking merges. Deployment is deferred until the app is shared (see `DECISIONS.md`).
2. **Auth and roles.** Magic-link sign-in, sessions, user roles, authorization middleware, and tests proving each role can't do what it shouldn't. Done. Real email through Resend and the Cloudflare `/api` proxy wait until the app is shared.
3. **Clubs and following.** Club directory, club pages, follow and unfollow. Club lead and staff advisor checks, and their tests, arrive here with clubs.
4. **Announcements and approval.** The state machine above, with tests for every transition.
5. **The feed.** Chronological feed of published posts from followed clubs.
6. **Weekly digest.** Scheduled Go job emailing each student their followed clubs' posts.
7. **Polish and write-up.** Demo seed data, architecture notes in the README, accessibility pass, and a write-up of the AI-assisted workflow.

Update "Current step" above when a step is complete.

## Commands

Run from the repo root. `make help` lists every target.

**One-time setup:** install Go, Node (version in `.nvmrc`, via fnm), Docker Desktop, golangci-lint, and sqlc 1.31.1. Then copy `.env.example` to `.env`, run `npm --prefix web ci`, and run `make db-up` and `make migrate`.

| Task | Command |
| --- | --- |
| Start or stop local Postgres | `make db-up` / `make db-down` |
| Apply database migrations | `make migrate` (also `migrate-status`, `migrate-down`) |
| Create a migration | `make migration name=create_clubs` |
| Run the API on port 8080 | `make dev-api` |
| Run the web app on port 5173, with `/api` forwarded to the API | `make dev-web` |
| Sign in locally | `make create-admin email=you@school.org` once, then request a link at localhost:5173. Emails aren't sent yet: the link appears in the `make dev-api` log |
| Regenerate code after changing the spec, queries, or migrations | `make generate` |
| Run tests | `make test` (or `test-api`, `test-web`) |
| Lint | `make lint` (or `lint-api`, `lint-web`) |
| Type check | `make typecheck` |
| Check generated code is current | `make check-generated` |
| Run everything CI runs | `make check` |

For the local database (psql, handy queries, resetting, GUI clients, and troubleshooting), see `docs/database.md`.
