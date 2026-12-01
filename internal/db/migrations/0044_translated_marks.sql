-- An annotation or exploration made on a paper's translation is the
-- translation's: translated holds the translated words the reader
-- picked ('' on the original, and always on a lesson). It is still found by
-- its original quote, and shows only in the translated views.
ALTER TABLE annotations ADD COLUMN translated text NOT NULL DEFAULT '';
ALTER TABLE explorations ADD COLUMN translated text NOT NULL DEFAULT '';
