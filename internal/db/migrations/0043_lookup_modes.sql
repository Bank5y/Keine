-- Each reader's selection translation path (#276): dict (the local
-- dictionary, free; no sentence or full translation) or ai (the model,
-- at the reader's cost). A reader with no row is on ai.
CREATE TABLE lookup_modes (
    user_id    bigint      PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    mode       text        NOT NULL CHECK (mode IN ('dict', 'ai')),
    updated_at timestamptz NOT NULL DEFAULT now()
);
