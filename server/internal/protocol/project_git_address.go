package protocol

// What a check of a project's Git address found (ProjectGitCheck.Status).
const (
	GitCheckOK            = "ok"
	GitCheckNoRemote      = "no_remote"      // the folder has no origin, or the address was cleared
	GitCheckNotCloneable  = "not_cloneable"  // a local path, file:// or plain http
	GitCheckDeviceOffline = "device_offline" // the folder's device can't be asked
	GitCheckNoAccess      = "no_access"      // the person's own account doesn't reach it
	GitCheckNoAnswer      = "no_answer"      // the Git host couldn't be asked: says nothing about access
)

// ProjectGitCheck says whether the cloud could clone a repository for the person who asks (TON-368).
type ProjectGitCheck struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	// Message is for the person: what is missing and what to do.
	Message string `json:"message"`
	// Fix is a CheckoutFix* the person can do about it ("" = nothing but checking again).
	Fix string `json:"fix,omitempty"`
	// Note is something else to know after a change of the address.
	Note string `json:"note,omitempty"`
}

// ProjectGitAddress is GET /api/projects/{id}/git-address.
type ProjectGitAddress struct {
	// Address is the saved one (Project.RepoURL).
	Address string `json:"address"`
	// Detected is the origin of the project's folder when that isn't the saved address. It is never
	// saved without a person.
	Detected string `json:"detected,omitempty"`
	// Check is about Address, or about the folder's origin while nothing is saved.
	Check ProjectGitCheck `json:"check"`
	// CanEdit: the caller may change the address.
	CanEdit bool `json:"canEdit"`
}
