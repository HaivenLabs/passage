CREATE TABLE applications (
    client_id text PRIMARY KEY REFERENCES products(key),
    callback_uris text[] NOT NULL CHECK (cardinality(callback_uris) > 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO applications(client_id, callback_uris) VALUES
    ('heard', ARRAY['http://localhost:3010/api/v1/auth/passage/callback', 'http://localhost:8080/api/v1/auth/passage/callback']),
    ('qurl', ARRAY['http://localhost:3000/api/v1/auth/passage/callback']);

CREATE TABLE authorization_codes (
    code_hash bytea PRIMARY KEY,
    client_id text NOT NULL REFERENCES applications(client_id),
    redirect_uri text NOT NULL,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    code_challenge text NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX authorization_codes_expiry_idx ON authorization_codes(expires_at) WHERE used_at IS NULL;
