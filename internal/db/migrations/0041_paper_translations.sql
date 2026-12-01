-- A paper's full translation (#255): of one text, shared when the paper's
-- licence lets a translation be shared (owner_id null), else its
-- requester's own (ADR 0017).
--   requested_by: who started it; charged, and told when it is done
--   state:        queued, running (a worker has it), paused (paused says
--                 why: credits, or no model to translate with), done
--   notified:     the requester was told it is done (once)
CREATE TABLE paper_translations (
    id           bigserial   PRIMARY KEY,
    text_id      bigint      NOT NULL REFERENCES paper_texts (id) ON DELETE CASCADE,
    owner_id     bigint      REFERENCES users (id) ON DELETE CASCADE,
    requested_by bigint      REFERENCES users (id) ON DELETE SET NULL,
    state        text        NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'paused', 'done')),
    paused       text        NOT NULL DEFAULT '' CHECK (paused IN ('', 'credits', 'model')),
    notified     boolean     NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX paper_translations_shared ON paper_translations (text_id) WHERE owner_id IS NULL;
CREATE UNIQUE INDEX paper_translations_personal ON paper_translations (text_id, owner_id) WHERE owner_id IS NOT NULL;
CREATE INDEX paper_translations_queued ON paper_translations (id) WHERE state = 'queued';

-- A unit of a translation (a paragraph, caption, heading, footnote or the
-- title), in reading order.
--   source:   the unit as it is sent: its sentences, placeholders in, and
--             the markup each placeholder stands for
--   state:    pending, done, failed (error says why; it can be retried)
--   payer_id: who pays for translating it: the requester, or whoever
--             retried it; null for the site (an admin's redo)
--   result:   the translation, {whole, sentences: [{id, html}]}
--   round:    an admin's redo replaces the units with the next round, so
--             a batch of the last round still under way keeps nothing
CREATE TABLE paper_translation_units (
    translation_id bigint  NOT NULL REFERENCES paper_translations (id) ON DELETE CASCADE,
    position       integer NOT NULL,
    unit_id        text    NOT NULL,
    section        text    NOT NULL DEFAULT '',
    source         jsonb   NOT NULL,
    state          text    NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'failed')),
    payer_id       bigint  REFERENCES users (id) ON DELETE SET NULL,
    result         jsonb,
    error          text    NOT NULL DEFAULT '',
    round          integer NOT NULL DEFAULT 0,
    PRIMARY KEY (translation_id, position)
);
CREATE INDEX paper_translation_units_pending ON paper_translation_units (translation_id, position) WHERE state = 'pending';

ALTER TABLE turn_models DROP CONSTRAINT turn_models_kind_check;
ALTER TABLE turn_models ADD CONSTRAINT turn_models_kind_check
    CHECK (kind IN ('analysis', 'followup', 'report', 'concept_index', 'translation'));
