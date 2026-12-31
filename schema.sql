CREATE TABLE IF NOT EXISTS goods_donations (
    id TEXT PRIMARY KEY,
    donor_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    need_id TEXT NOT NULL,
    drop_off_location_id TEXT NOT NULL,
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    scheduled_delivery_at TIMESTAMPTZ NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'verified', 'rejected', 'cancelled')),
    verification_notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS goods_donations_donor_created_idx
    ON goods_donations (donor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS goods_donations_org_created_idx
    ON goods_donations (organization_id, created_at DESC);
CREATE INDEX IF NOT EXISTS goods_donations_need_status_idx
    ON goods_donations (need_id, status);

CREATE TABLE IF NOT EXISTS money_donations (
    id TEXT PRIMARY KEY,
    donor_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    amount BIGINT NOT NULL CHECK (amount > 0),
    message TEXT NOT NULL DEFAULT '',
    external_id TEXT NOT NULL UNIQUE,
    invoice_url TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'expired')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS money_donations_donor_created_idx
    ON money_donations (donor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS money_donations_org_created_idx
    ON money_donations (organization_id, created_at DESC);
CREATE INDEX IF NOT EXISTS money_donations_expiration_idx
    ON money_donations (expires_at) WHERE status = 'pending';
