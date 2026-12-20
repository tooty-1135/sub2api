-- 管理员开关：为 true 时，该 API Key 的 GET /v1/usage 会在 rate_limits 中附带上游订阅额度（5h/7d）汇总。
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS show_upstream_quota boolean NOT NULL DEFAULT false;
