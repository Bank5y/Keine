-- A paper's text (ADR 0018): the cleaned LaTeXML document, fetched once
-- and frozen. One shared text a paper whose licence lets Keine share it;
-- otherwise one personal copy a reader who asked to read it (ADR 0017).
--   owner_id: null for the shared text, else the reader the copy is for
--   state:    queued, fetching, ready; none (arXiv has no HTML for it);
--             failed (error says why; it can be asked for again)
--   source:   arxiv (its own HTML) or ar5iv (the fallback, version unknown)
--   version:  the arXiv version the text is of; null from ar5iv
--   outline:  the section outline, [{id, kind, number, title, children}]
-- Its images are files under papers/{paper_id}/{id}/.
CREATE TABLE paper_texts (
    id         bigserial   PRIMARY KEY,
    paper_id   bigint      NOT NULL REFERENCES papers (id) ON DELETE CASCADE,
    owner_id   bigint      REFERENCES users (id) ON DELETE CASCADE,
    state      text        NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'fetching', 'ready', 'none', 'failed')),
    source     text        NOT NULL DEFAULT '' CHECK (source IN ('', 'arxiv', 'ar5iv')),
    version    integer,
    html       text        NOT NULL DEFAULT '',
    outline    jsonb       NOT NULL DEFAULT '[]',
    sentences  integer     NOT NULL DEFAULT 0,
    error      text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX paper_texts_shared ON paper_texts (paper_id) WHERE owner_id IS NULL;
CREATE UNIQUE INDEX paper_texts_personal ON paper_texts (paper_id, owner_id) WHERE owner_id IS NOT NULL;
CREATE INDEX paper_texts_queued ON paper_texts (id) WHERE state = 'queued';
