-- Reverse of 054: drop the safety-net default. Rows living in it (beyond the
-- month partitions' horizon) are lost — they only ever landed there because
-- maintenance was not running, and pre-054 they could not have been written
-- at all. Run this only on the way to rolling 035 back entirely.
ALTER TABLE audit_event DETACH PARTITION audit_event_default;
DROP TABLE audit_event_default;
