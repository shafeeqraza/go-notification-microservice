CREATE TABLE notification.deliveries (
    id uuid CONSTRAINT pk_deliveries PRIMARY KEY,
    notification_id uuid NOT NULL,
    channel text NOT NULL,
    email_ciphertext bytea,
    status text NOT NULL DEFAULT 'pending',
    current_event_id uuid NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz,
    lease_token uuid,
    lease_until timestamptz,
    provider_key uuid NOT NULL,
    provider_id text,
    last_error_code text,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fk_deliveries_notification FOREIGN KEY (notification_id) REFERENCES notification.notifications (id),
    CONSTRAINT uq_deliveries_channel UNIQUE (notification_id, channel),
    CONSTRAINT uq_deliveries_notification_id UNIQUE (notification_id, id),
    CONSTRAINT uq_deliveries_provider_key UNIQUE (provider_key),
    CONSTRAINT ck_deliveries_destination CHECK (
        (channel = 'email' AND email_ciphertext IS NOT NULL AND octet_length(email_ciphertext) > 0)
        OR (channel = 'push' AND email_ciphertext IS NULL)
    ),
    CONSTRAINT ck_deliveries_status CHECK (
        status IN ('pending','in_progress','retry_wait','accepted','rejected','exhausted','held')
    ),
    CONSTRAINT ck_deliveries_count CHECK (attempt_count >= 0),
    CONSTRAINT ck_deliveries_retry CHECK ((status = 'retry_wait') = (next_attempt_at IS NOT NULL)),
    CONSTRAINT ck_deliveries_lease CHECK (
        (status = 'in_progress') = (lease_token IS NOT NULL)
        AND (lease_token IS NULL) = (lease_until IS NULL)
    )
);

CREATE TABLE notification.outbox_events (
    event_id uuid CONSTRAINT pk_outbox PRIMARY KEY,
    notification_id uuid NOT NULL,
    delivery_id uuid,
    origin_attempt_no integer,
    version smallint NOT NULL DEFAULT 1,
    status text NOT NULL DEFAULT 'pending',
    available_at timestamptz NOT NULL DEFAULT now(),
    attempt_count integer NOT NULL DEFAULT 0,
    lease_token uuid,
    lease_until timestamptz,
    last_error_code text,
    published_at timestamptz,
    resolved_at timestamptz,
    CONSTRAINT fk_outbox_notification FOREIGN KEY (notification_id) REFERENCES notification.notifications (id),
    CONSTRAINT uq_outbox_notification_event UNIQUE (notification_id, event_id),
    CONSTRAINT uq_outbox_origin UNIQUE (delivery_id, origin_attempt_no),
    CONSTRAINT ck_outbox_origin CHECK (origin_attempt_no IS NULL OR (delivery_id IS NOT NULL AND origin_attempt_no > 0)),
    CONSTRAINT ck_outbox_version CHECK (version > 0),
    CONSTRAINT ck_outbox_count CHECK (attempt_count >= 0),
    CONSTRAINT ck_outbox_status CHECK (status IN ('pending','claimed','published')),
    CONSTRAINT ck_outbox_published CHECK (status <> 'published' OR published_at IS NOT NULL),
    CONSTRAINT ck_outbox_lease CHECK (
        (status = 'claimed') = (lease_token IS NOT NULL)
        AND (lease_token IS NULL) = (lease_until IS NULL)
    )
);

CREATE UNIQUE INDEX uidx_outbox_initial_event ON notification.outbox_events (notification_id)
    WHERE delivery_id IS NULL;
