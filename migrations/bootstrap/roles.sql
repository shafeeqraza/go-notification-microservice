-- Run through psql as a database administrator. Credentials are for new roles only.
\set ON_ERROR_STOP on
\getenv migrator_password MIGRATION_PASSWORD
\getenv runtime_password DB_PASSWORD
BEGIN;
SELECT NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'notification_migrator') AS create_migrator,
       NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'notification_runtime') AS create_runtime
\gset
\if :create_migrator
CREATE ROLE notification_migrator LOGIN PASSWORD :'migrator_password';
\endif
\if :create_runtime
CREATE ROLE notification_runtime LOGIN PASSWORD :'runtime_password';
\endif

CREATE SCHEMA IF NOT EXISTS notification AUTHORIZATION notification_migrator;
DO $$
BEGIN
    IF (SELECT nspowner FROM pg_namespace WHERE nspname = 'notification')
        <> 'notification_migrator'::regrole THEN
        RAISE EXCEPTION 'Unexpected owner of notification schema';
    END IF;
    IF EXISTS (
        SELECT FROM pg_roles
        WHERE rolname IN ('notification_runtime', 'notification_migrator')
          AND (NOT rolcanlogin OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
    ) OR pg_has_role('notification_runtime', 'notification_migrator', 'MEMBER') THEN
        RAISE EXCEPTION 'Unsafe notification role privileges';
    END IF;
END $$;
REVOKE ALL ON SCHEMA notification FROM PUBLIC, notification_runtime;
GRANT USAGE ON SCHEMA notification TO notification_runtime;
DO $$
BEGIN
    IF has_schema_privilege('notification_runtime', 'notification', 'CREATE') OR EXISTS (
        SELECT FROM pg_namespace WHERE nspname = 'gateway' AND
            (has_schema_privilege('notification_runtime', oid, 'USAGE,CREATE')
             OR has_schema_privilege('notification_migrator', oid, 'USAGE,CREATE'))
    ) THEN
        RAISE EXCEPTION 'Check inherited privileges on notification and gateway before bootstrapping';
    END IF;
END $$;
COMMIT;
