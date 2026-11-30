-- Annotations and explorations sit on a lesson or on a paper (#241),
-- never both. On a paper they are found in its text as the reader reads
-- it (the shared text or their personal copy: the words are the same).
ALTER TABLE annotations ALTER COLUMN course_id DROP NOT NULL;
ALTER TABLE annotations ALTER COLUMN lesson_key SET DEFAULT '';
ALTER TABLE annotations ADD COLUMN paper_id bigint REFERENCES papers (id) ON DELETE CASCADE;
ALTER TABLE annotations ADD CONSTRAINT annotations_on_one CHECK ((course_id IS NULL) <> (paper_id IS NULL));
CREATE INDEX annotations_paper ON annotations (user_id, paper_id) WHERE paper_id IS NOT NULL;

ALTER TABLE explorations ALTER COLUMN course_id DROP NOT NULL;
ALTER TABLE explorations ALTER COLUMN lesson_key SET DEFAULT '';
ALTER TABLE explorations ADD COLUMN paper_id bigint REFERENCES papers (id) ON DELETE CASCADE;
ALTER TABLE explorations ADD CONSTRAINT explorations_on_one CHECK ((course_id IS NULL) <> (paper_id IS NULL));
CREATE INDEX explorations_paper ON explorations (user_id, paper_id) WHERE paper_id IS NOT NULL;
