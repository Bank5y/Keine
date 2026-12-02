-- A paper's difficulty assessment (#289): the AI's 1–5 scores of how hard
-- it is to read, overall and along five dimensions, each with its reason.
--   owner_id: NULL for the paper's one assessment every reader sees (its
--     preliminary one from the abstract, or one from its shared text); a
--     reader's own from their personal copy otherwise (ADR 0017)
--   basis: what it read, 'abstract' or 'text'
--   text_id, text_version: the text it read ('text' only), so a text
--     fetched again is assessed again
--   scores: {"overall": {"score", "reason"}, "math": …, "prerequisites": …,
--     "abstraction": …, "experiments": …, "length": …}
CREATE TABLE paper_assessments (
    id           bigserial   PRIMARY KEY,
    paper_id     bigint      NOT NULL REFERENCES papers (id) ON DELETE CASCADE,
    owner_id     bigint      REFERENCES users (id) ON DELETE CASCADE,
    basis        text        NOT NULL CHECK (basis IN ('abstract', 'text')),
    text_id      bigint      REFERENCES paper_texts (id) ON DELETE SET NULL,
    text_version integer,
    overall      integer     NOT NULL CHECK (overall BETWEEN 1 AND 5),
    scores       jsonb       NOT NULL,
    prompt       text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX paper_assessments_shared ON paper_assessments (paper_id) WHERE owner_id IS NULL;
CREATE UNIQUE INDEX paper_assessments_personal ON paper_assessments (paper_id, owner_id) WHERE owner_id IS NOT NULL;

-- when the site's last try to assess the paper failed, so the next waits
ALTER TABLE papers ADD COLUMN assessment_tried_at timestamptz;
