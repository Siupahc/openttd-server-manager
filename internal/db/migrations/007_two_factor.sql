-- Two-factor authentication with an authenticator app (TOTP, RFC 6238). The
-- secrets are base32 and readable, as verifying a code needs them; empty means
-- none. totp_pending_secret is an enrolment not confirmed with a code yet, and
-- totp_last_step the time step of the last accepted code: each works once.
ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_pending_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- Unused recovery codes, by digest. A code is deleted when it is used.
CREATE TABLE recovery_codes (
    user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    PRIMARY KEY (user_id, code_hash)
) WITHOUT ROWID;
