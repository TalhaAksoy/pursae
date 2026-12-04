-- Provider notifications are recorded when their handling starts and marked done when it finished. A
-- notification whose handling never finished (the process stopped half way) can be claimed again by the
-- provider's retry after a few minutes instead of being acknowledged as a duplicate forever.
ALTER TABLE goo_gateway_events ADD COLUMN IF NOT EXISTS done boolean NOT NULL DEFAULT true;
