-- Roll back newer migrations first. This migration deliberately does not use
-- CASCADE so an unexpected dependent table fails closed instead of being lost.
DROP TABLE IF EXISTS idempotency_keys;
DROP TABLE IF EXISTS outbox_events;
DROP TABLE IF EXISTS audit_events;
DROP TABLE IF EXISTS product_access_grants;
DROP TABLE IF EXISTS products;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS organization_memberships;
DROP TABLE IF EXISTS organizations;
DROP TABLE IF EXISTS one_time_tokens;
DROP TABLE IF EXISTS password_credentials;
DROP TABLE IF EXISTS users;
