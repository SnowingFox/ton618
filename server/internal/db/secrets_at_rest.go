package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
)

// Provider configs and MCP servers keep their secrets sealed at rest (TON-108): with a
// sealer configured, a provider's api_key and headers and an MCP server's env and headers are
// sealed together into one secrets_enc value (AAD = "<table>:<row id>"), and the plaintext
// columns hold empty values. Without a sealer (or for rows written by an older binary) the
// plaintext columns are used as before. On read, each field takes the sealed value when the
// sealed blob has it and the plaintext column otherwise, so a newer row in either form opens.

// ErrSecretsUnavailable is returned when a row's sealed secrets can't be opened (no sealer
// configured, or the key changed). Callers should treat the row's secrets as missing.
var ErrSecretsUnavailable = errors.New("stored secrets can't be opened with this server's secret key")

// providerSecrets is the sealed payload of a provider config.
type providerSecrets struct {
	APIKey  string            `json:"apiKey,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// mcpSecrets is the sealed payload of an MCP server.
type mcpSecrets struct {
	Env     map[string]string `json:"env,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func providerSecretAAD(id string) []byte { return []byte("provider_config:" + id) }
func mcpSecretAAD(id string) []byte      { return []byte("mcp_server:" + id) }

// sealJSON seals v for aad, or returns nil when there is no sealer or nothing to seal.
func (d *DB) sealJSON(v any, empty bool, aad []byte) ([]byte, error) {
	s := d.secretSealer()
	if s == nil || empty {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal secrets: %w", err)
	}
	return s.Seal(raw, aad)
}

// openJSON opens a sealed value into v. An empty value leaves v untouched.
func (d *DB) openJSON(sealed []byte, aad []byte, v any) error {
	if len(sealed) == 0 {
		return nil
	}
	s := d.secretSealer()
	if s == nil {
		return ErrSecretsUnavailable
	}
	raw, err := s.Open(sealed, aad)
	if err != nil {
		return ErrSecretsUnavailable
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return ErrSecretsUnavailable
	}
	return nil
}

func logSecretOpenFailure(kind, id string, err error) {
	log.Printf("db: %s %s: %v (its secrets are treated as missing)", kind, id, err)
}

// SealSecretsAtRest seals the plaintext secrets of provider configs and MCP servers written
// before sealing was on (or by an older binary after a rollback). Rows are only rewritten
// when they hold plaintext; running it again is a no-op. Each row is updated in its own
// statement guarded by its plaintext, so a concurrent edit is never overwritten.
func (d *DB) SealSecretsAtRest(ctx context.Context) (providers, mcps int, err error) {
	if d.secretSealer() == nil {
		return 0, 0, nil
	}
	providers, err = d.sealProviderSecrets(ctx)
	if err != nil {
		return providers, 0, err
	}
	mcps, err = d.sealMCPSecrets(ctx)
	return providers, mcps, err
}

func (d *DB) sealProviderSecrets(ctx context.Context) (int, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, api_key, headers, secrets_enc FROM provider_configs
		WHERE api_key <> '' OR headers <> '{}'::jsonb
	`)
	if err != nil {
		return 0, fmt.Errorf("list plaintext provider secrets: %w", err)
	}
	type row struct {
		id, apiKey string
		rawHeaders []byte
		enc        []byte
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.apiKey, &r.rawHeaders, &r.enc); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan provider secrets: %w", err)
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		var sec providerSecrets
		if err := d.openJSON(r.enc, providerSecretAAD(r.id), &sec); err != nil {
			logSecretOpenFailure("provider config", r.id, err)
			continue // keep the plaintext rather than lose it
		}
		if r.apiKey != "" {
			sec.APIKey = r.apiKey
		}
		hdrs := decodeStringMap(r.rawHeaders)
		if len(hdrs) > 0 {
			sec.Headers = hdrs
		}
		enc, err := d.sealJSON(sec, sec.APIKey == "" && len(sec.Headers) == 0, providerSecretAAD(r.id))
		if err != nil {
			return n, fmt.Errorf("seal provider %s: %w", r.id, err)
		}
		ct, err := d.pool.Exec(ctx, `
			UPDATE provider_configs SET secrets_enc = $2, api_key = '', headers = '{}'::jsonb,
				api_key_hint = CASE WHEN $3 = '' THEN api_key_hint ELSE $5 END
			WHERE id = $1 AND api_key = $3 AND headers = $4::jsonb
		`, r.id, enc, r.apiKey, string(r.rawHeaders), computeAPIKeyHint(sec.APIKey))
		if err != nil {
			return n, fmt.Errorf("seal provider %s: %w", r.id, err)
		}
		n += int(ct.RowsAffected())
	}
	return n, nil
}

func (d *DB) sealMCPSecrets(ctx context.Context) (int, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, env, headers, secrets_enc FROM mcp_servers
		WHERE env <> '{}'::jsonb OR headers <> '{}'::jsonb
	`)
	if err != nil {
		return 0, fmt.Errorf("list plaintext mcp secrets: %w", err)
	}
	type row struct {
		id                 string
		rawEnv, rawHeaders []byte
		enc                []byte
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.rawEnv, &r.rawHeaders, &r.enc); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan mcp secrets: %w", err)
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		var sec mcpSecrets
		if err := d.openJSON(r.enc, mcpSecretAAD(r.id), &sec); err != nil {
			logSecretOpenFailure("mcp server", r.id, err)
			continue
		}
		if env := decodeStringMap(r.rawEnv); len(env) > 0 {
			sec.Env = env
		}
		if hdrs := decodeStringMap(r.rawHeaders); len(hdrs) > 0 {
			sec.Headers = hdrs
		}
		enc, err := d.sealJSON(sec, len(sec.Env) == 0 && len(sec.Headers) == 0, mcpSecretAAD(r.id))
		if err != nil {
			return n, fmt.Errorf("seal mcp server %s: %w", r.id, err)
		}
		ct, err := d.pool.Exec(ctx, `
			UPDATE mcp_servers SET secrets_enc = $2, env = '{}'::jsonb, headers = '{}'::jsonb
			WHERE id = $1 AND env = $3::jsonb AND headers = $4::jsonb
		`, r.id, enc, string(r.rawEnv), string(r.rawHeaders))
		if err != nil {
			return n, fmt.Errorf("seal mcp server %s: %w", r.id, err)
		}
		n += int(ct.RowsAffected())
	}
	return n, nil
}

// UnsealSecretsAtRest writes every sealed provider and MCP secret back to the plaintext
// columns and clears secrets_enc. It is the escape hatch before rolling back to a binary
// that predates sealing (galaxia-server unseal-secrets); the running server re-seals them on
// its next start.
func (d *DB) UnsealSecretsAtRest(ctx context.Context) (providers, mcps int, err error) {
	provs, err := d.pool.Query(ctx, `SELECT id, api_key, headers, secrets_enc FROM provider_configs WHERE secrets_enc IS NOT NULL`)
	if err != nil {
		return 0, 0, fmt.Errorf("list sealed providers: %w", err)
	}
	type prow struct {
		id, apiKey string
		rawHeaders []byte
		enc        []byte
	}
	var pp []prow
	for provs.Next() {
		var r prow
		if err := provs.Scan(&r.id, &r.apiKey, &r.rawHeaders, &r.enc); err != nil {
			provs.Close()
			return 0, 0, err
		}
		pp = append(pp, r)
	}
	provs.Close()
	for _, r := range pp {
		var sec providerSecrets
		if err := d.openJSON(r.enc, providerSecretAAD(r.id), &sec); err != nil {
			return providers, 0, fmt.Errorf("open provider %s: %w", r.id, err)
		}
		key, hdrs := sec.APIKey, sec.Headers
		if r.apiKey != "" {
			key = r.apiKey
		}
		if h := decodeStringMap(r.rawHeaders); len(h) > 0 {
			hdrs = h
		}
		if hdrs == nil {
			hdrs = map[string]string{}
		}
		hj, _ := json.Marshal(hdrs)
		if _, err := d.pool.Exec(ctx, `
			UPDATE provider_configs SET api_key = $2, api_key_hint = CASE WHEN $2 = '' THEN api_key_hint ELSE $4 END,
				headers = $3, secrets_enc = NULL WHERE id = $1
		`, r.id, key, hj, computeAPIKeyHint(key)); err != nil {
			return providers, 0, fmt.Errorf("unseal provider %s: %w", r.id, err)
		}
		providers++
	}

	ms, err := d.pool.Query(ctx, `SELECT id, env, headers, secrets_enc FROM mcp_servers WHERE secrets_enc IS NOT NULL`)
	if err != nil {
		return providers, 0, fmt.Errorf("list sealed mcp servers: %w", err)
	}
	type mrow struct {
		id                 string
		rawEnv, rawHeaders []byte
		enc                []byte
	}
	var mm []mrow
	for ms.Next() {
		var r mrow
		if err := ms.Scan(&r.id, &r.rawEnv, &r.rawHeaders, &r.enc); err != nil {
			ms.Close()
			return providers, 0, err
		}
		mm = append(mm, r)
	}
	ms.Close()
	for _, r := range mm {
		var sec mcpSecrets
		if err := d.openJSON(r.enc, mcpSecretAAD(r.id), &sec); err != nil {
			return providers, mcps, fmt.Errorf("open mcp server %s: %w", r.id, err)
		}
		env, hdrs := sec.Env, sec.Headers
		if e := decodeStringMap(r.rawEnv); len(e) > 0 {
			env = e
		}
		if h := decodeStringMap(r.rawHeaders); len(h) > 0 {
			hdrs = h
		}
		if env == nil {
			env = map[string]string{}
		}
		if hdrs == nil {
			hdrs = map[string]string{}
		}
		ej, _ := json.Marshal(env)
		hj, _ := json.Marshal(hdrs)
		if _, err := d.pool.Exec(ctx, `UPDATE mcp_servers SET env = $2, headers = $3, secrets_enc = NULL WHERE id = $1`, r.id, ej, hj); err != nil {
			return providers, mcps, fmt.Errorf("unseal mcp server %s: %w", r.id, err)
		}
		mcps++
	}
	return providers, mcps, nil
}

func decodeStringMap(raw []byte) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	m := map[string]string{}
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}
