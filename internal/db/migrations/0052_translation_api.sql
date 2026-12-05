-- Expand lookup_modes to allow external translation APIs (#278), and store
-- each reader's encrypted credentials per translation provider.
ALTER TABLE lookup_modes DROP CONSTRAINT lookup_modes_mode_check;
ALTER TABLE lookup_modes ADD CONSTRAINT lookup_modes_mode_check
    CHECK (mode IN ('dict', 'api', 'ai'));

CREATE TABLE translation_api_configs (
    user_id      bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider     text        NOT NULL CHECK (provider IN ('deepl', 'google', 'microsoft', 'youdao')),
    api_key      bytea,
    key_last4    text        NOT NULL DEFAULT '',
    api_secret   bytea,
    secret_last4 text        NOT NULL DEFAULT '',
    deepl_tier   text        NOT NULL DEFAULT 'free' CHECK (deepl_tier IN ('free', 'pro')),
    region       text        NOT NULL DEFAULT '',
    active       boolean     NOT NULL DEFAULT false,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, provider)
);
CREATE UNIQUE INDEX translation_api_configs_active ON translation_api_configs (user_id) WHERE active;
