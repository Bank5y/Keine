-- cleaning: the version of the cleaning a text was cleaned by
-- (paper.Cleaning); a text cleaned by an older one is fetched and cleaned
-- again in the background, and kept as it was unless its text and images
-- come out the same (its annotations would no longer find their place).
ALTER TABLE paper_texts ADD COLUMN cleaning integer NOT NULL DEFAULT 1;
