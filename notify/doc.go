// Package notify is the notification domain: the in-app bell (notification
// table + preferences) plus the email adapter surface.
//
// # Transactional vs notification email — which entry to call
//
// The two product-facing send paths serve different legal and preference
// regimes; picking the wrong one is a compliance bug, not a style choice:
//
//   - NotifyService.SendEmail(ctx, to, subject, body) — TRANSACTIONAL email
//     (order receipts, password events, "your work received a comment").
//     Bypasses notification preferences and unsubscribe semantics on purpose:
//     transactional messages are exempt from CAN-SPAM bulk rules (they
//     complete a transaction the recipient initiated). Use when the message
//     belongs to an interaction the user already took part in.
//   - NotifyService.SendTypeEmail(ctx, userID, typ, to, subject, body) —
//     NOTIFICATION email (product news, digests, optional alerts). Honors
//     the user's per-type preference gate (email_enabled; users can silence
//     these). Everything promotional or optional goes through here.
//   - NotifyService.Notify / NotifyOncePerMonth — the in-app bell with
//     dedup semantics (dedup_key once-ever, once-per-month for recurring
//     nudges); pair with SendTypeEmail when a notification should also email.
//     They return only an error; NotifyWithResult / NotifyOncePerMonthWithResult
//     additionally report whether a NEW row was inserted (false = suppressed by
//     the preference gate or deduplicated), which callers counting "sent"
//     should use instead of treating a nil error as "created".
//
// # Preference gate boundary
//
// The per-type preference gate is opt-in through WithPrefGate(repo):
//
//   - Without WithPrefGate, ListPreferences returns an empty list,
//     UpsertPreference answers 503 E_UNAVAILABLE, and every send is allowed
//     (both in-app and email).
//   - With a gate wired, Notify/NotifyOncePerMonth consult in_app_enabled and
//     SendTypeEmail/SendTypeEmailOnce consult email_enabled.
//   - If the preference store query fails, the gate FAILS OPEN by default
//     (the send proceeds and a warning is logged) so a preference-store outage
//     does not silence the bell. Products with compliance obligations that
//     require deny-on-error for optional/marketing mail can call
//     WithEmailGateFailClosed.
//
// # Email retry, idempotency and rate limiting
//
// SendEmail / SendTypeEmail have no delivery ledger and no built-in dedup: a
// retry resends the message. The same applies to the SMTP adapter, which has
// no server-side idempotency. When retries are possible:
//
//   - Use SendEmailOnce / SendTypeEmailOnce with a stable business idempotency
//     key. Adapters implementing app.EmailKeyedSender (Resend) forward the key
//     to the provider (Idempotency-Key header); other adapters fall back to a
//     plain send.
//   - Remember the in-app bell is the right channel for at-least-once event
//     handlers: Notify with a DedupKey is collapsed by uq_notification_dedup.
//
// There is no per-user/per-type send rate limit in the framework; throttling
// notification emails is the caller's responsibility (or a product middleware
// in front of the event handlers that trigger them).
//
// The recipe for "event X happened, email user Y" (a comment lands on a
// work item):
//
//	func onComment(ctx context.Context, authorEmail, workTitle string) error {
//	    // transactional: the author initiated the thread — no preference gate
//	    return notifySvc.SendEmail(ctx, authorEmail,
//	        "New comment on "+workTitle, commentBody)
//	}
//
// Wiring lives in the product's event handlers (see example/cmd/app/main.go
// for NotifyService assembly); the email adapter (SMTP or dev-log) is
// injected at the composition root.
package notify
