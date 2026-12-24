// Package metrics is the framework's Prometheus/OpenTelemetry metrics surface:
// a per-product Registry (counters, histograms, gauges exported through
// OpenTelemetry to a Prometheus registry) plus a Mount that serves /metrics
// and records HTTP request metrics.
//
// Two layers of in-process state exist:
//   - OpenTelemetry instruments backed by the Prometheus exporter (scrape
//     endpoint);
//   - a mirrors map backing Snapshot() for tests/health, bounded for
//     attributed metrics so caller-derived labels cannot grow memory
//     unboundedly.
//
// The zero-value Config of NewMount enables the mount with an open /metrics
// endpoint (legacy semantics; see Config godoc).
package metrics
