-- Index uploaded_attachments(blob_key) so shared blob ref-count checks inside lockBlobKeyTx
-- (upload, draft delete, thread/captain delete, Drive GC, orphan attachment GC) avoid full table scans (TON-276).
CREATE INDEX IF NOT EXISTS idx_uploaded_attachments_blob_key
    ON uploaded_attachments (blob_key);
