-- A reader's reading of a paper (#251): marked read (read_at), and where
-- they got to, the id of the last sentence they had in view.
ALTER TABLE paper_readers ADD COLUMN read_at timestamptz;
ALTER TABLE paper_readers ADD COLUMN position text NOT NULL DEFAULT '';
ALTER TABLE paper_readers ADD COLUMN position_at timestamptz;
