-- Eight official provider presets and supports_thinking capability flag (#305, ADR 0020).
ALTER TABLE site_models DROP CONSTRAINT site_models_provider_check;
ALTER TABLE site_models ADD CONSTRAINT site_models_provider_check
    CHECK (provider IN ('', 'deepseek', 'openai', 'anthropic', 'gemini', 'glm', 'kimi', 'minimax', 'qwen'));

ALTER TABLE site_models ADD COLUMN supports_thinking boolean NOT NULL DEFAULT false;
UPDATE site_models SET supports_thinking = true
WHERE id IN (SELECT model_id FROM turn_models WHERE thinking);

ALTER TABLE own_models ADD COLUMN supports_thinking boolean NOT NULL DEFAULT false;
