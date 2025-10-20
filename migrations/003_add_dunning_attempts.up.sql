-- Dunning attempts table for tracking payment retries
CREATE TABLE dunning_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
    customer_id UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    attempt_num INTEGER NOT NULL,
    status VARCHAR(20) NOT NULL CHECK (status IN ('pending', 'processing', 'succeeded', 'failed', 'cancelled')),
    failure_reason VARCHAR(255),
    next_attempt TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(invoice_id, attempt_num)
);

-- Indexes
CREATE INDEX idx_dunning_attempts_invoice ON dunning_attempts(invoice_id);
CREATE INDEX idx_dunning_attempts_customer ON dunning_attempts(customer_id);
CREATE INDEX idx_dunning_attempts_next ON dunning_attempts(next_attempt) WHERE next_attempt IS NOT NULL;

-- Updated_at trigger
CREATE TRIGGER update_dunning_attempts_updated_at BEFORE UPDATE ON dunning_attempts
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();