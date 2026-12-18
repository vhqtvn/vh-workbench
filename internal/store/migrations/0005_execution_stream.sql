-- What the command wrote in total, as counted and hashed while it was
-- captured. The kept output (output_sha, output_size) is at most the first
-- and last halves of the capture limit; when more was written, only these
-- two columns describe the whole. NULL on runs recorded before this column:
-- for those the whole is known only when nothing was dropped.
ALTER TABLE execution ADD COLUMN output_stream_sha TEXT;
ALTER TABLE execution ADD COLUMN output_stream_size INTEGER;
