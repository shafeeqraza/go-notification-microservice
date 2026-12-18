CREATE TABLE notification.receipts (
    source_service text NOT NULL,
    idempotency_key text NOT NULL,
    notification_id uuid NOT NULL,
    fingerprint_version smallint NOT NULL,
    fingerprint bytea NOT NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_receipts PRIMARY KEY (source_service, idempotency_key),
    CONSTRAINT uq_receipts_notification UNIQUE (notification_id),
    CONSTRAINT uq_receipts_sender_notification UNIQUE (source_service, notification_id),
    CONSTRAINT ck_receipts_identity CHECK (btrim(source_service) <> '' AND btrim(idempotency_key) <> ''),
    CONSTRAINT ck_receipts_fingerprint CHECK (fingerprint_version > 0 AND octet_length(fingerprint) = 32)
);

CREATE TABLE notification.notifications (
    id uuid CONSTRAINT pk_notifications PRIMARY KEY,
    recipient_id text NOT NULL,
    source_service text NOT NULL,
    type text NOT NULL,
    subject text NOT NULL,
    body text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    read_at timestamptz,
    CONSTRAINT fk_notifications_receipt FOREIGN KEY (source_service, id)
        REFERENCES notification.receipts (source_service, notification_id),
    CONSTRAINT ck_notifications_content CHECK (
        btrim(recipient_id) <> '' AND btrim(source_service) <> '' AND btrim(type) <> ''
        AND btrim(subject) <> '' AND btrim(body) <> ''
    ),
    CONSTRAINT ck_notifications_metadata CHECK (jsonb_typeof(metadata) = 'object'),
    CONSTRAINT ck_notifications_read CHECK (read_at >= created_at)
);
