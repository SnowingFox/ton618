package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Invite links (TON-197): an admin's link that lets anyone who opens it (and signs in) join a
// workspace with a fixed role, until it expires, runs out of uses or is revoked.

var (
	// ErrInviteLinkExpired: the link's expiry has passed.
	ErrInviteLinkExpired = errors.New("invite link expired")
	// ErrInviteLinkUsedUp: every allowed use of the link is taken.
	ErrInviteLinkUsedUp = errors.New("invite link used up")
	// ErrInviteLinkRemovedMember: an admin removed this person after the link was made, so the
	// link doesn't let them back in (TON-118). A newer link does.
	ErrInviteLinkRemovedMember = errors.New("removed from this workspace after the link was made")
	// ErrInvitationRemovedMember: an admin removed this person after the email invitation was sent,
	// so the pre-removal invitation doesn't let them back in (TON-267). A newer invitation does.
	ErrInvitationRemovedMember = errors.New("removed from this workspace after the invitation was sent")
)

// MaxActiveInviteLinks caps the live links of one workspace.
const MaxActiveInviteLinks = 50

// WorkspaceInviteLinkRow is one invite link. Token is the plain token when it could be opened
// (just created, or unsealed for an admin); it is never stored in plain text.
type WorkspaceInviteLinkRow struct {
	ID                 string
	WorkspaceID        string
	WorkspaceName      string
	WorkspaceSlug      string
	Role               string
	TokenHash          string
	Token              string
	CreatedByUserID    string
	CreatedByName      string
	CreatedByAvatarURL string
	ExpiresAt          time.Time
	MaxUses            *int
	UseCount           int
	RevokedAt          *time.Time
	CreatedAt          time.Time
}

func inviteLinkAAD(id string) []byte { return []byte("workspace_invite_link:" + id) }

const inviteLinkSelect = `
	SELECT l.id, l.workspace_id, w.name, w.slug, l.role, l.token_hash, l.token_enc,
		l.created_by_user_id, COALESCE(u.name, ''), COALESCE(u.avatar_url, ''),
		l.expires_at, l.max_uses, l.use_count, l.revoked_at, l.created_at
	FROM workspace_invite_links l
	INNER JOIN workspaces w ON w.id = l.workspace_id
	LEFT JOIN users u ON u.id = l.created_by_user_id
`

func (d *DB) scanInviteLink(row pgx.Row) (WorkspaceInviteLinkRow, error) {
	var l WorkspaceInviteLinkRow
	var enc []byte
	err := row.Scan(&l.ID, &l.WorkspaceID, &l.WorkspaceName, &l.WorkspaceSlug, &l.Role, &l.TokenHash, &enc,
		&l.CreatedByUserID, &l.CreatedByName, &l.CreatedByAvatarURL,
		&l.ExpiresAt, &l.MaxUses, &l.UseCount, &l.RevokedAt, &l.CreatedAt)
	if err != nil {
		return WorkspaceInviteLinkRow{}, mapNotFound(err)
	}
	if s := d.secretSealer(); s != nil && len(enc) > 0 {
		if raw, err := s.Open(enc, inviteLinkAAD(l.ID)); err == nil {
			l.Token = string(raw)
		}
	}
	l.ExpiresAt = l.ExpiresAt.UTC()
	l.CreatedAt = l.CreatedAt.UTC()
	l.RevokedAt = utcPtr(l.RevokedAt)
	return l, nil
}

// CreateWorkspaceInviteLink stores a new link. token is the plain token: its hash is stored for
// lookups and, when the server has a secret key, a sealed copy so admins can copy it again.
func (d *DB) CreateWorkspaceInviteLink(ctx context.Context, l WorkspaceInviteLinkRow, token string) (WorkspaceInviteLinkRow, error) {
	if l.ID == "" {
		l.ID = uuid.NewString()
	}
	if l.Role == "" {
		l.Role = "member"
	}
	var enc []byte
	if s := d.secretSealer(); s != nil {
		sealed, err := s.Seal([]byte(token), inviteLinkAAD(l.ID))
		if err != nil {
			return WorkspaceInviteLinkRow{}, fmt.Errorf("seal invite link: %w", err)
		}
		enc = sealed
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return WorkspaceInviteLinkRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One creator at a time per workspace, so concurrent creates can't pass the cap together.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('workspace_invite_links:' || $1))`, l.WorkspaceID); err != nil {
		return WorkspaceInviteLinkRow{}, fmt.Errorf("lock invite links: %w", err)
	}
	var active int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM workspace_invite_links
		WHERE workspace_id = $1 AND revoked_at IS NULL AND expires_at > NOW()
			AND (max_uses IS NULL OR use_count < max_uses)`, l.WorkspaceID).Scan(&active); err != nil {
		return WorkspaceInviteLinkRow{}, fmt.Errorf("count invite links: %w", err)
	}
	if active >= MaxActiveInviteLinks {
		return WorkspaceInviteLinkRow{}, ErrConflict
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_invite_links (id, workspace_id, role, token_hash, token_enc, created_by_user_id, expires_at, max_uses, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())`,
		l.ID, l.WorkspaceID, l.Role, l.TokenHash, enc, l.CreatedByUserID, l.ExpiresAt.UTC(), l.MaxUses); err != nil {
		return WorkspaceInviteLinkRow{}, fmt.Errorf("create invite link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return WorkspaceInviteLinkRow{}, err
	}
	out, err := d.scanInviteLink(d.pool.QueryRow(ctx, inviteLinkSelect+` WHERE l.id = $1`, l.ID))
	if err != nil {
		return WorkspaceInviteLinkRow{}, err
	}
	out.Token = token
	return out, nil
}

// ListWorkspaceInviteLinks returns the workspace's live links (not revoked, not expired, uses
// left), newest first.
func (d *DB) ListWorkspaceInviteLinks(ctx context.Context, workspaceID string) ([]WorkspaceInviteLinkRow, error) {
	rows, err := d.pool.Query(ctx, inviteLinkSelect+`
		WHERE l.workspace_id = $1 AND l.revoked_at IS NULL AND l.expires_at > NOW()
			AND (l.max_uses IS NULL OR l.use_count < l.max_uses)
		ORDER BY l.created_at DESC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list invite links: %w", err)
	}
	defer rows.Close()
	out := []WorkspaceInviteLinkRow{}
	for rows.Next() {
		l, err := d.scanInviteLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RevokeWorkspaceInviteLink ends a link at once. ErrNotFound when it isn't the workspace's or
// is already revoked.
func (d *DB) RevokeWorkspaceInviteLink(ctx context.Context, workspaceID, linkID string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE workspace_invite_links SET revoked_at = NOW()
		WHERE id = $1 AND workspace_id = $2 AND revoked_at IS NULL`, linkID, workspaceID)
	if err != nil {
		return fmt.Errorf("revoke invite link: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InviteLinkCheck is what a signed-in person may know about a link they opened.
type InviteLinkCheck struct {
	Link          WorkspaceInviteLinkRow
	AlreadyMember bool
	MemberCount   int
}

// usable reports why a link can't be used now (nil = usable). A revoked link is ErrNotFound,
// like an unknown one.
func (l WorkspaceInviteLinkRow) usable(now time.Time) error {
	switch {
	case l.RevokedAt != nil:
		return ErrNotFound
	case !now.Before(l.ExpiresAt):
		return ErrInviteLinkExpired
	case l.MaxUses != nil && l.UseCount >= *l.MaxUses:
		return ErrInviteLinkUsedUp
	}
	return nil
}

// removedAfter reports whether an admin removed userID from workspaceID at or after createdAt
// (TON-118, TON-267: a pre-removal link or email invitation must not let a removed member back in).
func removedAfter(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, workspaceID string, createdAt time.Time, userID string) (bool, error) {
	var removedAt time.Time
	err := q.QueryRow(ctx, `SELECT removed_at FROM workspace_member_removals WHERE workspace_id = $1 AND user_id = $2`,
		workspaceID, userID).Scan(&removedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check member removal: %w", err)
	}
	return !removedAt.Before(createdAt), nil
}

// CheckWorkspaceInviteLink resolves a token hash for userID without using the link. Errors:
// ErrNotFound (unknown or revoked), ErrInviteLinkExpired, ErrInviteLinkUsedUp,
// ErrInviteLinkRemovedMember. A current member gets AlreadyMember whatever the link's state.
func (d *DB) CheckWorkspaceInviteLink(ctx context.Context, tokenHash, userID string) (InviteLinkCheck, error) {
	l, err := d.scanInviteLink(d.pool.QueryRow(ctx, inviteLinkSelect+` WHERE l.token_hash = $1`, tokenHash))
	if err != nil {
		return InviteLinkCheck{}, err
	}
	l.Token = ""
	if l.RevokedAt != nil {
		return InviteLinkCheck{}, ErrNotFound
	}
	out := InviteLinkCheck{Link: l}
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_members WHERE workspace_id = $1`, l.WorkspaceID).Scan(&out.MemberCount); err != nil {
		return InviteLinkCheck{}, fmt.Errorf("count members: %w", err)
	}
	var one int
	err = d.pool.QueryRow(ctx, `SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, l.WorkspaceID, userID).Scan(&one)
	if err == nil {
		out.AlreadyMember = true
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InviteLinkCheck{}, fmt.Errorf("check membership: %w", err)
	}
	if err := l.usable(time.Now()); err != nil {
		return InviteLinkCheck{}, err
	}
	if removed, err := removedAfter(ctx, d.pool, l.WorkspaceID, l.CreatedAt, userID); err != nil {
		return InviteLinkCheck{}, err
	} else if removed {
		return InviteLinkCheck{Link: l}, ErrInviteLinkRemovedMember
	}
	return out, nil
}

// AcceptWorkspaceInviteLink adds userID to the link's workspace with the link's role and counts
// one use, in one transaction that locks the link row (so max uses holds under concurrent
// accepts). A current member is left as they are (AlreadyMember, no use counted). Errors as
// CheckWorkspaceInviteLink.
func (d *DB) AcceptWorkspaceInviteLink(ctx context.Context, tokenHash, userID string) (InviteLinkCheck, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InviteLinkCheck{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var linkID string
	if err := tx.QueryRow(ctx, `SELECT id FROM workspace_invite_links WHERE token_hash = $1 FOR UPDATE`, tokenHash).Scan(&linkID); err != nil {
		return InviteLinkCheck{}, mapNotFound(err)
	}
	l, err := d.scanInviteLink(tx.QueryRow(ctx, inviteLinkSelect+` WHERE l.id = $1`, linkID))
	if err != nil {
		return InviteLinkCheck{}, err
	}
	l.Token = ""
	if l.RevokedAt != nil {
		return InviteLinkCheck{}, ErrNotFound
	}
	out := InviteLinkCheck{Link: l}
	var one int
	err = tx.QueryRow(ctx, `SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, l.WorkspaceID, userID).Scan(&one)
	if err == nil {
		out.AlreadyMember = true
		return out, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InviteLinkCheck{}, fmt.Errorf("check membership: %w", err)
	}
	if err := l.usable(time.Now()); err != nil {
		return InviteLinkCheck{}, err
	}
	if removed, err := removedAfter(ctx, tx, l.WorkspaceID, l.CreatedAt, userID); err != nil {
		return InviteLinkCheck{}, err
	} else if removed {
		return InviteLinkCheck{Link: l}, ErrInviteLinkRemovedMember
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (workspace_id, user_id) DO NOTHING`, l.WorkspaceID, userID, l.Role); err != nil {
		return InviteLinkCheck{}, fmt.Errorf("join with invite link: %w", err)
	}
	ct, err := tx.Exec(ctx, `
		INSERT INTO workspace_invite_link_uses (link_id, user_id, joined_at) VALUES ($1, $2, NOW())
		ON CONFLICT (link_id, user_id) DO NOTHING`, l.ID, userID)
	if err != nil {
		return InviteLinkCheck{}, fmt.Errorf("record invite link use: %w", err)
	}
	if ct.RowsAffected() > 0 {
		if _, err := tx.Exec(ctx, `UPDATE workspace_invite_links SET use_count = use_count + 1 WHERE id = $1`, l.ID); err != nil {
			return InviteLinkCheck{}, fmt.Errorf("count invite link use: %w", err)
		}
		out.Link.UseCount++
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_member_removals WHERE workspace_id = $1 AND user_id = $2`, l.WorkspaceID, userID); err != nil {
		return InviteLinkCheck{}, fmt.Errorf("clear member removal: %w", err)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_members WHERE workspace_id = $1`, l.WorkspaceID).Scan(&out.MemberCount); err != nil {
		return InviteLinkCheck{}, fmt.Errorf("count members: %w", err)
	}
	return out, tx.Commit(ctx)
}
