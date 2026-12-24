package db

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var issuePrefixRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,7}$`)

const projectSelectCols = `id, workspace_id, COALESCE(target_id, '') AS target_id, name, slug, description, cwd,
	default_branch, default_harness, default_model_key, default_route_id,
	setup_script, instructions, color, issue_prefix, archived, sort_order, created_at, updated_at, repo_url, created_by_user_id, share_creator_git_token, only_user_id`

// ValidateIssuePrefix normalizes and validates a project issue prefix against ^[A-Z][A-Z0-9]{1,7}$.
func ValidateIssuePrefix(prefix string) (string, error) {
	norm := strings.ToUpper(strings.TrimSpace(prefix))
	if !issuePrefixRe.MatchString(norm) {
		return "", fmt.Errorf("invalid issue prefix %q: must match ^[A-Z][A-Z0-9]{1,7}$", prefix)
	}
	return norm, nil
}

// DeriveIssuePrefix derives a deterministic uppercase alphanumeric issue prefix (typically 3–4 chars,
// fallback "PRJ") from a project name. Matches the SQL backfill logic in migration 018.
func DeriveIssuePrefix(name string) string {
	words := splitASCIIAlnumWords(name)
	var base string
	switch {
	case len(words) >= 3:
		var b strings.Builder
		for _, w := range words {
			if b.Len() >= 4 {
				break
			}
			b.WriteByte(w[0])
		}
		base = b.String()
	case len(words) == 2:
		w0 := words[0]
		if len(w0) > 2 {
			w0 = w0[:2]
		}
		w1 := words[1]
		if len(w1) > 2 {
			w1 = w1[:2]
		}
		base = w0 + w1
	case len(words) == 1:
		w0 := words[0]
		if len(w0) > 3 {
			w0 = w0[:3]
		}
		base = w0
	}

	base = strings.TrimLeft(base, "0123456789")
	if len(base) < 2 {
		var letters strings.Builder
		for i := 0; i < len(name) && letters.Len() < 3; i++ {
			c := name[i]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			if c >= 'A' && c <= 'Z' {
				letters.WriteByte(c)
			}
		}
		base = letters.String()
	}
	if len(base) < 2 {
		return "PRJ"
	}
	return base
}

func splitASCIIAlnumWords(s string) []string {
	var words []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			cur.WriteByte(c)
		} else if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

func dedupeIssuePrefix(base string, used map[string]bool) string {
	if !used[base] {
		return base
	}
	for suffix := 2; ; suffix++ {
		sfx := strconv.Itoa(suffix)
		keep := 8 - len(sfx)
		if keep < 1 {
			keep = 1
		}
		if keep > len(base) {
			keep = len(base)
		}
		cand := base[:keep] + sfx
		if !used[cand] {
			return cand
		}
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func listUsedIssuePrefixesTx(ctx context.Context, tx pgx.Tx, workspaceID string) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT issue_prefix
		FROM projects
		WHERE workspace_id = $1 AND issue_prefix <> ''
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list project issue prefixes: %w", err)
	}
	defer rows.Close()

	used := make(map[string]bool)
	for rows.Next() {
		var pfx string
		if err := rows.Scan(&pfx); err != nil {
			return nil, fmt.Errorf("scan project issue prefix: %w", err)
		}
		used[pfx] = true
	}
	return used, rows.Err()
}

func scanProject(row pgx.Row) (protocol.Project, error) {
	var p protocol.Project
	var defaultHarness string
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.IssuePrefix, &p.Archived, &p.SortOrder, &createdAt, &updatedAt,
		&p.RepoURL, &p.CreatedByUserID, &p.ShareCreatorGitToken, &p.OnlyUserID,
	)
	if err != nil {
		return protocol.Project{}, err
	}
	p.DefaultHarness = protocol.HarnessID(defaultHarness)
	p.CreatedAt = formatTS(createdAt)
	p.UpdatedAt = formatTS(updatedAt)
	p.MachineCheckoutPath = protocol.MachineCheckoutPathFor(p)
	places := p.Places()
	p.RunsOn = &places
	return p, nil
}

func (d *DB) CreateProject(ctx context.Context, p protocol.Project) (protocol.Project, error) {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.WorkspaceID == "" {
		p.WorkspaceID = DefaultWorkspaceID
	}
	// An empty TargetID is a cloud project (no device): stored as NULL.

	autoPrefix := strings.TrimSpace(p.IssuePrefix) == ""
	var explicitPrefix string
	if !autoPrefix {
		var err error
		explicitPrefix, err = ValidateIssuePrefix(p.IssuePrefix)
		if err != nil {
			return protocol.Project{}, err
		}
	}

	maxAttempts := 1
	if autoPrefix {
		maxAttempts = 5
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			return protocol.Project{}, fmt.Errorf("begin create project tx: %w", err)
		}

		prefix := explicitPrefix
		if autoPrefix {
			used, uErr := listUsedIssuePrefixesTx(ctx, tx, p.WorkspaceID)
			if uErr != nil {
				_ = tx.Rollback(ctx)
				return protocol.Project{}, uErr
			}
			prefix = dedupeIssuePrefix(DeriveIssuePrefix(p.Name), used)
		}

		now := time.Now().UTC()
		created, err := scanProject(tx.QueryRow(ctx, `
			INSERT INTO projects (
				id, workspace_id, target_id, name, slug, description, cwd,
				default_branch, default_harness, default_model_key, default_route_id,
				setup_script, instructions, color, issue_prefix, archived, sort_order, created_at, updated_at,
				repo_url, created_by_user_id, share_creator_git_token, only_user_id
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
				-- New projects append after every existing one (stable, never activity-based).
				CASE WHEN $18::int > 0 THEN $18::int
					ELSE COALESCE((SELECT MAX(sort_order) FROM projects WHERE workspace_id = $2), 0) + 1 END,
				$17, $17, $19, $20, $21, $22)
			RETURNING `+projectSelectCols+`
		`, p.ID, p.WorkspaceID, nullableString(p.TargetID), p.Name, p.Slug, p.Description, p.Cwd,
			p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
			p.SetupScript, p.Instructions, p.Color, prefix, p.Archived, now, p.SortOrder, strings.TrimSpace(p.RepoURL), strings.TrimSpace(p.CreatedByUserID), p.ShareCreatorGitToken, strings.TrimSpace(p.OnlyUserID)))
		if err != nil {
			_ = tx.Rollback(ctx)
			if autoPrefix && isUniqueViolation(err) {
				lastErr = err
				continue
			}
			if !autoPrefix && isUniqueViolation(err) {
				return protocol.Project{}, fmt.Errorf("issue prefix %q already in use: %w", prefix, ErrConflict)
			}
			return protocol.Project{}, fmt.Errorf("create project: %w", err)
		}

		// TON-194: every project starts with its one primary folder (its own target + cwd).
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_folders (id, project_id, position, name, is_primary, created_at, updated_at)
			VALUES ($1, $2, 0, $3, TRUE, $4, $4)
			ON CONFLICT (id) DO NOTHING
		`, "pf-"+created.ID, created.ID, FolderNameFromPath(created.Cwd, created.Name), now); err != nil {
			_ = tx.Rollback(ctx)
			return protocol.Project{}, fmt.Errorf("create primary folder: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return protocol.Project{}, fmt.Errorf("commit create project tx: %w", err)
		}
		return created, nil
	}

	return protocol.Project{}, fmt.Errorf("create project: %w", lastErr)
}

func (d *DB) GetProject(ctx context.Context, id string) (protocol.Project, error) {
	p, err := scanProject(d.pool.QueryRow(ctx, `
		SELECT `+projectSelectCols+`
		FROM projects WHERE id = $1
	`, id))
	if err != nil {
		return protocol.Project{}, mapNotFound(err)
	}
	return p, nil
}

func (d *DB) ListProjects(ctx context.Context, workspaceID string, includeArchived bool) ([]protocol.Project, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+projectSelectCols+`
		FROM projects
		WHERE workspace_id = $1 AND ($2 OR archived = FALSE)
		ORDER BY (sort_order <= 0) ASC, sort_order ASC, created_at ASC, id ASC
	`, workspaceID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Project, 0)
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EditProject changes a project as it is now: edit gets the locked row and changes fields on it, so
// nothing that was saved since the caller read the project is lost. When edit fails nothing changes.
// Another Git address releases the old repository's cloud snapshots if no other project of the
// workspace still uses it (TON-212).
func (d *DB) EditProject(ctx context.Context, id string, edit func(*protocol.Project) error) (protocol.Project, error) {
	return d.EditCheckedProject(ctx, id, nil, edit)
}

// EditCheckedProject is EditProject for a change that was allowed because of the project's other
// folders (nil: it wasn't). It fails with ErrConflict when those aren't what was checked any more, and
// saves the address that each of them was found to have.
func (d *DB) EditCheckedProject(ctx context.Context, id string, checked *CheckedFolders, edit func(*protocol.Project) error) (protocol.Project, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Project{}, fmt.Errorf("edit project: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	p, err := scanProject(tx.QueryRow(ctx, `SELECT `+projectSelectCols+` FROM projects WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return protocol.Project{}, mapNotFound(err)
	}
	old := p.RepoURL
	if checked != nil {
		if err := saveCheckedFoldersTx(ctx, tx, p, *checked); err != nil {
			return protocol.Project{}, err
		}
	}
	if err := edit(&p); err != nil {
		return protocol.Project{}, err
	}
	if p.RepoURL = strings.TrimSpace(p.RepoURL); p.RepoURL != old {
		if _, err := tx.Exec(ctx, `UPDATE projects SET repo_url = $2 WHERE id = $1`, id, p.RepoURL); err != nil {
			return protocol.Project{}, fmt.Errorf("edit project: git address: %w", err)
		}
		if err := releaseCloudSnapshotsTx(ctx, tx, p.WorkspaceID, old, p.RepoURL); err != nil {
			return protocol.Project{}, fmt.Errorf("edit project: release cloud snapshots: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET only_user_id = $2 WHERE id = $1 AND only_user_id <> $2`, id, p.OnlyUserID); err != nil {
		return protocol.Project{}, fmt.Errorf("edit project: who sees it: %w", err)
	}
	updated, err := updateProject(ctx, tx, p)
	if err != nil {
		return protocol.Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Project{}, fmt.Errorf("edit project: %w", err)
	}
	return updated, nil
}

func (d *DB) UpdateProject(ctx context.Context, p protocol.Project) (protocol.Project, error) {
	return updateProject(ctx, d.pool, p)
}

func updateProject(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, p protocol.Project) (protocol.Project, error) {
	var issuePrefix string
	if strings.TrimSpace(p.IssuePrefix) != "" {
		var err error
		issuePrefix, err = ValidateIssuePrefix(p.IssuePrefix)
		if err != nil {
			return protocol.Project{}, err
		}
	}

	now := time.Now().UTC()
	updated, err := scanProject(q.QueryRow(ctx, `
		UPDATE projects
		SET target_id = $2, name = $3, slug = $4, description = $5, cwd = $6,
			default_branch = $7, default_harness = $8, default_model_key = $9, default_route_id = $10,
			setup_script = $11, instructions = $12, color = $13,
			issue_prefix = CASE WHEN $14 <> '' THEN $14 ELSE issue_prefix END,
			archived = $15, updated_at = $16, sort_order = $17, share_creator_git_token = $18
		WHERE id = $1
		RETURNING `+projectSelectCols+`
	`, p.ID, nullableString(p.TargetID), p.Name, p.Slug, p.Description, p.Cwd,
		p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
		p.SetupScript, p.Instructions, p.Color, issuePrefix, p.Archived, now, p.SortOrder, p.ShareCreatorGitToken))
	if err != nil {
		if isUniqueViolation(err) {
			return protocol.Project{}, fmt.Errorf("issue prefix %q already in use: %w", issuePrefix, ErrConflict)
		}
		return protocol.Project{}, mapNotFound(err)
	}
	return updated, nil
}

// DeleteProject removes a project. When it was the workspace's last project on its repository,
// the repository's cloud snapshots go with it (TON-212): the rows now, the snapshots at their
// services through the reconciler's delete queue. It is refused with *SharedWorkUnsavedError while work of its threads is only
// on a disk that several of them share. proofs: the saves of such disks made for this deletion.
func (d *DB) DeleteProject(ctx context.Context, id string, proofs ...CloudSaveProof) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// First, so that no thread of it joins a sandbox after the look at them (JoinCloudSandbox).
	if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id = $1 FOR UPDATE`, id).Scan(new(string)); err != nil {
		return mapNotFound(err)
	}
	if err := refuseUnsavedSharedWorkTx(ctx, tx, `t.project_id = $1`, id, proofs); err != nil {
		return err
	}
	var workspaceID, repoURL string
	if err := tx.QueryRow(ctx, `DELETE FROM projects WHERE id = $1 RETURNING workspace_id, repo_url`, id).Scan(&workspaceID, &repoURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("delete project: %w", err)
	}
	if err := releaseCloudSnapshotsTx(ctx, tx, workspaceID, repoURL, ""); err != nil {
		return fmt.Errorf("delete project: release cloud snapshots: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	return nil
}

// ReorderProjects assigns sort_order 1..n to projectIDs in the given order (one transaction).
// Projects of the workspace not listed keep their relative order after the listed ones.
func (d *DB) ReorderProjects(ctx context.Context, workspaceID string, projectIDs []string) error {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin reorder projects: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT id FROM projects WHERE workspace_id = $1
		ORDER BY (sort_order <= 0) ASC, sort_order ASC, created_at ASC, id ASC
	`, workspaceID)
	if err != nil {
		return fmt.Errorf("list projects for reorder: %w", err)
	}
	existing := make([]string, 0, 16)
	known := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan project id: %w", err)
		}
		existing = append(existing, id)
		known[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	ordered := make([]string, 0, len(existing))
	placed := make(map[string]bool, len(existing))
	for _, id := range projectIDs {
		if known[id] && !placed[id] {
			ordered = append(ordered, id)
			placed[id] = true
		}
	}
	for _, id := range existing {
		if !placed[id] {
			ordered = append(ordered, id)
		}
	}
	for i, id := range ordered {
		if _, err := tx.Exec(ctx, `UPDATE projects SET sort_order = $2 WHERE id = $1`, id, i+1); err != nil {
			return fmt.Errorf("set project sort order: %w", err)
		}
	}
	return tx.Commit(ctx)
}
