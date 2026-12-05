-- OpenAI Responses API format (#304, ADR 0020): third native protocol adapter
-- alongside OpenAI Chat Completions ('openai') and Anthropic Messages ('anthropic').
ALTER TABLE site_models DROP CONSTRAINT site_models_format_check;
ALTER TABLE site_models ADD CONSTRAINT site_models_format_check
    CHECK (format IN ('openai', 'openai_responses', 'anthropic'));
