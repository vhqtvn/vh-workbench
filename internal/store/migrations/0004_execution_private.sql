-- A run the owner made as a private try: like a private note it is never
-- put in a handoff package or shown to a participant. Whether it was later
-- shared is not stored here: a "share" entry records that (append-only).
ALTER TABLE execution ADD COLUMN private INTEGER NOT NULL DEFAULT 0;
