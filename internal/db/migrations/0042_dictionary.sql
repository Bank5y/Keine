-- The dictionary of selection translation (#258): ECDICT (MIT), which an
-- admin downloads; not in the image (its CSV is 63 MB).
--   sw: the word stripped to lower-case letters and digits, as ECDICT
--       matches a word written another way
CREATE TABLE dict_entries (
    id          bigserial PRIMARY KEY,
    word        text      NOT NULL,
    sw          text      NOT NULL,
    phonetic    text      NOT NULL DEFAULT '',
    translation text      NOT NULL DEFAULT '',
    exchange    text      NOT NULL DEFAULT '',
    tag         text      NOT NULL DEFAULT ''
);
CREATE INDEX dict_entries_word ON dict_entries (lower(word));
CREATE INDEX dict_entries_sw ON dict_entries (sw);

-- ECDICT's lemma list: each form (lower case) to its lemma.
CREATE TABLE dict_lemmas (
    form  text PRIMARY KEY,
    lemma text NOT NULL
);

-- Where the dictionary stands: none (never downloaded), downloading,
-- ready, failed (error says why; it can be downloaded again).
CREATE TABLE dict_state (
    id         integer     PRIMARY KEY CHECK (id = 1),
    state      text        NOT NULL DEFAULT 'none' CHECK (state IN ('none', 'downloading', 'ready', 'failed')),
    error      text        NOT NULL DEFAULT '',
    entries    integer     NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO dict_state (id) VALUES (1);
