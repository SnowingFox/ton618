package api

import (
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// projectPatch is the body of PATCH /api/projects/{id}: only the fields that are sent change.
type projectPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	TargetID    *string `json:"targetId"`
	Cwd         *string `json:"cwd"`
	// RepoURL is the project's Git address ("" clears it), see checkGitAddressChange.
	RepoURL         *string             `json:"repoUrl"`
	DefaultBranch   *string             `json:"defaultBranch"`
	DefaultHarness  *protocol.HarnessID `json:"defaultHarness"`
	DefaultModelKey *string             `json:"defaultModelKey"`
	DefaultRouteID  *string             `json:"defaultRouteId"`
	SetupScript     *string             `json:"setupScript"`
	Instructions    *string             `json:"instructions"`
	Color           *string             `json:"color"`
	IssuePrefix     *string             `json:"issuePrefix"`
	Archived        *bool               `json:"archived"`
	// SortOrder moves the project to this 1-based sidebar position; the others are renumbered.
	SortOrder *int `json:"sortOrder"`
	// ShareCreatorGitToken is accepted from older clients and ignored (TON-371).
	ShareCreatorGitToken *bool `json:"shareCreatorGitToken"`
	// Shared shows a project of one person to the whole workspace, see checkProjectSharing.
	Shared *bool `json:"shared"`
}

// toCloud: the request takes the project off its device.
func (in projectPatch) toCloud() bool {
	if in.TargetID == nil {
		return false
	}
	next := strings.TrimSpace(*in.TargetID)
	return next == "" || strings.EqualFold(next, "cloud")
}

// addressAfter is the Git address the request leaves the project with.
func (in projectPatch) addressAfter(p protocol.Project) string {
	if in.RepoURL != nil {
		return strings.TrimSpace(*in.RepoURL)
	}
	return strings.TrimSpace(p.RepoURL)
}

// moves: the request changes where the project is.
func (in projectPatch) moves() bool { return in.TargetID != nil || in.Cwd != nil }

// apply puts the sent fields on p, except the Git address and the sidebar position, which take more
// than setting a field. An error is for the caller: the value isn't valid.
func (in projectPatch) apply(p *protocol.Project) error {
	trimmed := func(to *string, from *string) {
		if from != nil {
			*to = strings.TrimSpace(*from)
		}
	}
	trimmed(&p.Name, in.Name)
	trimmed(&p.Description, in.Description)
	trimmed(&p.TargetID, in.TargetID)
	if in.toCloud() {
		p.TargetID = ""
	}
	trimmed(&p.Cwd, in.Cwd)
	if in.Cwd != nil {
		if err := target.ValidateTargetPath(p.Cwd); err != nil {
			return fmt.Errorf("cwd: %w", err)
		}
	}
	trimmed(&p.DefaultBranch, in.DefaultBranch)
	if in.DefaultBranch != nil && p.DefaultBranch != "" && target.ValidateBranchName(p.DefaultBranch) != nil {
		return errors.New("defaultBranch is not a valid branch name")
	}
	if in.DefaultHarness != nil {
		p.DefaultHarness = *in.DefaultHarness
	}
	trimmed(&p.DefaultModelKey, in.DefaultModelKey)
	trimmed(&p.DefaultRouteID, in.DefaultRouteID)
	if in.SetupScript != nil {
		p.SetupScript = *in.SetupScript
	}
	if in.Instructions != nil {
		p.Instructions = *in.Instructions
	}
	trimmed(&p.Color, in.Color)
	if in.IssuePrefix != nil && strings.TrimSpace(*in.IssuePrefix) != "" {
		prefix, err := db.ValidateIssuePrefix(*in.IssuePrefix)
		if err != nil {
			return err
		}
		p.IssuePrefix = prefix
	}
	if in.Archived != nil {
		p.Archived = *in.Archived
	}
	return nil
}
