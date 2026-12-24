-- Reverse of 055 (see 054's down for the data-loss note).
ALTER TABLE analytics_event DETACH PARTITION analytics_event_default;
DROP TABLE analytics_event_default;
