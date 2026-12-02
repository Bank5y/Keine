-- A paper's translated title (#288): its title in Simplified Chinese, part
-- of its metadata, the same for every reader.
--   translated_title: '' until one is made
--   translated_title_of: the title it translates, so a changed title is
--     translated again (NULL: none made yet)
--   title_tried_at: when the last try failed, so the next waits a while
ALTER TABLE papers ADD COLUMN translated_title text NOT NULL DEFAULT '';
ALTER TABLE papers ADD COLUMN translated_title_of text;
ALTER TABLE papers ADD COLUMN title_tried_at timestamptz;
