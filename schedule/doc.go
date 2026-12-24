// Package schedule runs recurring tenant schedule plans on river.
//
// A plan stores a cron expression (5 fields), an IANA timezone (or empty =
// UTC), a registered kind and a misfire policy (skip/once). Due plans are
// claimed by ScannerWorker and enqueued as ploykit.schedule.fire jobs on the
// dedicated "schedule_fire" queue (QueueFire) — never the shared river
// "default" queue, so other product clients cannot steal fire jobs and this
// partial-registry client cannot consume product jobs.
//
// Fire client defaults (app/feature_schedule.go):
//   - JobTimeout: 1m (FireJobTimeout)
//   - MaxAttempts: 25 (FireMaxAttempts)
//   - SoftStopTimeout: 30s (FireSoftStopTimeout) — with the shared 15s drain
//     margin the fire worker gets a 45s stop window (FireStopWait), matching
//     the events substrate rule (SoftStopTimeout + margin).
//   - LeaderElectionDisabled: true with FetchOnlyKnownKinds: true — the events
//     client is the single river leader for the schema; partial-registry
//     clients must not run maintenance services.
//
// Plan claim + enqueue are atomic: the claim advances next_fire_at, inserts
// the fire job inside the same transaction, and only records last_fired_at
// after the insert succeeds. Any failure (including context cancellation
// during shutdown) rolls the claim back so the due firing is not lost.
//
// Kind scope: only kinds registered through RegisterKind (workspace scope) can
// be created or updated by tenants; RegisterSystemKind kinds are internal and
// rejected by Service.Create/Update. WorkspaceKinds lists tenant-selectable
// kinds for UI pickers.
package schedule
