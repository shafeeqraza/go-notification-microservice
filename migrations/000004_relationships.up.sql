ALTER TABLE notification.deliveries ADD CONSTRAINT fk_deliveries_current_event
    FOREIGN KEY (notification_id, current_event_id)
    REFERENCES notification.outbox_events (notification_id, event_id) DEFERRABLE INITIALLY IMMEDIATE;
ALTER TABLE notification.outbox_events
    ADD CONSTRAINT fk_outbox_delivery FOREIGN KEY (notification_id, delivery_id)
        REFERENCES notification.deliveries (notification_id, id) DEFERRABLE INITIALLY IMMEDIATE,
    ADD CONSTRAINT fk_outbox_attempt FOREIGN KEY (delivery_id, origin_attempt_no)
        REFERENCES notification.delivery_attempts (delivery_id, attempt_no) DEFERRABLE INITIALLY IMMEDIATE;

-- An initial job can cover either channel. A replacement job must be scoped
-- to this delivery and cannot also be an automatic retry.
CREATE FUNCTION notification.check_event_scope(target uuid, job uuid, replacement boolean DEFAULT false)
RETURNS void LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM notification.deliveries d
        JOIN notification.outbox_events e ON e.notification_id = d.notification_id
        WHERE d.id = target AND e.event_id = job
          AND (e.delivery_id IS NULL OR e.delivery_id = target)
          AND (NOT replacement OR (e.delivery_id IS NOT NULL AND e.origin_attempt_no IS NULL))
    ) THEN
        RAISE EXCEPTION 'Event does not cover this delivery'
            USING ERRCODE = '23514', CONSTRAINT = 'ck_event_scope';
    END IF;
END $$;

-- Constraint triggers only inspect new writes. Also check pre-upgrade rows.
SELECT notification.check_event_scope(id, current_event_id) FROM notification.deliveries;
SELECT notification.check_event_scope(delivery_id, event_id) FROM notification.delivery_attempts;
SELECT notification.check_event_scope(delivery_id, old_event_id),
       notification.check_event_scope(delivery_id, new_event_id, true) FROM notification.replay_audit;

CREATE FUNCTION notification.validate_event_scope() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    CASE TG_TABLE_NAME
        WHEN 'deliveries' THEN
            PERFORM notification.check_event_scope(NEW.id, NEW.current_event_id);
        WHEN 'delivery_attempts' THEN
            PERFORM notification.check_event_scope(NEW.delivery_id, NEW.event_id);
        WHEN 'replay_audit' THEN
            PERFORM notification.check_event_scope(NEW.delivery_id, NEW.old_event_id);
            PERFORM notification.check_event_scope(NEW.delivery_id, NEW.new_event_id, true);
    END CASE;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER ck_deliveries_scope
    AFTER INSERT OR UPDATE OF current_event_id, notification_id, id ON notification.deliveries
    FOR EACH ROW EXECUTE FUNCTION notification.validate_event_scope();
CREATE CONSTRAINT TRIGGER ck_attempts_scope
    AFTER INSERT OR UPDATE OF delivery_id, event_id ON notification.delivery_attempts
    FOR EACH ROW EXECUTE FUNCTION notification.validate_event_scope();
CREATE CONSTRAINT TRIGGER ck_replay_scope
    AFTER INSERT OR UPDATE OF delivery_id, old_event_id, new_event_id ON notification.replay_audit
    FOR EACH ROW EXECUTE FUNCTION notification.validate_event_scope();

-- Event routing is referenced by current deliveries and historical attempts.
CREATE FUNCTION notification.reject_event_reroute() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    RAISE EXCEPTION 'Event routing is immutable'
        USING ERRCODE = '23514', CONSTRAINT = 'ck_outbox_routing';
END $$;
CREATE TRIGGER ck_outbox_routing
    BEFORE UPDATE OF event_id, notification_id, delivery_id, origin_attempt_no ON notification.outbox_events
    FOR EACH ROW WHEN (
        (OLD.event_id, OLD.notification_id, OLD.delivery_id, OLD.origin_attempt_no)
        IS DISTINCT FROM (NEW.event_id, NEW.notification_id, NEW.delivery_id, NEW.origin_attempt_no)
    ) EXECUTE FUNCTION notification.reject_event_reroute();
