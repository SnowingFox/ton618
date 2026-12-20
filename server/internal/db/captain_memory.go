package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrAmbiguousMemoryID is returned when a short ID prefix matches more than one entry.
var ErrAmbiguousMemoryID = errors.New("ambiguous memory id prefix")

// CaptainMemoryFilter filters memories belonging to one captain thread.
type CaptainMemoryFilter struct {
	CaptainID       string
	Kind            protocol.CaptainMemoryKind
	Query           string
	IncludeArchived bool
	Limit           int
	Offset          int
}

// CaptainMemoryPage is one paginated result from ListCaptainMemoriesPage.
type CaptainMemoryPage struct {
	Entries    []protocol.CaptainMemory
	Counts     protocol.CaptainMemoryCounts
	HasMore    bool
	NextOffset int
}

// CreateCaptainMemoryInput holds fields for creating a memory entry.
type CreateCaptainMemoryInput struct {
	WorkspaceID       string
	CaptainID         string
	Kind              protocol.CaptainMemoryKind
	Text              string
	Detail            string
	Source            protocol.CaptainMemorySource
	SourceThreadID    string
	AuthorUserID      string
	AuthorName        string
	Pinned            bool
	ImportFingerprint string
	CreatedAt         time.Time
	// DedupeActive, when true, returns an existing non-archived entry with matching normalized text
	// (created=false) instead of inserting a duplicate.
	DedupeActive bool
}

// CaptainMemoryImportItem is one row to insert during idempotent MEMORY.md import.
type CaptainMemoryImportItem struct {
	Kind        protocol.CaptainMemoryKind
	Text        string
	Pinned      bool
	CreatedAt   time.Time
	Fingerprint string
}

// CaptainMemoryPatch holds optional fields for updating a memory entry.
type CaptainMemoryPatch struct {
	Kind     *protocol.CaptainMemoryKind
	Text     *string
	Detail   *string
	Pinned   *bool
	Archived *bool
}

func scanCaptainMemory(row pgx.Row) (protocol.CaptainMemory, error) {
	var (
		m         protocol.CaptainMemory
		kind      string
		source    string
		createdAt time.Time
		updatedAt time.Time
	)
	err := row.Scan(
		&m.ID,
		&m.WorkspaceID,
		&m.CaptainID,
		&kind,
		&m.Text,
		&m.Detail,
		&source,
		&m.SourceThreadID,
		&m.AuthorUserID,
		&m.AuthorName,
		&m.Pinned,
		&m.Archived,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return protocol.CaptainMemory{}, mapNotFound(err)
	}
	m.Kind = protocol.CaptainMemoryKind(kind)
	m.Source = protocol.CaptainMemorySource(source)
	m.CreatedAt = formatTS(createdAt)
	m.UpdatedAt = formatTS(updatedAt)
	return m, nil
}

const captainMemoryColumns = `id, workspace_id, captain_id, kind, text, detail, source, source_thread_id, author_user_id, author_name, pinned, archived, created_at, updated_at`

// HasImportedCaptainMemory reports whether this captain's legacy MEMORY.md has already been imported.
func (d *DB) HasImportedCaptainMemory(ctx context.Context, captainID string) (bool, error) {
	var exists bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM captain_memory_import_state WHERE captain_id = $1)`, captainID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check captain memory import state: %w", err)
	}
	return exists, nil
}

// ImportCaptainMemories atomically imports legacy MEMORY.md lines for captainID once.
// Subsequent calls are no-ops even if imported entries are later archived or deleted.
func (d *DB) ImportCaptainMemories(ctx context.Context, workspaceID, captainID, sourceHash string, items []CaptainMemoryImportItem) (int, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin captain memory import: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Claim the import slot atomically so concurrent first reads never duplicate rows.
	tag, err := tx.Exec(ctx, `
		INSERT INTO captain_memory_import_state (captain_id, source_hash)
		VALUES ($1, $2)
		ON CONFLICT (captain_id) DO NOTHING
	`, captainID, sourceHash)
	if err != nil {
		return 0, fmt.Errorf("record captain memory import state: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, nil
	}

	now := time.Now().UTC()
	inserted := 0
	for i, item := range items {
		kind := item.Kind
		if !protocol.ValidCaptainMemoryKind(kind) {
			kind = protocol.MemoryKindFact
		}
		created := item.CreatedAt
		if created.IsZero() {
			// Preserve original newest-first ordering from MEMORY.md when undated.
			created = now.Add(-time.Duration(i) * time.Second)
		}
		id := uuid.NewString()
		res, err := tx.Exec(ctx, `
			INSERT INTO captain_memories (
				id, workspace_id, captain_id, kind, text, detail,
				source, source_thread_id, author_user_id, author_name,
				pinned, archived, import_fingerprint, created_at, updated_at
			)
			VALUES ($1, $2, $3, $4, $5, '', 'import', '', '', 'MEMORY.md', $6, FALSE, $7, $8, $8)
			ON CONFLICT (captain_id, import_fingerprint) WHERE import_fingerprint <> '' DO NOTHING
		`, id, workspaceID, captainID, string(kind), item.Text, item.Pinned, item.Fingerprint, created)
		if err != nil {
			return 0, fmt.Errorf("insert imported captain memory: %w", err)
		}
		if res.RowsAffected() > 0 {
			inserted++
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit captain memory import: %w", err)
	}
	return inserted, nil
}

// CaptainMemoryCounts returns active/pinned/archived/byKind counts for captainID.
func (d *DB) CaptainMemoryCounts(ctx context.Context, captainID string) (protocol.CaptainMemoryCounts, error) {
	counts := protocol.CaptainMemoryCounts{
		ByKind: make(map[protocol.CaptainMemoryKind]int, len(protocol.AllCaptainMemoryKinds)),
	}
	for _, k := range protocol.AllCaptainMemoryKinds {
		counts.ByKind[k] = 0
	}
	rows, err := d.pool.Query(ctx, `
		SELECT kind, archived, pinned, COUNT(*)
		FROM captain_memories
		WHERE captain_id = $1
		GROUP BY kind, archived, pinned
	`, captainID)
	if err != nil {
		return counts, fmt.Errorf("count captain memories: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			kind     string
			archived bool
			pinned   bool
			n        int
		)
		if err := rows.Scan(&kind, &archived, &pinned, &n); err != nil {
			return counts, fmt.Errorf("scan captain memory counts: %w", err)
		}
		counts.Total += n
		if archived {
			counts.Archived += n
		} else {
			counts.Active += n
			counts.ByKind[protocol.CaptainMemoryKind(kind)] += n
			if pinned {
				counts.Pinned += n
			}
		}
	}
	if err := rows.Err(); err != nil {
		return counts, fmt.Errorf("iterate captain memory counts: %w", err)
	}
	return counts, nil
}

// ListCaptainMemories returns memories for a captain ordered pinned-first, then newest updated_at.
func (d *DB) ListCaptainMemories(ctx context.Context, f CaptainMemoryFilter) ([]protocol.CaptainMemory, protocol.CaptainMemoryCounts, error) {
	page, err := d.ListCaptainMemoriesPage(ctx, f)
	return page.Entries, page.Counts, err
}

// ListCaptainMemoriesPage returns one offset-paginated page of memories plus counts and continuation info.
func (d *DB) ListCaptainMemoriesPage(ctx context.Context, f CaptainMemoryFilter) (CaptainMemoryPage, error) {
	counts, err := d.CaptainMemoryCounts(ctx, f.CaptainID)
	if err != nil {
		return CaptainMemoryPage{Counts: counts}, err
	}

	args := []any{f.CaptainID}
	where := []string{"captain_id = $1"}
	if !f.IncludeArchived {
		where = append(where, "archived = FALSE")
	}
	if f.Kind != "" {
		args = append(args, string(f.Kind))
		where = append(where, fmt.Sprintf("kind = $%d", len(args)))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+escapeLike(q)+"%")
		p := len(args)
		where = append(where, fmt.Sprintf("(text ILIKE $%d ESCAPE '\\' OR detail ILIKE $%d ESCAPE '\\' OR author_name ILIKE $%d ESCAPE '\\')", p, p, p))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit+1, offset)
	query := fmt.Sprintf(`
		SELECT %s
		FROM captain_memories
		WHERE %s
		ORDER BY archived ASC, pinned DESC, updated_at DESC, created_at DESC, id ASC
		LIMIT $%d OFFSET $%d
	`, captainMemoryColumns, strings.Join(where, " AND "), len(args)-1, len(args))

	rows, err := d.pool.Query(ctx, query, args...)
	if err != nil {
		return CaptainMemoryPage{Counts: counts}, fmt.Errorf("list captain memories: %w", err)
	}
	defer rows.Close()

	entries := make([]protocol.CaptainMemory, 0)
	for rows.Next() {
		m, err := scanCaptainMemory(rows)
		if err != nil {
			return CaptainMemoryPage{Counts: counts}, err
		}
		entries = append(entries, m)
	}
	if err := rows.Err(); err != nil {
		return CaptainMemoryPage{Counts: counts}, fmt.Errorf("iterate captain memories: %w", err)
	}
	hasMore := false
	nextOffset := 0
	if len(entries) > limit {
		hasMore = true
		entries = entries[:limit]
		nextOffset = offset + limit
	}
	return CaptainMemoryPage{
		Entries:    entries,
		Counts:     counts,
		HasMore:    hasMore,
		NextOffset: nextOffset,
	}, nil
}

// ListAllActiveCaptainMemories pages through every active memory entry for captainID so mirrors
// and legacy MEMORY.md views never silently truncate captains with >500 entries.
func (d *DB) ListAllActiveCaptainMemories(ctx context.Context, captainID string) ([]protocol.CaptainMemory, error) {
	const pageSize = 500
	var all []protocol.CaptainMemory
	for offset := 0; ; {
		page, err := d.ListCaptainMemoriesPage(ctx, CaptainMemoryFilter{
			CaptainID:       captainID,
			IncludeArchived: false,
			Limit:           pageSize,
			Offset:          offset,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Entries...)
		if !page.HasMore || len(page.Entries) == 0 {
			break
		}
		offset = page.NextOffset
	}
	return all, nil
}

// GetCaptainMemory resolves an exact ID or unique prefix within one captain.
func (d *DB) GetCaptainMemory(ctx context.Context, captainID, idOrPrefix string) (protocol.CaptainMemory, error) {
	ref := strings.TrimSpace(idOrPrefix)
	if ref == "" {
		return protocol.CaptainMemory{}, ErrNotFound
	}
	m, err := scanCaptainMemory(d.pool.QueryRow(ctx,
		`SELECT `+captainMemoryColumns+` FROM captain_memories WHERE captain_id = $1 AND id = $2`,
		captainID, ref,
	))
	if err == nil {
		return m, nil
	}
	if !errors.Is(err, ErrNotFound) || len(ref) < 4 {
		return protocol.CaptainMemory{}, err
	}
	// Short ID prefix lookup (matches ton CLI convention).
	rows, err := d.pool.Query(ctx,
		`SELECT `+captainMemoryColumns+` FROM captain_memories WHERE captain_id = $1 AND id LIKE $2 ESCAPE '\' LIMIT 2`,
		captainID, escapeLike(ref)+"%",
	)
	if err != nil {
		return protocol.CaptainMemory{}, fmt.Errorf("lookup captain memory prefix: %w", err)
	}
	defer rows.Close()
	var matches []protocol.CaptainMemory
	for rows.Next() {
		item, serr := scanCaptainMemory(rows)
		if serr != nil {
			return protocol.CaptainMemory{}, serr
		}
		matches = append(matches, item)
	}
	if err := rows.Err(); err != nil {
		return protocol.CaptainMemory{}, err
	}
	switch len(matches) {
	case 0:
		return protocol.CaptainMemory{}, ErrNotFound
	case 1:
		return matches[0], nil
	default:
		return protocol.CaptainMemory{}, ErrAmbiguousMemoryID
	}
}

// CreateCaptainMemory inserts a new memory entry. When DedupeActive is true and an active entry
// with the same case-insensitive normalized text already exists for this captain, returns it with
// created=false. DedupeActive serializes on a transaction-scoped advisory lock per (captain, text)
// so concurrent dedupe writes cannot race into duplicates.
func (d *DB) CreateCaptainMemory(ctx context.Context, in CreateCaptainMemoryInput) (protocol.CaptainMemory, bool, error) {
	kind := in.Kind
	if !protocol.ValidCaptainMemoryKind(kind) {
		kind = protocol.MemoryKindFact
	}
	source := in.Source
	if source == "" {
		source = protocol.MemorySourcePerson
	}

	now := time.Now().UTC()
	created := in.CreatedAt
	if created.IsZero() {
		created = now
	}
	id := uuid.NewString()

	if in.DedupeActive {
		tx, err := d.pool.Begin(ctx)
		if err != nil {
			return protocol.CaptainMemory{}, false, fmt.Errorf("begin dedupe captain memory: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		normKey := in.CaptainID + "\n" + strings.ToLower(strings.Join(strings.Fields(in.Text), " "))
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, normKey); err != nil {
			return protocol.CaptainMemory{}, false, fmt.Errorf("lock dedupe captain memory: %w", err)
		}

		existing, err := scanCaptainMemory(tx.QueryRow(ctx, `
			SELECT `+captainMemoryColumns+`
			FROM captain_memories
			WHERE captain_id = $1 AND archived = FALSE
			  AND LOWER(REGEXP_REPLACE(BTRIM(text), '\s+', ' ', 'g')) = LOWER(REGEXP_REPLACE(BTRIM($2), '\s+', ' ', 'g'))
			ORDER BY updated_at DESC
			LIMIT 1
		`, in.CaptainID, in.Text))
		if err == nil {
			_ = tx.Commit(ctx)
			return existing, false, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return protocol.CaptainMemory{}, false, fmt.Errorf("dedupe captain memory: %w", err)
		}

		m, err := scanCaptainMemory(tx.QueryRow(ctx, `
			INSERT INTO captain_memories (
				id, workspace_id, captain_id, kind, text, detail,
				source, source_thread_id, author_user_id, author_name,
				pinned, archived, import_fingerprint, created_at, updated_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, FALSE, $12, $13, $14)
			RETURNING `+captainMemoryColumns,
			id, in.WorkspaceID, in.CaptainID, string(kind), in.Text, in.Detail,
			string(source), in.SourceThreadID, in.AuthorUserID, in.AuthorName,
			in.Pinned, in.ImportFingerprint, created, now,
		))
		if err != nil {
			return protocol.CaptainMemory{}, false, fmt.Errorf("insert captain memory: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return protocol.CaptainMemory{}, false, fmt.Errorf("commit dedupe captain memory: %w", err)
		}
		return m, true, nil
	}

	m, err := scanCaptainMemory(d.pool.QueryRow(ctx, `
		INSERT INTO captain_memories (
			id, workspace_id, captain_id, kind, text, detail,
			source, source_thread_id, author_user_id, author_name,
			pinned, archived, import_fingerprint, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, FALSE, $12, $13, $14)
		RETURNING `+captainMemoryColumns,
		id, in.WorkspaceID, in.CaptainID, string(kind), in.Text, in.Detail,
		string(source), in.SourceThreadID, in.AuthorUserID, in.AuthorName,
		in.Pinned, in.ImportFingerprint, created, now,
	))
	if err != nil {
		return protocol.CaptainMemory{}, false, fmt.Errorf("insert captain memory: %w", err)
	}
	return m, true, nil
}

// UpdateCaptainMemory patches one memory entry belonging to captainID.
func (d *DB) UpdateCaptainMemory(ctx context.Context, captainID, entryID string, patch CaptainMemoryPatch) (protocol.CaptainMemory, error) {
	sets := []string{"updated_at = NOW()"}
	args := []any{captainID, entryID}

	if patch.Kind != nil {
		args = append(args, string(*patch.Kind))
		sets = append(sets, fmt.Sprintf("kind = $%d", len(args)))
	}
	if patch.Text != nil {
		args = append(args, *patch.Text)
		sets = append(sets, fmt.Sprintf("text = $%d", len(args)))
	}
	if patch.Detail != nil {
		args = append(args, *patch.Detail)
		sets = append(sets, fmt.Sprintf("detail = $%d", len(args)))
	}
	if patch.Pinned != nil {
		args = append(args, *patch.Pinned)
		sets = append(sets, fmt.Sprintf("pinned = $%d", len(args)))
	}
	if patch.Archived != nil {
		args = append(args, *patch.Archived)
		sets = append(sets, fmt.Sprintf("archived = $%d", len(args)))
	}

	query := fmt.Sprintf(`
		UPDATE captain_memories
		SET %s
		WHERE captain_id = $1 AND id = $2
		RETURNING %s
	`, strings.Join(sets, ", "), captainMemoryColumns)

	m, err := scanCaptainMemory(d.pool.QueryRow(ctx, query, args...))
	if err != nil {
		return protocol.CaptainMemory{}, err
	}
	return m, nil
}

// DeleteCaptainMemory permanently deletes one memory entry belonging to captainID.
func (d *DB) DeleteCaptainMemory(ctx context.Context, captainID, entryID string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM captain_memories WHERE captain_id = $1 AND id = $2`, captainID, entryID)
	if err != nil {
		return fmt.Errorf("delete captain memory: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateBotHomeSnapshotMemory updates only the Memory mirror inside a cloud captain's home snapshot.
func (d *DB) UpdateBotHomeSnapshotMemory(ctx context.Context, threadID, memoryMD string) error {
	snap, _, err := d.GetBotHomeSnapshot(ctx, threadID)
	if err != nil {
		return err
	}
	snap.Memory = memoryMD
	return d.SaveBotHomeSnapshot(ctx, threadID, snap)
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
