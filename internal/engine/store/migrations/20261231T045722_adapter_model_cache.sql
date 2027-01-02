-- LEG-1131: persistent stale-while-revalidate cache of launch-time models per
-- adapter and optional workspace scope, populated from live adapter probes and
-- observed native-session model lists. Needs no other table.
CREATE TABLE IF NOT EXISTS adapter_model_cache (
    adapter       TEXT NOT NULL,
    scope         TEXT NOT NULL DEFAULT '',
    default_model TEXT NOT NULL DEFAULT '',
    models_json   TEXT NOT NULL DEFAULT '[]',
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (adapter, scope)
);
