-- One hot recipient, 99% read. Sparse due work among completed jobs.
INSERT INTO notification.receipts
SELECT 'load', i::text, md5('item-'||i)::uuid, 1, decode(repeat('ab',32),'hex'),
       now() - i * interval '1 second'
FROM generate_series(1,100000) i;

INSERT INTO notification.notifications
SELECT notification_id, CASE WHEN idempotency_key::int <= 30000 THEN 'hot' ELSE idempotency_key END,
       source_service,'test','subject','body','{}',accepted_at,
       CASE WHEN idempotency_key::int % 100 <> 0 THEN now() END
FROM notification.receipts WHERE source_service='load';

INSERT INTO notification.outbox_events
    (event_id,notification_id,status,available_at,lease_token,lease_until,published_at,resolved_at)
SELECT md5('job-'||i)::uuid, md5('item-'||i)::uuid,
       CASE WHEN i<=200 THEN 'pending' WHEN i<=300 THEN 'claimed' ELSE 'published' END,
       now() + (101-i) * interval '1 second',
       CASE WHEN i BETWEEN 201 AND 300 THEN gen_random_uuid() END,
       CASE WHEN i BETWEEN 201 AND 300 THEN now() - interval '1 minute' END,
       CASE WHEN i>300 THEN now() - interval '1 minute' END,
       CASE WHEN i>400 THEN now() END
FROM generate_series(1,100000) i;

INSERT INTO notification.deliveries
    (id,notification_id,channel,current_event_id,provider_key,status,attempt_count,lease_token,lease_until)
SELECT gen_random_uuid(),md5('item-'||i)::uuid,'push',md5('job-'||i)::uuid,gen_random_uuid(),
       CASE WHEN i<=300 THEN 'pending' WHEN i<=400 THEN 'in_progress' ELSE 'accepted' END,
       CASE WHEN i<=300 THEN 0 ELSE 1 END,
       CASE WHEN i BETWEEN 301 AND 400 THEN gen_random_uuid() END,
       CASE WHEN i BETWEEN 301 AND 400 THEN now() - interval '1 minute' END
FROM generate_series(1,100000) i;

INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id,started_at)
SELECT id,1,current_event_id,now() - interval '2 minutes' FROM notification.deliveries WHERE status='in_progress';

ANALYZE notification.receipts;
ANALYZE notification.notifications;
ANALYZE notification.outbox_events;
ANALYZE notification.deliveries;
ANALYZE notification.delivery_attempts;
