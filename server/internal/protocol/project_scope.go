package protocol

// Who a project is for (TON-408). Project.OnlyUserID carries it.
const (
	ProjectPersonal  = "personal"
	ProjectWorkspace = "workspace"
)

// MemberProject is all that a workspace admin learns about somebody else's personal project. It is not
// a Project, so that nothing of one gets into it by accident: no path, thread, issue or variable.
type MemberProject struct {
	// ID only tells rows apart: by it the project is 404 for everybody but its person.
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Person ProjectPerson `json:"person"`
	// RepoURL is the saved Git address without credentials, "" for a folder.
	RepoURL string `json:"repoUrl,omitempty"`
	// Machine is the name of the computer it is on, "" when it is on none.
	Machine    string `json:"machine,omitempty"`
	LastUsedAt string `json:"lastUsedAt"`
}

// ProjectPerson is the member a personal project belongs to.
type ProjectPerson struct {
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl,omitempty"`
}
