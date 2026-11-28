CREATE TABLE identity_provider_connections (
    application_client_id text NOT NULL REFERENCES applications(client_id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider IN ('google')),
    provider_client_id text NOT NULL,
    encrypted_client_secret bytea NOT NULL,
    redirect_uri text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (application_client_id, provider)
);
