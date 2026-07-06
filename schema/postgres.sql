-- NetSentry PostgreSQL schema (M0 草稿)
-- 用途：配置、规则、用户、租户、审计——强一致场景
--
-- 流量数据全部走 ClickHouse，本库只放低频写入、强事务性的数据。

CREATE SCHEMA IF NOT EXISTS netsentry;
SET search_path TO netsentry, public;

-- ─── 租户 ────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS tenants (
    id           BIGSERIAL PRIMARY KEY,
    code         TEXT NOT NULL UNIQUE,        -- 短码，用于 URL / API
    name         TEXT NOT NULL,
    description  TEXT,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    quota_probes INT NOT NULL DEFAULT 10,
    quota_rules  INT NOT NULL DEFAULT 1000,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ─── 用户 ────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,
    tenant_id     BIGINT NOT NULL REFERENCES tenants(id),
    username      TEXT NOT NULL,
    password_hash TEXT NOT NULL,             -- bcrypt
    email         TEXT,
    full_name     TEXT,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    mfa_secret    TEXT,
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, username)
);

-- ─── 角色与权限（casbin RBAC）────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS roles (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT NOT NULL REFERENCES tenants(id),
    name        TEXT NOT NULL,
    description TEXT,
    UNIQUE (tenant_id, name)
);

CREATE TABLE IF NOT EXISTS user_roles (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id BIGINT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);

CREATE TABLE IF NOT EXISTS casbin_rule (
    id     BIGSERIAL PRIMARY KEY,
    ptype  VARCHAR(100) NOT NULL,
    v0     VARCHAR(100) NOT NULL DEFAULT '',
    v1     VARCHAR(100) NOT NULL DEFAULT '',
    v2     VARCHAR(100) NOT NULL DEFAULT '',
    v3     VARCHAR(100) NOT NULL DEFAULT '',
    v4     VARCHAR(100) NOT NULL DEFAULT '',
    v5     VARCHAR(100) NOT NULL DEFAULT ''
);

-- ─── 探针 ────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS probes (
    id              BIGSERIAL PRIMARY KEY,
    tenant_id       BIGINT NOT NULL REFERENCES tenants(id),
    probe_code      TEXT NOT NULL UNIQUE,       -- 唯一标识 (manager 分发)
    name            TEXT NOT NULL,
    description     TEXT,
    iface           TEXT,                       -- 抓包网卡
    bpf_filter      TEXT,
    enrollment_token TEXT,                      -- 探针接入令牌
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    last_seen_at    TIMESTAMPTZ,
    version         TEXT,
    capabilities    JSONB,                      -- 探针特性（AF_XDP / eBPF / Hyperscan 等）
    labels          JSONB,                      -- 用户自定义标签
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_probes_tenant ON probes (tenant_id);

-- ─── 告警规则 ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS alert_rules (
    id                 BIGSERIAL PRIMARY KEY,
    tenant_id          BIGINT NOT NULL REFERENCES tenants(id),
    name               TEXT NOT NULL,
    rule_type          TEXT NOT NULL,           -- dst_ip / dns / http / ja3 / 等
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    condition_field    TEXT NOT NULL,
    condition_operator TEXT NOT NULL,           -- equals / contains / regex
    condition_value    TEXT NOT NULL,
    alert_level        TEXT NOT NULL,           -- info / warning / error / critical
    description        TEXT,
    target_probes      BIGINT[] DEFAULT '{}',   -- 空表示全部
    created_by         BIGINT REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_alert_rules_tenant ON alert_rules (tenant_id, enabled);

-- ─── 告警状态（与 ClickHouse alert_logs 配套，存可变状态）────────────────────
CREATE TABLE IF NOT EXISTS alert_states (
    id                  BIGSERIAL PRIMARY KEY,
    tenant_id           BIGINT NOT NULL REFERENCES tenants(id),
    rule_id             BIGINT NOT NULL REFERENCES alert_rules(id),
    fingerprint         TEXT NOT NULL,          -- 用于去重：通常 hash(src_ip + dst_ip + rule_id)
    first_seen_at       TIMESTAMPTZ NOT NULL,
    last_seen_at        TIMESTAMPTZ NOT NULL,
    trigger_count       BIGINT NOT NULL DEFAULT 1,
    status              TEXT NOT NULL DEFAULT 'open',  -- open / ack / resolved / muted
    acknowledged_by     BIGINT REFERENCES users(id),
    acknowledged_at     TIMESTAMPTZ,
    note                TEXT,
    UNIQUE (tenant_id, rule_id, fingerprint)
);

-- ─── 操作审计 ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS audit_logs (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT REFERENCES tenants(id),
    user_id     BIGINT REFERENCES users(id),
    action      TEXT NOT NULL,                  -- user.login / rule.create / probe.delete / 等
    target_type TEXT,
    target_id   TEXT,
    payload     JSONB,
    ip          INET,
    user_agent  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_tenant_time ON audit_logs (tenant_id, created_at DESC);

-- ─── ML 模型仓库 ─────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS ml_models (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT NOT NULL,                  -- app_classify / anomaly_detect / 等
    version     TEXT NOT NULL,
    onnx_path   TEXT NOT NULL,                  -- 对象存储 URL
    metadata    JSONB,                          -- 训练数据集、超参数、评估指标
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (name, version)
);

CREATE TABLE IF NOT EXISTS ml_deployments (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT REFERENCES tenants(id),
    probe_id    BIGINT REFERENCES probes(id),   -- NULL 表示租户全量
    model_id    BIGINT NOT NULL REFERENCES ml_models(id),
    deployed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deployed_by BIGINT REFERENCES users(id)
);

-- ─── 初始默认租户（开发态）────────────────────────────────────────────────────
INSERT INTO tenants (code, name) VALUES ('default', 'Default Tenant')
ON CONFLICT (code) DO NOTHING;
