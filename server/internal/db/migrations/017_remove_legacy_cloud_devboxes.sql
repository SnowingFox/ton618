-- 017_remove_legacy_cloud_devboxes.sql:
-- Cloud machines replace the old managed Docker "Cloud Devbox" targets
-- (GALAXIA_MANAGED_DEVBOX=true / galaxia-devbox-*). Reassign any historical
-- threads or projects referencing them to the workspace fallback target
-- (preferring local-target) and remove the legacy rows. User-connected SSH
-- and Docker devboxes are untouched.

DO $$
DECLARE
    rec RECORD;
    fallback_id TEXT;
BEGIN
    FOR rec IN
        SELECT id, workspace_id, is_default
        FROM execution_targets
        WHERE COALESCE(env->>'GALAXIA_MANAGED_DEVBOX', '') = 'true'
           OR COALESCE(docker_config->>'containerName', '') LIKE 'galaxia-devbox-%'
    LOOP
        SELECT id INTO fallback_id
        FROM execution_targets
        WHERE workspace_id = rec.workspace_id
          AND id <> rec.id
          AND COALESCE(env->>'GALAXIA_MANAGED_DEVBOX', '') <> 'true'
          AND COALESCE(docker_config->>'containerName', '') NOT LIKE 'galaxia-devbox-%'
        ORDER BY (id = 'local-target') DESC, is_default DESC, created_at ASC
        LIMIT 1;

        IF fallback_id IS NOT NULL THEN
            UPDATE threads SET target_id = fallback_id, updated_at = NOW() WHERE target_id = rec.id;
            UPDATE projects SET target_id = fallback_id, updated_at = NOW() WHERE target_id = rec.id;
            IF rec.is_default THEN
                UPDATE execution_targets SET is_default = TRUE, updated_at = NOW() WHERE id = fallback_id;
            END IF;
            DELETE FROM subscription_quotas WHERE target_id = rec.id;
            DELETE FROM execution_targets WHERE id = rec.id;
        END IF;
    END LOOP;
END $$;
