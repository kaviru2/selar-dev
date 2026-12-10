# Design workshop module

A two-session **formative design workshop**, run inside the existing SELAR app and database before the main SELAR study. Students register with their normal SELAR account, are guided step by step on their phone during the in-person session, and are tracked until a follow-up session about a week later. Facilitators use a dashboard at `/admin/workshop`.

> **Research integrity.** All study wording (consent items, the Velora reading, the 12 questions with answer keys, the connection questions and the team contact) lives in one versioned file, [`services/selar-api/internal/workshop/content.json`](../services/selar-api/internal/workshop/content.json). Its `status` field reads **DRAFT, pending ethics approval**. The consent page and the dashboard show a "Draft content" warning while it does. Do not run the workshop with real participants until the approved wording replaces that file, its `version` is bumped and its `status` no longer starts with DRAFT. This follows the same rule as [QUIZZES.md](QUIZZES.md).

## Enabling it

The module is **off by default**.

| Variable | Default | Meaning |
|---|---|---|
| `WORKSHOP_ENABLED` | off | `true`/`1`/`yes` turns the module on (Go API only). While off, every workshop route returns 404. That covers `/workshop/info`, `/api/workshop/*` and `/api/admin/workshop/*`. `GET /api/users/me` is also unchanged, so nobody is redirected. |
| `WORKSHOP_GAP_DAYS` | `7` | Days between Day 1 completion and Day 7 opening. Decimals are allowed (for example `0.01` for a rehearsal). The API refuses to start on an invalid value. |

The console needs no flag of its own. It asks the API (`GET /workshop/info`): when that returns 404, `/workshop` and `/workshop/join` are 404s and the admin "Workshop" tab is hidden. Migration `026_design_workshop.sql` creates the tables; while the flag is off they stay empty.

Photos use the existing storage abstraction (`internal/storage`): local disk in development, the S3-compatible bucket in the hosted deployment. They are stored under the participant account's upload prefix (`users/<id>/uploads/workshop/`), so deleting the account also deletes the photos.

## What participants see

1. **Join link** `/workshop/join?g=G1`. This page is public. It explains the session and sends the student to the normal SELAR register or sign-in (email/password, or Google when configured), with `from=/workshop?g=G1`. The register page honours only `/workshop` as a return path, so the main study's sign-up still lands on `/library`.
2. **Consent** at `/workshop`:
   - five required consent ticks and one optional audio-recording tick, all with wording from the content file
   - the screen-out question "already in another study by this team?" ("yes" shows a thank-you and creates no record)
   - faculty and year
   - the group (pre-filled from `?g=`)
   - optional name and phone for follow-up reminders
3. On consent the API creates a participant record:
   - a stable code `P01`, `P02`, …
   - the group
   - the consent version, items and timestamp
   - an audio-consent flag
   - a counterbalanced arm assigned by rotation over the sequence number: (v1, A), (v2, B), (v1, B), (v2, A), …
4. **Day 1** (order enforced by the server; no going back):
   - About how you study
   - Draw on paper, then upload a camera photo and list features. A facilitator can tick "will photograph it" instead.
   - The Velora reading in the participant's format version (one half as a paragraph, the other as points with a figure), with a **server-side 6-minute timer**. The reading is sent only while that step is current and the timer has not expired.
   - The six questions from their set
   - Reflection: which half was harder, effort 1–9, what the reading reminded them of, and predicted % remembered. Sliders start "untouched", the server rejects a missing value, and no default is ever stored.
5. **Waiting screen** with their code until Day 7 opens. That happens `WORKSHOP_GAP_DAYS` after Day 1 completion, or earlier when a facilitator unlocks the participant or their group.
6. **Day 7** (in this order):
   - Free recall
   - Memory-map photo
   - All 12 questions, each with a "how sure" slider that must be moved
   - Your week, echoing their Day 1 prediction and asking whether they expected a test
   - Connection questions, echoing what the reading reminded them of
   - Cognitive-load questions
   - Redesign: their Day 1 drawing is shown back, and they upload a photo of their green-pen changes
   - Debrief, with the option to withdraw (unticking "I'm happy for my answers… to be used")

`/workshop` has neutral "Design workshop" branding, with no SELAR topbar, library, reader, graph or chat navigation. **Restriction policy (chosen):** while the module is enabled, any account with a workshop record is sent from the SELAR app shell to `/workshop`. That includes after the debrief, where they see "All done". Workshop participants are excluded from the main study, so they should not use SELAR itself. Turning the module off lifts the redirect for everyone.

**Withdrawal** (at the debrief, or `POST /api/workshop/withdraw`) deletes the participant's responses, answers, contacts and photos (database rows and stored objects). It keeps only the code, group, arm and timestamps, so codes are never reused and the counterbalancing record stays intact. Withdrawn participants are shown struck through on the dashboard.

## Excluding participants from the main study

Consenting sets `users.study_exclusion = 'design_workshop'`. This is a dedicated, CHECK-constrained column rather than `users.group_label`. `group_label` is free text that admins edit to record main-study conditions, so a workshop marker there could be overwritten or confused with a condition. Main-study analyses should filter `WHERE study_exclusion = ''`. Existing exports and analytics are not changed by this PR. A screened-out student is never marked.

## Facilitator run order

Use `/admin/workshop` (admin role, the same `users.role` check as the rest of `/admin`).

**Before Day 1**
- Ethics approval received; approved wording in `content.json`; `version` bumped; `status` changed.
- `WORKSHOP_ENABLED=true` on the API, then a full rehearsal on a spare phone with `WORKSHOP_GAP_DAYS` small or using Unlock: register, all of Day 1, unlock, all of Day 7, exports. Delete the rehearsal account afterwards (Settings → delete account).
- Print QR codes for `/workshop/join?g=G1` (one group code per session).
- Materials: paper, black pens, rounds of coloured pens. Keep green pens hidden until Day 7.

**Day 1 (about 90 min)**
1. Students scan the QR code, register, and consent. Their code appears at the top. They write it on the corner of their paper.
2. Step 1 (about how you study), then drawing (about 15 min, changing pen colour every 5 min).
3. Photo and feature list. For anyone who ticked "facilitator will photograph it", upload later from the participant detail page.
4. Walk-throughs: add each idea to the **Requirement finalised list** with a theory tag (transience / schema / cognitive load / other) and source codes.
5. Reading: 6 minutes, enforced by the server. **Collect their notes**, then the six questions and the reflection.
6. Students see the waiting screen. Check that every row has a drawing photo.

**Between sessions.** Send a time-and-place reminder using `contacts.csv` only. Don't mention the reading.

**Day 7 (about 40 min)**
1. On the dashboard, **Unlock Day 7** for the group (or wait for the gap).
2. Students sign in again. Steps run recall → map photo → 12 questions → week → connection → page → redesign → debrief.
3. Finalise the requirements list together and vote (▲/▼).
4. If someone attends remotely, unlock them individually and set their **Day 7 mode** to Remote.

**After**
1. Use the **Scoring** tab to confirm or override every answer. The keyword match is only a suggestion. The "To confirm" column on the participant table must reach 0 before the scores are used. Scores shown before that fall back to the suggestion.
2. Download the exports (see below). Store `contacts.csv` apart from the study data and delete it after the follow-up.

## Data captured

| Table | Contents |
|---|---|
| `workshop_participants` | code, group, arm (reading version, Day 1 set), faculty, year, consent version + items + time, audio consent, step position, reading start, Day 1 done, Day 7 unlocked/started/done, Day 7 mode, withdrawn |
| `workshop_responses` | one JSON row per completed step (validated server-side; free text is length-capped) |
| `workshop_answers` | each answer with confidence (Day 7), the keyword suggestion, and the facilitator decision with who confirmed it and when |
| `workshop_uploads` | photo metadata (kind, day, uploaded by participant or facilitator); bytes in storage |
| `workshop_events` | timeline (joined, reading started, each step done, day 7 started, unlocks, uploads, withdrawal) |
| `workshop_contacts` | optional name and phone, kept apart from study data |
| `workshop_requirements` | the requirements board: text, theory tag, source codes, votes |

**Exports** (`/api/admin/workshop/export/<name>`). Study exports carry participant codes only. No email, name or phone appears in them.

- `summary.csv`: one row per participant: arm, current step, timestamps, gap, Day 1 and Day 7 %, Day 7 split by asked-on-Day-1 vs not and by paragraph vs points, prediction and its difference from actual, mean confidence, unconfirmed answers, audio consent, mode
- `answers.csv`: every answer with set, part, format, asked-on-Day-1, confidence, suggestion and final decision
- `responses.csv`: every step response as JSON
- `requirements.csv`: the board
- `contacts.csv` (separate): code, group, email, name, phone, for active participants only

**Security properties enforced by the API and covered by tests:**
- Answer keys and keywords never appear in any participant response.
- Step order is checked under a row lock, so skipped, replayed or concurrent submissions get 409.
- Photos are checked by magic bytes (JPEG/PNG/WebP only, 6 MB max) and served with `nosniff`. A participant can read only their own photos. Admin routes need the admin role.

## Verification

- `go test ./internal/workshop` covers the content shape, the DRAFT marker, arm rotation, key stripping, keyword hints, the gap/unlock rule, `WORKSHOP_GAP_DAYS` parsing, untouched-slider rejection and the server-measured reading time.
- `go test ./internal/handler -run Workshop` needs `TEST_DATABASE_URL` and covers:
  - the full journey against real Postgres: register → consent (including screen-out and validation) → all of Day 1 → locked → individual and group unlock, plus the automatic gap → all of Day 7 → withdrawal → scoring → overview → detail → requirements → every export
  - negative cases: skipping and going back, keys leaking, another participant's photo, admin routes without admin, type and size checks, and the kill switch off (404 everywhere, no redirect)
- Console (vitest):
  - `components/workshop/WorkshopFlow.test.tsx`
  - `components/admin-workshop/WorkshopDashboard.test.tsx`
  - `lib/workshop.test.ts`
  - `app/(app)/layout.test.tsx` (redirect)
  - `proxy.test.ts` (public join link)

## What is not proven

- **Not run with participants, and the content is not approved.** The reading, questions, keys and consent text are the prototype's drafts.
- The questions have not been piloted. The run sheet's "two friends answer before reading" check has not been done, and keyword hints will mis-score some answers. That is why every answer needs confirming.
- The automated tests did not exercise camera capture on real phones (iOS Safari and Android Chrome). The 390 px layout was checked in headless Chrome with synthetic data only.
- Not tested against the hosted S3 bucket. It uses the same `storage.Store` as document uploads, which are tested, but workshop photos specifically were only stored on local disk in tests.
- No load testing beyond one room of phones on one API instance. Live board updates are 10-second polling, not push.
- The 6-minute timer is server-enforced for *what is served*. A participant who screenshots the page during the reading window still keeps it.
- Arm rotation balances by join order across all groups, not within each group.
- Scores shown before every answer is confirmed use the keyword suggestion.
