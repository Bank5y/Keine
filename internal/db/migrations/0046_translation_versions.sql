-- What a translation's units were made by, so a change to how a paper is
-- translated reaches the translations already made:
--   paper_translations.units: the version of the unit rules
--     (paper.UnitRules: what of the text is sent, and how) its units
--     follow; one behind is put in step at start, its changed units
--     translated again at the site's cost
--   paper_translation_units.prompt: the translation prompt's version a
--     done unit was translated with; one behind is only offered to the
--     reader to update ('' not yet translated)
ALTER TABLE paper_translations ADD COLUMN units integer NOT NULL DEFAULT 1;
ALTER TABLE paper_translation_units ADD COLUMN prompt text NOT NULL DEFAULT '';
UPDATE paper_translation_units SET prompt = 'paper-translation-1' WHERE state = 'done';
