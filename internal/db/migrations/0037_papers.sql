-- The paper library (ADR 0016): arXiv papers, one row a paper for the
-- whole site, known by the arXiv identifier without a version. The text
-- and its translation come in later steps; here is what arXiv says of a
-- paper (its arXivRaw record).
--   versions: [{n, date, size}] as arXiv lists them
--   version:  the version Keine keeps, the latest when the paper came in
--   licence:  the licence URL; '' for papers from before arXiv kept one
--   added_by: who added it; kept, never shown
CREATE TABLE papers (
    id           bigserial   PRIMARY KEY,
    arxiv_id     text        NOT NULL UNIQUE,
    title        text        NOT NULL,
    authors      text[]      NOT NULL,
    abstract     text        NOT NULL,
    categories   text[]      NOT NULL,
    comments     text        NOT NULL DEFAULT '',
    journal_ref  text        NOT NULL DEFAULT '',
    doi          text        NOT NULL DEFAULT '',
    report_no    text        NOT NULL DEFAULT '',
    licence      text        NOT NULL DEFAULT '',
    versions     jsonb       NOT NULL,
    version      integer     NOT NULL,
    submitted_at timestamptz NOT NULL,
    withdrawn    boolean     NOT NULL DEFAULT false,
    added_by     bigint      REFERENCES users (id) ON DELETE SET NULL,
    added_at     timestamptz NOT NULL DEFAULT now()
);

-- A reader's ties to a paper: added_at when they added it (to my papers).
CREATE TABLE paper_readers (
    user_id   bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    paper_id  bigint      NOT NULL REFERENCES papers (id) ON DELETE CASCADE,
    added_at  timestamptz,
    PRIMARY KEY (user_id, paper_id)
);

-- Papers are no longer a course type.
ALTER TABLE courses DROP CONSTRAINT courses_type_check;
ALTER TABLE courses ADD CONSTRAINT courses_type_check CHECK (type IN ('column', 'video'));
