-- Separate from public, Auth, accounts and the event stream.
SET LOCAL lock_timeout = '5s';

CREATE SCHEMA ryft_waitlist;
REVOKE ALL ON SCHEMA ryft_waitlist FROM PUBLIC;
GRANT USAGE ON SCHEMA ryft_waitlist TO ryft_api;

CREATE TABLE ryft_waitlist.entries (
    address text COLLATE "C" PRIMARY KEY CHECK (address = lower(address) AND length(address) BETWEEN 3 AND 254),
    locale text NOT NULL CHECK (locale IN ('en','de')),
    purpose text NOT NULL DEFAULT 'iphone_beta_launch' CHECK (purpose = 'iphone_beta_launch'),
    notice text NOT NULL CHECK (notice = 'wl-2026-12-21'),
    requested_at timestamptz NOT NULL,
    confirm_hash bytea UNIQUE CHECK (octet_length(confirm_hash) = 32),
    remove_hash bytea NOT NULL UNIQUE CHECK (octet_length(remove_hash) = 32),
    confirmed_at timestamptz,
    claimed_at timestamptz,
    retry_at timestamptz,
    CHECK ((confirmed_at IS NULL) = (confirm_hash IS NOT NULL)),
    CHECK (confirmed_at IS NOT NULL OR (claimed_at IS NULL AND retry_at IS NULL))
);
CREATE INDEX waitlist_ready ON ryft_waitlist.entries (confirmed_at, address)
    WHERE confirmed_at IS NOT NULL AND claimed_at IS NULL;

-- Serializes mail reservations across revisions. Once launch starts a stale
-- collector can never re-enrol a recipient after their row has been erased.
CREATE TABLE ryft_waitlist.campaign (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    launched boolean NOT NULL DEFAULT false,
    window_start timestamptz,
    attempts integer NOT NULL DEFAULT 0
);
INSERT INTO ryft_waitlist.campaign DEFAULT VALUES;

REVOKE ALL ON ALL TABLES IN SCHEMA ryft_waitlist FROM PUBLIC;
GRANT SELECT, DELETE, INSERT (address, locale, notice, requested_at, confirm_hash, remove_hash),
    UPDATE (confirm_hash, confirmed_at, claimed_at, retry_at) ON ryft_waitlist.entries TO ryft_api;
GRANT SELECT, UPDATE (launched, window_start, attempts) ON ryft_waitlist.campaign TO ryft_api;

ALTER TABLE ryft_waitlist.entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE ryft_waitlist.campaign ENABLE ROW LEVEL SECURITY;
CREATE POLICY entries_api ON ryft_waitlist.entries TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY campaign_api ON ryft_waitlist.campaign TO ryft_api USING (true) WITH CHECK (true);
