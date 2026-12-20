package main

import (
	"context"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
)

type secretCounts struct {
	providers      int
	mcps           int
	connectors     int
	cloudServices  int
	cloudSandboxes int
}

// sealStartupSecrets seals plaintext provider, MCP, Lark connector, and Cloud secrets at boot
// (older rows, or rows an older binary wrote after a rollback).
func sealStartupSecrets(ctx context.Context, store *db.DB, logger *log.Logger) {
	if np, nm, err := store.SealSecretsAtRest(ctx); err != nil {
		logger.Printf("warning: sealing stored provider/MCP secrets: %v", err)
	} else if np+nm > 0 {
		logger.Printf("sealed stored secrets at rest: %d provider config(s), %d MCP server(s)", np, nm)
	}
	if nc, err := store.SealConnectorSecrets(ctx); err != nil {
		logger.Printf("warning: sealing stored connector secrets: %v", err)
	} else if nc > 0 {
		logger.Printf("sealed stored secrets at rest: %d Lark connector(s)", nc)
	}
	if ncs, nsbx, err := store.SealCloudSecrets(ctx); err != nil {
		logger.Printf("warning: sealing stored cloud secrets: %v", err)
	} else if ncs+nsbx > 0 {
		logger.Printf("sealed stored secrets at rest: %d cloud service(s), %d cloud sandbox(es)", ncs, nsbx)
	}
}

func runSecretsStore(ctx context.Context, cmd string, store *db.DB) (secretCounts, error) {
	var out secretCounts
	var err error
	if cmd == "seal-secrets" {
		out.providers, out.mcps, err = store.SealSecretsAtRest(ctx)
		if err == nil {
			out.connectors, err = store.SealConnectorSecrets(ctx)
		}
		if err == nil {
			out.cloudServices, out.cloudSandboxes, err = store.SealCloudSecrets(ctx)
		}
		return out, err
	}
	out.providers, out.mcps, err = store.UnsealSecretsAtRest(ctx)
	if err == nil {
		out.connectors, err = store.UnsealConnectorSecrets(ctx)
	}
	if err == nil {
		out.cloudServices, out.cloudSandboxes, err = store.UnsealCloudSecrets(ctx)
	}
	return out, err
}

// runSecretsCommand runs `ton618-server seal-secrets` or `unseal-secrets` (TON-108, TON-304)
// against DATABASE_URL with the server's secret key, without starting the server. seal-secrets
// applies pending migrations and seals plaintext provider/MCP/connector/cloud secrets;
// unseal-secrets writes sealed values back as plaintext before a rollback to an older binary.
// Both are idempotent.
func runSecretsCommand(cmd string, cfg config.Config, logger *log.Logger) int {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key, err := grants.LoadOrCreateSecretKey(cfg.SecretKey, cfg.SecretKeyFile)
	if err != nil {
		logger.Printf("%s: secret key: %v", cmd, err)
		return 1
	}
	box, err := grants.NewSecretBox(key)
	if err != nil {
		logger.Printf("%s: %v", cmd, err)
		return 1
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Printf("%s: %v", cmd, err)
		return 1
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		logger.Printf("%s: migrate: %v", cmd, err)
		return 1
	}
	store.SetSecretSealer(box)
	counts, err := runSecretsStore(ctx, cmd, store)
	if err != nil {
		logger.Printf("%s: %v (%d provider config(s), %d MCP server(s), %d Lark connector(s), %d cloud service(s), %d cloud sandbox(es) done before the error)",
			cmd, err, counts.providers, counts.mcps, counts.connectors, counts.cloudServices, counts.cloudSandboxes)
		return 1
	}
	logger.Printf("%s: %d provider config(s), %d MCP server(s), %d Lark connector(s), %d cloud service(s), %d cloud sandbox(es)",
		cmd, counts.providers, counts.mcps, counts.connectors, counts.cloudServices, counts.cloudSandboxes)
	return 0
}
