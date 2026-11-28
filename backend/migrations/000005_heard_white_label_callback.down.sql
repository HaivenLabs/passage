UPDATE applications
SET callback_uris = ARRAY[
    'http://localhost:3010/api/v1/auth/passage/callback',
    'http://localhost:8080/api/v1/auth/passage/callback'
]
WHERE client_id = 'heard';
