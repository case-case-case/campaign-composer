-- +goose Up
CREATE TABLE users (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  first_name text NOT NULL DEFAULT '',
  last_name text NOT NULL DEFAULT '',
  email text NOT NULL UNIQUE,
  phone text NOT NULL UNIQUE,
  city text NOT NULL,
  signed_up_at timestamptz NOT NULL
);
CREATE TABLE consents (
  user_id bigint NOT NULL REFERENCES users,
  channel text NOT NULL CHECK (channel IN ('sms','email')),
  granted boolean NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, channel)
);
CREATE TABLE events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users,
  type text NOT NULL CHECK (type IN ('cart_add','purchase')),
  product_name text NOT NULL,
  amount_try numeric(12,2) NOT NULL,
  occurred_at timestamptz NOT NULL
);
CREATE INDEX events_lookup ON events (user_id, type, occurred_at);
CREATE TABLE campaigns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  brief text NOT NULL,
  rule jsonb,
  unsupported jsonb NOT NULL DEFAULT '[]',
  channels text[] NOT NULL DEFAULT '{sms,email}',
  sms_body text NOT NULL DEFAULT '',
  email_subject text NOT NULL DEFAULT '',
  email_body text NOT NULL DEFAULT '',
  revision int NOT NULL DEFAULT 1,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved')),
  created_at timestamptz NOT NULL DEFAULT now(),
  approved_at timestamptz
);
CREATE TABLE messages (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  campaign_id uuid NOT NULL REFERENCES campaigns,
  user_id bigint NOT NULL REFERENCES users,
  channel text NOT NULL CHECK (channel IN ('sms','email')),
  recipient text NOT NULL,
  subject text NOT NULL DEFAULT '',
  body text NOT NULL,
  state text NOT NULL DEFAULT 'pending'
    CHECK (state IN ('pending','sending','sent','failed','skipped','unknown')),
  attempts int NOT NULL DEFAULT 0,
  rejections int NOT NULL DEFAULT 0 CHECK (rejections <= attempts),
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  lease_token uuid,
  lease_until timestamptz,
  provider_message_id text,
  last_error text,
  sent_at timestamptz,
  UNIQUE (campaign_id, user_id, channel)
);
CREATE INDEX messages_due ON messages (channel, next_attempt_at) WHERE state = 'pending';
CREATE INDEX messages_leased ON messages (channel, lease_until) WHERE state = 'sending';
CREATE INDEX messages_totals ON messages (campaign_id, channel, state);
CREATE TABLE send_slots (
  channel text PRIMARY KEY,
  next_slot_at timestamptz NOT NULL DEFAULT now(),
  paused_until timestamptz NOT NULL DEFAULT now(),
  pause_reason text CHECK (pause_reason IN ('throttled','unreachable'))
);
INSERT INTO send_slots (channel) VALUES ('sms'), ('email');
