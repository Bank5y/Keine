-- Immutable per-turn snapshots of virtual workspace files created or edited
-- during an exploration dialogue (#295). Visible workspace state for any node
-- is resolved along its exploration_turns ancestor chain, so forked nodes stay
-- isolated and historical turns remain readable.
CREATE TABLE exploration_files (
    id             BIGSERIAL   PRIMARY KEY,
    exploration_id BIGINT      NOT NULL REFERENCES explorations(id) ON DELETE CASCADE,
    turn_id        BIGINT      NOT NULL REFERENCES exploration_turns(id) ON DELETE CASCADE,
    path           TEXT        NOT NULL,
    content        TEXT        NOT NULL,
    byte_size      INT         NOT NULL,
    op             TEXT        NOT NULL DEFAULT 'create',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (turn_id, path)
);

CREATE INDEX exploration_files_exploration_id_idx ON exploration_files (exploration_id);
CREATE INDEX exploration_files_turn_id_idx ON exploration_files (turn_id);
