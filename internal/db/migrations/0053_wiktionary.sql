-- Supplementary English dictionary (#279): pruned English Wiktionary entries
-- from kaikki.org (CC BY-SA 4.0), kept separate from ECDICT tables.
CREATE TABLE wiktionary_entries (
    id           bigserial PRIMARY KEY,
    word         text      NOT NULL,
    sw           text      NOT NULL,
    pos          text      NOT NULL DEFAULT '',
    phonetics    jsonb     NOT NULL DEFAULT '[]'::jsonb,
    glosses      text[]    NOT NULL DEFAULT '{}',
    translations text[]    NOT NULL DEFAULT '{}',
    forms        jsonb     NOT NULL DEFAULT '[]'::jsonb,
    form_only    boolean   NOT NULL DEFAULT false
);
CREATE INDEX wiktionary_entries_word ON wiktionary_entries (lower(word));
CREATE INDEX wiktionary_entries_sw ON wiktionary_entries (sw);

-- Inflected forms to base words (lemmas) extracted from Wiktionary's forms[]
-- and form_of senses, enabling lemmatization even without ECDICT.
CREATE TABLE wiktionary_forms (
    form  text PRIMARY KEY,
    lemma text NOT NULL
);

-- Where Wiktionary stands: none (never downloaded), downloading, ready,
-- failed (error says why; it can be downloaded again).
CREATE TABLE wiktionary_state (
    id         integer     PRIMARY KEY CHECK (id = 1),
    state      text        NOT NULL DEFAULT 'none' CHECK (state IN ('none', 'downloading', 'ready', 'failed')),
    error      text        NOT NULL DEFAULT '',
    entries    integer     NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO wiktionary_state (id) VALUES (1);
