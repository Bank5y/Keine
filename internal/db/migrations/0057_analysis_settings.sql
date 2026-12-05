-- Per-user personal analysis defaults (#308): web search defaults on, thinking defaults off.
CREATE TABLE analysis_settings (
    user_id    bigint      PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    web_search boolean     NOT NULL DEFAULT true,
    thinking   boolean     NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
