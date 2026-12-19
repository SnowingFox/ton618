-- TON-108: provider API keys and headers, and MCP env and headers, are sealed at rest.
-- secrets_enc holds a grants.SecretBox value (AES-256-GCM, AAD = "<table>:<id>") of the row's
-- secrets as JSON. The server moves plaintext rows into it at startup (db.SealSecretsAtRest);
-- the plaintext columns stay so an older binary still starts, and `galaxia-server
-- unseal-secrets` writes the values back before a rollback. Additive and idempotent.
ALTER TABLE provider_configs ADD COLUMN IF NOT EXISTS secrets_enc BYTEA;
ALTER TABLE mcp_servers ADD COLUMN IF NOT EXISTS secrets_enc BYTEA;
