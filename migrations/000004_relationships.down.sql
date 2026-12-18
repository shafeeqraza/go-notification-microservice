DROP TRIGGER ck_outbox_routing ON notification.outbox_events;
DROP FUNCTION notification.reject_event_reroute();
DROP TRIGGER ck_replay_scope ON notification.replay_audit;
DROP TRIGGER ck_attempts_scope ON notification.delivery_attempts;
DROP TRIGGER ck_deliveries_scope ON notification.deliveries;
DROP FUNCTION notification.validate_event_scope();
DROP FUNCTION notification.check_event_scope(uuid, uuid, boolean);
ALTER TABLE notification.outbox_events DROP CONSTRAINT fk_outbox_attempt, DROP CONSTRAINT fk_outbox_delivery;
ALTER TABLE notification.deliveries DROP CONSTRAINT fk_deliveries_current_event;
