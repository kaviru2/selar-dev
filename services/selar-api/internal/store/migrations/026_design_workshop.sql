-- Formative design workshop module (docs/WORKSHOP.md).
--
-- Everything here is inert unless the API runs with WORKSHOP_ENABLED=true.
--
-- * users.study_exclusion marks accounts that must be excluded from the main
--   SELAR study. It is a dedicated, constrained column rather than
--   users.group_label because group_label is free text that admins edit to
--   record main-study conditions; a workshop marker there could be
--   overwritten or confused with a condition. '' = not excluded.
-- * workshop_participants holds one row per consenting account: a stable
--   code (P01, P02, ...), session group, consent record, counterbalanced arm
--   and the server-enforced step position. Rows cascade with the account.
-- * workshop_contacts keeps optional name/phone apart from study data so study
--   exports never need to touch it (the email stays on users).
-- * Answers keep the keyword auto-score (a suggestion) separately from the
--   facilitator's decision (final_correct), which is NULL until confirmed.
ALTER TABLE users
    ADD COLUMN study_exclusion TEXT NOT NULL DEFAULT ''
        CHECK (study_exclusion IN ('', 'design_workshop'));

CREATE TABLE workshop_counter (
    id   BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    next INTEGER NOT NULL DEFAULT 1 CHECK (next >= 1)
);
INSERT INTO workshop_counter (id, next) VALUES (true, 1);

CREATE TABLE workshop_participants (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    seq              INTEGER NOT NULL UNIQUE CHECK (seq >= 1),
    code             TEXT NOT NULL UNIQUE CHECK (code ~ '^P[0-9]{2,}$'),
    group_label      TEXT NOT NULL DEFAULT '' CHECK (length(group_label) <= 20 AND group_label !~ '[[:cntrl:]]'),
    reading_version  TEXT NOT NULL CHECK (reading_version IN ('1', '2')),
    day1_set         TEXT NOT NULL CHECK (day1_set IN ('A', 'B')),
    faculty          TEXT NOT NULL DEFAULT '' CHECK (length(faculty) <= 100),
    year_of_study    TEXT NOT NULL DEFAULT '' CHECK (length(year_of_study) <= 20),
    consent_version  TEXT NOT NULL,
    consent_items    JSONB NOT NULL CHECK (jsonb_typeof(consent_items) = 'array'),
    consented_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    audio_consent    BOOLEAN NOT NULL DEFAULT false,
    phase            SMALLINT NOT NULL DEFAULT 1 CHECK (phase IN (1, 7)),
    step             SMALLINT NOT NULL DEFAULT 0 CHECK (step >= 0),
    read_started_at  TIMESTAMPTZ,
    day1_done_at     TIMESTAMPTZ,
    day7_unlocked_at TIMESTAMPTZ,
    day7_started_at  TIMESTAMPTZ,
    day7_done_at     TIMESTAMPTZ,
    day7_mode        TEXT CHECK (day7_mode IN ('in_person', 'remote')),
    withdrawn_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_workshop_participants_group ON workshop_participants (group_label);

CREATE TABLE workshop_contacts (
    participant_id UUID PRIMARY KEY REFERENCES workshop_participants(id) ON DELETE CASCADE,
    name           TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 120),
    phone          TEXT NOT NULL DEFAULT '' CHECK (length(phone) <= 40)
);

CREATE TABLE workshop_responses (
    participant_id UUID NOT NULL REFERENCES workshop_participants(id) ON DELETE CASCADE,
    day            SMALLINT NOT NULL CHECK (day IN (1, 7)),
    step           TEXT NOT NULL CHECK (step ~ '^[a-z0-9]{2,20}$'),
    data           JSONB NOT NULL CHECK (jsonb_typeof(data) = 'object'),
    submitted_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (participant_id, day, step)
);

CREATE TABLE workshop_answers (
    participant_id UUID NOT NULL REFERENCES workshop_participants(id) ON DELETE CASCADE,
    day            SMALLINT NOT NULL CHECK (day IN (1, 7)),
    question_id    TEXT NOT NULL CHECK (question_id ~ '^q[0-9]{1,3}$'),
    answer         TEXT NOT NULL DEFAULT '' CHECK (length(answer) <= 500),
    confidence     SMALLINT CHECK (confidence BETWEEN 0 AND 100),
    auto_correct   BOOLEAN NOT NULL,
    final_correct  BOOLEAN,
    graded_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    graded_at      TIMESTAMPTZ,
    answered_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (participant_id, day, question_id)
);
CREATE INDEX idx_workshop_answers_review ON workshop_answers (participant_id) WHERE final_correct IS NULL;

CREATE TABLE workshop_uploads (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    participant_id UUID NOT NULL REFERENCES workshop_participants(id) ON DELETE CASCADE,
    day            SMALLINT NOT NULL CHECK (day IN (1, 7)),
    kind           TEXT NOT NULL CHECK (kind IN ('drawing', 'map', 'redesign')),
    locator        TEXT NOT NULL,
    content_type   TEXT NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp')),
    size_bytes     INTEGER NOT NULL CHECK (size_bytes > 0),
    uploaded_by    TEXT NOT NULL CHECK (uploaded_by IN ('participant', 'facilitator')),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_workshop_uploads_participant ON workshop_uploads (participant_id, kind, created_at);

-- Timeline. Holds step names and counts only, never free text.
CREATE TABLE workshop_events (
    id             BIGSERIAL PRIMARY KEY,
    participant_id UUID REFERENCES workshop_participants(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{1,40}$'),
    detail         JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(detail) = 'object'),
    at             TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_workshop_events_participant ON workshop_events (participant_id, at);

-- "Requirement finalised list" board used live in the group discussion.
CREATE TABLE workshop_requirements (
    id         BIGSERIAL PRIMARY KEY,
    text       TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 500),
    theory     TEXT NOT NULL CHECK (theory IN ('transience', 'schema', 'cognitive_load', 'other')),
    sources    TEXT NOT NULL DEFAULT '' CHECK (length(sources) <= 300),
    votes      INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
