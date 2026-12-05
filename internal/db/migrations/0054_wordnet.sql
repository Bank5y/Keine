-- WordNet semantic relations and standalone entries (#280):
--   - Open English WordNet (CC BY 4.0)
--   - Open Multilingual Wordnet Chinese (omw-cmn, WordNet-style open license)
-- Kept in separate tables from ECDICT so importing one does not affect the other.

CREATE TABLE wordnet_entries (
    id        bigserial PRIMARY KEY,
    word      text      NOT NULL,
    phonetics jsonb     NOT NULL DEFAULT '[]',
    senses    jsonb     NOT NULL DEFAULT '[]',
    forms     jsonb     NOT NULL DEFAULT '[]',
    has_omw   boolean   NOT NULL DEFAULT false
);
CREATE INDEX wordnet_entries_word ON wordnet_entries (lower(word));

CREATE TABLE wordnet_relations (
    word     text   NOT NULL,
    rel_type text   NOT NULL CHECK (rel_type IN ('synonym', 'antonym', 'hypernym', 'hyponym')),
    words    text[] NOT NULL,
    PRIMARY KEY (word, rel_type)
);
CREATE INDEX wordnet_relations_word_lower ON wordnet_relations (lower(word));

CREATE TABLE wordnet_forms (
    form  text PRIMARY KEY,
    lemma text NOT NULL
);

CREATE TABLE wordnet_state (
    id         integer     PRIMARY KEY CHECK (id = 1),
    state      text        NOT NULL DEFAULT 'none' CHECK (state IN ('none', 'downloading', 'ready', 'failed')),
    error      text        NOT NULL DEFAULT '',
    entries    integer     NOT NULL DEFAULT 0,
    relations  integer     NOT NULL DEFAULT 0,
    has_omw    boolean     NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO wordnet_state (id) VALUES (1);
