-- Optional display name on readers' own models (#307), matching site_models'
-- provider/model naming while falling back to model when blank.
ALTER TABLE own_models ADD COLUMN display_name text NOT NULL DEFAULT '';
