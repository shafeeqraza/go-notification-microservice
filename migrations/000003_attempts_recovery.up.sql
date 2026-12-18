CREATE TABLE notification.delivery_attempts (
    delivery_id uuid NOT NULL,
    attempt_no integer NOT NULL,
    event_id uuid NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    outcome text,
    provider_id text,
    error_code text,
    CONSTRAINT pk_attempts PRIMARY KEY (delivery_id, attempt_no),
    CONSTRAINT uq_attempts_event_delivery UNIQUE (event_id, delivery_id),
    CONSTRAINT fk_attempts_delivery FOREIGN KEY (delivery_id) REFERENCES notification.deliveries (id)
        DEFERRABLE INITIALLY IMMEDIATE,
    CONSTRAINT fk_attempts_event FOREIGN KEY (event_id) REFERENCES notification.outbox_events (event_id)
        DEFERRABLE INITIALLY IMMEDIATE,
    CONSTRAINT ck_attempts_number CHECK (attempt_no > 0),
    CONSTRAINT ck_attempts_outcome CHECK (outcome IN ('accepted','temporary_failure','rejected','uncertain')),
    CONSTRAINT ck_attempts_finished CHECK (
        (finished_at IS NULL) = (outcome IS NULL) AND (finished_at IS NULL OR finished_at >= started_at)
    )
);
CREATE UNIQUE INDEX uidx_attempts_active_delivery ON notification.delivery_attempts (delivery_id)
    WHERE finished_at IS NULL;

CREATE TABLE notification.quarantine (
    dedup_key text CONSTRAINT pk_quarantine PRIMARY KEY,
    event_id uuid,
    reason text NOT NULL,
    evidence jsonb NOT NULL,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    resolution text,
    CONSTRAINT fk_quarantine_event FOREIGN KEY (event_id) REFERENCES notification.outbox_events (event_id),
    CONSTRAINT ck_quarantine_reason CHECK (btrim(dedup_key) <> '' AND btrim(reason) <> ''),
    CONSTRAINT ck_quarantine_evidence CHECK (jsonb_typeof(evidence) = 'object'),
    CONSTRAINT ck_quarantine_resolution CHECK (
        (resolved_at IS NULL AND resolution IS NULL) OR
        (resolved_at IS NOT NULL AND resolved_at >= first_seen_at AND resolution IS NOT NULL AND btrim(resolution) <> '')
    )
);

CREATE TABLE notification.replay_audit (
    action_id uuid CONSTRAINT pk_replay PRIMARY KEY,
    operator_id text NOT NULL,
    reason text NOT NULL,
    delivery_id uuid NOT NULL,
    old_event_id uuid NOT NULL,
    new_event_id uuid NOT NULL,
    additional_attempts integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_replay_new_event UNIQUE (new_event_id),
    CONSTRAINT fk_replay_delivery FOREIGN KEY (delivery_id) REFERENCES notification.deliveries (id),
    CONSTRAINT fk_replay_old_event FOREIGN KEY (old_event_id) REFERENCES notification.outbox_events (event_id),
    CONSTRAINT fk_replay_new_event FOREIGN KEY (new_event_id) REFERENCES notification.outbox_events (event_id),
    CONSTRAINT ck_replay_operator CHECK (btrim(operator_id) <> '' AND btrim(reason) <> ''),
    CONSTRAINT ck_replay_attempts CHECK (additional_attempts > 0),
    CONSTRAINT ck_replay_events CHECK (old_event_id <> new_event_id)
);
