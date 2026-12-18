CREATE INDEX idx_receipts_accepted_at ON notification.receipts (accepted_at, notification_id);
CREATE INDEX idx_notifications_recipient_created ON notification.notifications (recipient_id, created_at DESC, id DESC);
CREATE INDEX idx_notifications_recipient_unread ON notification.notifications (recipient_id, created_at DESC, id DESC)
    WHERE read_at IS NULL;
CREATE INDEX idx_notifications_created_at ON notification.notifications (created_at, id);
CREATE INDEX idx_deliveries_current_event ON notification.deliveries (current_event_id);
CREATE INDEX idx_deliveries_expired_leases ON notification.deliveries (lease_until, id)
    WHERE status = 'in_progress';
CREATE INDEX idx_deliveries_retry_wait ON notification.deliveries (next_attempt_at, id)
    WHERE status = 'retry_wait';
CREATE INDEX idx_deliveries_recovery ON notification.deliveries (updated_at, id)
    WHERE status IN ('held','exhausted');
CREATE INDEX idx_outbox_pending ON notification.outbox_events (available_at, event_id)
    WHERE status = 'pending' AND resolved_at IS NULL;
CREATE INDEX idx_outbox_expired_leases ON notification.outbox_events (lease_until, event_id)
    WHERE status = 'claimed' AND resolved_at IS NULL;
CREATE INDEX idx_outbox_unresolved_published ON notification.outbox_events (published_at, event_id)
    WHERE status = 'published' AND resolved_at IS NULL;
CREATE INDEX idx_outbox_resolved ON notification.outbox_events (resolved_at, event_id)
    WHERE resolved_at IS NOT NULL;
CREATE INDEX idx_attempts_unfinished ON notification.delivery_attempts (started_at, delivery_id)
    WHERE finished_at IS NULL;
CREATE INDEX idx_quarantine_event ON notification.quarantine (event_id)
    WHERE event_id IS NOT NULL;
CREATE INDEX idx_quarantine_unresolved ON notification.quarantine (first_seen_at, dedup_key)
    WHERE resolved_at IS NULL;
CREATE INDEX idx_quarantine_resolved ON notification.quarantine (resolved_at, dedup_key)
    WHERE resolved_at IS NOT NULL;
CREATE INDEX idx_replay_delivery_created ON notification.replay_audit (delivery_id, created_at DESC);
CREATE INDEX idx_replay_old_event ON notification.replay_audit (old_event_id);
CREATE INDEX idx_replay_created_at ON notification.replay_audit (created_at, action_id);

GRANT SELECT, INSERT ON notification.receipts, notification.notifications, notification.deliveries,
    notification.outbox_events, notification.delivery_attempts, notification.quarantine TO notification_runtime;
GRANT SELECT ON notification.replay_audit TO notification_runtime;
GRANT UPDATE (read_at) ON notification.notifications TO notification_runtime;
GRANT UPDATE (status, current_event_id, attempt_count, next_attempt_at, lease_token, lease_until,
              provider_id, last_error_code, updated_at) ON notification.deliveries TO notification_runtime;
GRANT UPDATE (status, available_at, attempt_count, lease_token, lease_until, last_error_code,
              published_at, resolved_at) ON notification.outbox_events TO notification_runtime;
GRANT UPDATE (finished_at, outcome, provider_id, error_code) ON notification.delivery_attempts TO notification_runtime;
