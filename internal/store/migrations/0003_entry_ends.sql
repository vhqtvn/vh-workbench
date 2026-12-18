-- The correction an entry ends: a replacing correction or a retraction.
-- Kept apart from re_id ("responds to"), which earlier versions also set on
-- corrections, so that no existing row acquires a new meaning.
ALTER TABLE entry ADD COLUMN ends TEXT;
UPDATE entry SET ends = re_id, re_id = NULL WHERE kind = 'retraction';
