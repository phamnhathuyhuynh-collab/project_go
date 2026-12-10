ALTER TABLE drops
    ADD COLUMN closes_at TIMESTAMPTZ,
    ADD CONSTRAINT drops_closes_after_opens
        CHECK (closes_at IS NULL OR closes_at > opens_at);
