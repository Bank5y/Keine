-- marking: the version of the sentence marking a text is marked by
-- (paper.Marking); a text marked by an older one is marked again at start,
-- its translations' changed units translated again.
ALTER TABLE paper_texts ADD COLUMN marking integer NOT NULL DEFAULT 1;
