-- An assignment now records the committed state its package was built from
-- (the per-project counter at that read), so "what has happened since" is a
-- comparison of id numbers instead of timestamps from different processes.
-- Assignments made before this were built just after their own insert;
-- their own id number is the closest available bound.
ALTER TABLE assignment ADD COLUMN as_of INTEGER NOT NULL DEFAULT 0;
UPDATE assignment SET as_of = CAST(substr(id, 2) AS INTEGER);
