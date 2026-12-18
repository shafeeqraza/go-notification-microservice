REVOKE ALL PRIVILEGES ON notification.receipts, notification.notifications, notification.deliveries,
    notification.outbox_events, notification.delivery_attempts, notification.quarantine,
    notification.replay_audit FROM notification_runtime;

DROP INDEX notification.idx_receipts_accepted_at;
DROP INDEX notification.idx_notifications_recipient_created;
DROP INDEX notification.idx_notifications_recipient_unread;
DROP INDEX notification.idx_notifications_created_at;
DROP INDEX notification.idx_deliveries_current_event;
DROP INDEX notification.idx_deliveries_expired_leases;
DROP INDEX notification.idx_deliveries_retry_wait;
DROP INDEX notification.idx_deliveries_recovery;
DROP INDEX notification.idx_outbox_pending;
DROP INDEX notification.idx_outbox_expired_leases;
DROP INDEX notification.idx_outbox_unresolved_published;
DROP INDEX notification.idx_outbox_resolved;
DROP INDEX notification.idx_attempts_unfinished;
DROP INDEX notification.idx_quarantine_event;
DROP INDEX notification.idx_quarantine_unresolved;
DROP INDEX notification.idx_quarantine_resolved;
DROP INDEX notification.idx_replay_delivery_created;
DROP INDEX notification.idx_replay_old_event;
DROP INDEX notification.idx_replay_created_at;
