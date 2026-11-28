UPDATE applications
SET callback_uris = ARRAY['http://localhost:3010/api/v1/auth/callback']
WHERE client_id = 'heard';
