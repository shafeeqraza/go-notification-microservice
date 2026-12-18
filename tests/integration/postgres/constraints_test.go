//go:build integration

package postgres_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func verifyCatalog(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	constraints := strings.Fields(`
        pk_receipts uq_receipts_notification uq_receipts_sender_notification
        ck_receipts_identity ck_receipts_fingerprint pk_notifications
        fk_notifications_receipt ck_notifications_content ck_notifications_metadata
        ck_notifications_read pk_deliveries fk_deliveries_notification
        uq_deliveries_channel uq_deliveries_notification_id uq_deliveries_provider_key
        ck_deliveries_destination ck_deliveries_status ck_deliveries_count
        ck_deliveries_retry ck_deliveries_lease pk_outbox
        fk_outbox_notification uq_outbox_notification_event uq_outbox_origin
        ck_outbox_origin ck_outbox_version ck_outbox_count
        ck_outbox_status ck_outbox_published ck_outbox_lease
        pk_attempts uq_attempts_event_delivery fk_attempts_delivery
        fk_attempts_event ck_attempts_number ck_attempts_outcome
        ck_attempts_finished pk_quarantine fk_quarantine_event
        ck_quarantine_reason ck_quarantine_evidence ck_quarantine_resolution
        pk_replay uq_replay_new_event fk_replay_delivery
        fk_replay_old_event fk_replay_new_event ck_replay_operator
        ck_replay_attempts ck_replay_events fk_deliveries_current_event
        fk_outbox_delivery fk_outbox_attempt
        ck_deliveries_scope ck_attempts_scope ck_replay_scope`)
	check(t, conn, `SELECT count(*)=cardinality($1::text[]) FROM pg_constraint
        WHERE connamespace='notification'::regnamespace AND convalidated AND conname=ANY($1::text[])`, constraints)
	indexes := strings.Fields(`
        uidx_outbox_initial_event uidx_attempts_active_delivery
        idx_receipts_accepted_at idx_notifications_recipient_created idx_notifications_recipient_unread
        idx_notifications_created_at idx_deliveries_current_event idx_deliveries_expired_leases
        idx_deliveries_retry_wait idx_deliveries_recovery idx_outbox_pending
        idx_outbox_expired_leases idx_outbox_unresolved_published idx_outbox_resolved
        idx_attempts_unfinished idx_quarantine_event idx_quarantine_unresolved
        idx_quarantine_resolved idx_replay_delivery_created idx_replay_old_event
        idx_replay_created_at`)
	check(t, conn, `SELECT count(*)=cardinality($1::text[]) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid
        WHERE relnamespace='notification'::regnamespace AND indisvalid AND indisready AND relname=ANY($1::text[])`, indexes)
}

func constraints(t *testing.T, owner, app *pgx.Conn) {
	verifyCatalog(t, app)
	// Deterministic UUIDs keep the channel and event names visible in each assertion.
	// Two notifications each have an initial event. Only the first has both channels.
	sql(t, app, `INSERT INTO notification.receipts(source_service,idempotency_key,notification_id,fingerprint_version,fingerprint)
        VALUES ('okr','one',md5('item')::uuid,1,decode(repeat('aa',32),'hex')),
               ('okr','two',md5('second')::uuid,1,decode(repeat('bb',32),'hex'));
        INSERT INTO notification.notifications(id,recipient_id,source_service,type,subject,body)
        SELECT notification_id,'user',source_service,'test','title','body' FROM notification.receipts;
        INSERT INTO notification.outbox_events(event_id,notification_id)
        VALUES (md5('initial')::uuid,md5('item')::uuid),(md5('second-job')::uuid,md5('second')::uuid);
        INSERT INTO notification.deliveries(id,notification_id,channel,current_event_id,provider_key,email_ciphertext)
        VALUES (md5('push')::uuid,md5('item')::uuid,'push',md5('initial')::uuid,gen_random_uuid(),NULL),
               (md5('email')::uuid,md5('item')::uuid,'email',md5('initial')::uuid,gen_random_uuid(),'protected');
        INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id)
        VALUES (md5('push')::uuid,1,md5('initial')::uuid),(md5('email')::uuid,1,md5('initial')::uuid)`)
	reject(t, app, "23514", `UPDATE notification.delivery_attempts SET outcome='accepted'`)
	sql(t, app, `UPDATE notification.delivery_attempts SET outcome='temporary_failure',finished_at=now();
        INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,origin_attempt_no)
        VALUES (md5('retry')::uuid,md5('item')::uuid,md5('email')::uuid,1),
               (md5('replay')::uuid,md5('item')::uuid,md5('email')::uuid,NULL),
               (md5('other-channel')::uuid,md5('item')::uuid,md5('push')::uuid,NULL);
        UPDATE notification.deliveries SET current_event_id=md5('retry')::uuid,status='retry_wait',next_attempt_at=now()
        WHERE channel='email';
        INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id)
        VALUES (md5('email')::uuid,2,md5('retry')::uuid);
        INSERT INTO notification.quarantine(dedup_key,reason,evidence) VALUES ('invalid','malformed','{}');
        UPDATE notification.outbox_events SET resolved_at=now() WHERE event_id=md5('initial')::uuid`)
	check(t, app, `SELECT NOT EXISTS (SELECT FROM notification.outbox_events
        WHERE event_id=md5('initial')::uuid AND status='pending' AND resolved_at IS NULL)`)

	const addEvent = "INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,origin_attempt_no) VALUES "
	const addAttempt = "INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id) VALUES "
	const addDelivery = "INSERT INTO notification.deliveries(id,notification_id,channel,current_event_id,provider_key,email_ciphertext) VALUES "
	const audit = "INSERT INTO notification.replay_audit(action_id,operator_id,reason,delivery_id,old_event_id,new_event_id,additional_attempts) VALUES "
	for _, tc := range []struct{ code, q string }{
		{"23505", `INSERT INTO notification.receipts SELECT * FROM notification.receipts LIMIT 1`},
		{"23514", `INSERT INTO notification.receipts VALUES ('okr','zero',gen_random_uuid(),1,'bad')`},
		{"23503", `INSERT INTO notification.notifications VALUES(gen_random_uuid(),'u','wrong','t','s','b')`},
		{"23514", `UPDATE notification.notifications SET read_at=created_at - interval '1 day'`},
		{"23505", addDelivery + `(gen_random_uuid(),md5('item')::uuid,'push',md5('initial')::uuid,gen_random_uuid(),NULL)`},
		{"23514", addDelivery + `(gen_random_uuid(),md5('second')::uuid,'sms',md5('second-job')::uuid,gen_random_uuid(),NULL)`},
		{"23514", addDelivery + `(gen_random_uuid(),md5('second')::uuid,'email',md5('second-job')::uuid,gen_random_uuid(),NULL)`},
		{"23514", addDelivery + `(gen_random_uuid(),md5('second')::uuid,'push',md5('second-job')::uuid,gen_random_uuid(),'address')`},
		{"23514", "UPDATE notification.deliveries SET status='in_progress',next_attempt_at=NULL"},
		{"23514", "UPDATE notification.deliveries SET lease_until=now()"},
		{"23514", "UPDATE notification.deliveries SET status='retry_wait',next_attempt_at=NULL"},
		{"23514", `UPDATE notification.deliveries SET current_event_id=md5('retry')::uuid WHERE channel='push'`},
		{"23503", addEvent + `(gen_random_uuid(),md5('second')::uuid,md5('push')::uuid,NULL)`},
		{"23503", addEvent + `(gen_random_uuid(),md5('item')::uuid,md5('push')::uuid,100)`},
		{"23505", addEvent + `(gen_random_uuid(),md5('item')::uuid,md5('email')::uuid,1)`},
		{"23505", addEvent + `(gen_random_uuid(),md5('item')::uuid,NULL,NULL)`},
		{"23514", addEvent + `(gen_random_uuid(),md5('item')::uuid,NULL,1)`},
		{"23514", "UPDATE notification.outbox_events SET status='published'"},
		{"23514", "UPDATE notification.outbox_events SET status='claimed',lease_token=gen_random_uuid()"},
		{"23514", addAttempt + `(md5('push')::uuid,2,md5('retry')::uuid)`},
		{"23514", addAttempt + `(md5('push')::uuid,2,md5('second-job')::uuid)`},
		{"23505", addAttempt + `(md5('email')::uuid,3,md5('replay')::uuid)`},
		{"23505", addAttempt + `(md5('push')::uuid,2,md5('initial')::uuid)`},
		{"23505", "INSERT INTO notification.quarantine SELECT * FROM notification.quarantine"},
	} {
		reject(t, app, tc.code, tc.q)
	}
	for _, q := range []string{
		"UPDATE notification.receipts SET source_service=' ' WHERE idempotency_key='two'",
		"UPDATE notification.notifications SET metadata='[]'",
		"UPDATE notification.notifications SET body=' '",
		"UPDATE notification.deliveries SET status='unknown',next_attempt_at=NULL",
		"UPDATE notification.deliveries SET attempt_count=-1",
		"UPDATE notification.outbox_events SET version=0",
		"UPDATE notification.outbox_events SET status='unknown'",
		"UPDATE notification.outbox_events SET attempt_count=-1",
		"UPDATE notification.delivery_attempts SET outcome='invalid' WHERE finished_at IS NOT NULL",
		"UPDATE notification.delivery_attempts SET attempt_no=0 WHERE attempt_no=2",
		"UPDATE notification.quarantine SET reason=' '",
		"UPDATE notification.quarantine SET evidence='[]'",
		"UPDATE notification.quarantine SET resolved_at=now()",
	} {
		reject(t, owner, "23514", q)
	}
	reject(t, owner, "23514", audit+`(gen_random_uuid(),'operator','test',md5('email')::uuid,md5('initial')::uuid,md5('retry')::uuid,1)`)
	reject(t, owner, "23514", audit+`(gen_random_uuid(),'operator','test',md5('email')::uuid,md5('other-channel')::uuid,md5('replay')::uuid,1)`)
	sql(t, owner, audit+`(gen_random_uuid(),'operator','test',md5('email')::uuid,md5('retry')::uuid,md5('replay')::uuid,1)`)
	for _, set := range []string{"operator_id=' '", "additional_attempts=0", "old_event_id=new_event_id"} {
		reject(t, owner, "23514", "UPDATE notification.replay_audit SET "+set)
	}
	reject(t, owner, "23505", audit+`(gen_random_uuid(),'operator','test',md5('email')::uuid,md5('retry')::uuid,md5('replay')::uuid,1)`)
	reject(t, owner, "23514", `UPDATE notification.outbox_events SET delivery_id=md5('push')::uuid WHERE event_id=md5('replay')::uuid`)
	reject(t, owner, "23503", `DELETE FROM notification.notifications WHERE id=md5('item')::uuid`)
	// Inbox-only content can expire while the idempotency record remains.
	sql(t, owner, `INSERT INTO notification.receipts VALUES ('another','one',md5('inbox-only')::uuid,1,decode(repeat('aa',32),'hex'));
        INSERT INTO notification.notifications VALUES (md5('inbox-only')::uuid,'u','another','t','s','b');
        DELETE FROM notification.notifications WHERE id=md5('inbox-only')::uuid`)
	check(t, app, `SELECT notification_id=md5('inbox-only')::uuid FROM notification.receipts WHERE source_service='another' AND idempotency_key='one'`)
}
