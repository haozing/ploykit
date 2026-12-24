// Package analytics is the analytics domain's public boundary. The
// implementation lives in its subpackages: analytics/app holds Event,
// TrackService and the persistence ports; analytics/adapters/pgrepo is the
// PostgreSQL repository; analytics/adapters/workers runs monthly partition
// maintenance for analytics_event. The root package exposes the partition
// descriptor helpers (RetentionTable, EnsurePartitions) for products that do
// not boot through app.App. See docs/visitor-analytics.md for the event
// boundary and privacy notes.
package analytics
