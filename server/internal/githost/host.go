package githost

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Host is one entry of the Registry (TON-505): everything ton618 asks a Git host, or says about it. Whoever needs to know
// something about a host asks its entry, and nobody else tells hosts apart. A server can register more of them.
//
// A host that can't be asked is an error, never missing access. It answers for the person in the request and for nobody
// else: no other account ever stands in.
type Host interface {
	// ID names it in TON618_CODE_PROVIDER, and wherever the page tells one host from another.
	ID() string
	// Match reports whether this entry is for ref.
	Match(ref RepoRef) bool
	// About is what people read about it. For the zero RepoRef it is about the host as a whole.
	About(ref RepoRef) Integration
	// Can says what works with it.
	Can(ref RepoRef) Capabilities
	// Access is what a person can do with a repository, with their credential when they can use it. Without a TurnID nothing
	// ends what it hands out, so that has to end by itself.
	Access(ctx context.Context, in AccessRequest) (Access, error)
	// Account is the person's account on the host, as it is stored: the host isn't asked. The zero value is no account, one
	// with a Login that isn't Connected has to be connected again. The zero RepoRef asks about the host as a whole.
	Account(ctx context.Context, auth AuthContext, ref RepoRef) (Account, error)
	// Provider reads repositories and change requests for the person, and returns ref with the kind of the host.
	// ErrHostUnsupported when it has none.
	Provider(ctx context.Context, auth AuthContext, ref RepoRef) (RepoRef, Provider, error)
}

// What a Host may do beyond that.
type (
	// TurnHost hands settings to the git of one turn, for example a ticket that ends with it. A side thread gets none.
	TurnHost interface {
		TurnGit(ctx context.Context, in TurnRequest) (GitSettings, error)
		// TurnEnded comes once after every turn that TurnGit or Access may have been asked for, also when it never started.
		TurnEnded(ctx context.Context, turnID string)
	}
	// PushHost decides whether ton618 may push by itself now. A host without it always says yes.
	PushHost interface {
		// MayPush returns nil for yes, and a *WaitsForPerson when only the person can push. Any other error: it can't be asked.
		MayPush(ctx context.Context, in PushQuestion) error
	}
	// DetectHost says more about an address than Access does.
	DetectHost interface {
		Detect(ctx context.Context, auth AuthContext, ref RepoRef, probe bool) (DetectResult, error)
	}
	// LoginHost has a login that git can use on the host itself. The others are asked about an address with Access.
	LoginHost interface {
		// Login is the login the person has, whatever it reaches. The zero value is none.
		Login(ctx context.Context, auth AuthContext, ref RepoRef) (Login, error)
	}
)

// Capabilities says what works with a host.
type Capabilities struct {
	// AppGrants: the grants of the GitHub connector can forbid a workspace or a thread the repository.
	AppGrants bool
	// RepoToken: a token reaches only the one repository it was made for.
	RepoToken bool
	// TokenTravels: the credential may be given to git in a sandbox or on a shared computer.
	TokenTravels bool
	// Snapshots: a prebuilt snapshot may hold its code.
	Snapshots bool
	// ServerPush: this server may push with the person's credential.
	ServerPush bool
	// WatchPulls: ton618 watches its pull requests and tells threads about them.
	WatchPulls bool
	// LocalCLI: the host's own program can stand in on the person's own computer (gh).
	LocalCLI bool
	// NeedsPerson: it serves a turn only when a person is confirmed to have caused it. What others wrote then comes into a
	// person's turn only when they take it in themselves (turn.HostNeedsPerson).
	NeedsPerson bool
	// CheckFirst: a project in the cloud is only made for somebody who can use its repository.
	CheckFirst bool
}

// Integration is what people read about a host: its name, where they connect it, what is missing, and the button for it.
type Integration struct {
	// Name is how sentences call it. YourName is for somebody who reads about their own account ("" = Name).
	Name, YourName string
	// Account is what it calls an account: "GitHub account", "account on git.example.com".
	Account string
	// Page says in words where people connect it.
	Page string
	// Fix is the protocol.CheckoutFix* that connects it, and Button what its button shows and opens.
	Fix    string
	Button protocol.FixButton
	// App is the app that has to be installed there, "" = none.
	App string
	// Tokens: people save a token here instead of signing in.
	Tokens bool
	// Codes are the error codes of the API for it. The empty ones have a general code.
	Codes ErrorCodes
	// Audit begins the names of its entries in the audit log.
	Audit string
	// PushNote is what an agent has to know before it pushes there, "" = nothing special.
	PushNote string
	// Words says what is missing in the host's own words. nil, or an empty message: the usual sentence.
	Words func(a Access, person, account string, you bool) (message, fix string)
}

// ErrorCodes are codes that clients know.
type ErrorCodes struct {
	NotConnected string // no account, or one that isn't accepted any more
	NoAccess     string // everything else
	NoRepository string // the account doesn't reach the repository
	Refused      string // for requests other than git's, whatever the reason ("" = as for git)
	Failed       string // the host gave no usable answer
	NoToken      string // somebody saves a token for a host that has a connection of its own
}

// AccessState says what a person can do with a repository.
type AccessState string

const (
	AccessOK            AccessState = "ok"             // Token is set
	AccessPublic        AccessState = "public"         // anyone can clone it, without a token; no push
	AccessNotConnected  AccessState = "not_connected"  // connect the account
	AccessReconnect     AccessState = "reconnect"      // the connection expired or was revoked
	AccessAppMissing    AccessState = "app_missing"    // GitHub: the App isn't on the owner's account
	AccessAppRequested  AccessState = "app_requested"  // GitHub: the person asked its owner to install the App
	AccessAppSuspended  AccessState = "app_suspended"  // GitHub: it is, but suspended
	AccessNotIncluded   AccessState = "not_included"   // GitHub: it is, for other repositories
	AccessNone          AccessState = "no_access"      // the account can't reach it
	AccessReadOnly      AccessState = "read_only"      // the account, or the App for it, may read it only
	AccessNotForShared  AccessState = "not_for_shared" // the token may not leave the person's own computer
	AccessPersonLeft    AccessState = "person_left"    // they aren't a member of the workspace any more
	AccessNotConfigured AccessState = "not_configured" // this server can't work with the host
)

// AccessRequest asks for one person's access to one repository. AuthContext.ForSandbox: the credential goes to a computer
// that isn't the person's own.
type AccessRequest struct {
	AuthContext
	Ref   RepoRef
	Cloud bool // that computer is a sandbox or a cloud machine: it reaches this server at TON618_CLOUD_SERVER_URL
	// API: only the host's API is used. The answer holds no token.
	API bool
	// Refused is a token git was refused with ("" = none): it isn't handed out again. AccountID is the account that work
	// started as (0 = it starts now): it never goes on as another one.
	Refused   string
	AccountID int64
}

// Answer begins the answer to in.
func (in AccessRequest) Answer() Access {
	return Access{Ref: in.Ref, PersonID: in.ActingUserID, Certain: true}
}

// Access is the answer. Token is for git, and set only for AccessOK.
type Access struct {
	State     AccessState
	PersonID  string
	Login     string // the account on the Git host
	AccountID int64  // its number there, 0 = it has none
	// GitHub is the person on GitHub's API, limited to this repository (nobody when it is only public). nil when they
	// can't use it, and for every other host.
	GitHub    *githubapp.Person
	Ref       RepoRef
	Username  string
	Token     string
	ExpiresAt time.Time
	// Certain is false when the Git host doesn't say why it refused (githubapp.RepoAccess).
	Certain   bool
	ManageURL string
	// Through is the https address that git really talks to for a clone or fetch, "" = the repository's own. In the cloud it
	// may also be on this server's own TON618_CLOUD_SERVER_URL, when that is http. Token is for it alone. OnDemand: a clone in the cloud leaves out the contents of files until git needs them. NoLFS: large files can't
	// be had that way.
	Through         string
	OnDemand, NoLFS bool
	// About is what people read about the host. The Registry fills it in.
	About Integration
}

// Usable reports whether the repository can be read with (or, when public, without) the token.
func (a Access) Usable() bool { return a.State == AccessOK || a.State == AccessPublic }

// AccessError is a request that failed because the person has no access.
type AccessError struct{ Access Access }

func (e *AccessError) Error() string { return "no access to the repository: " + string(e.Access.State) }
func (e *AccessError) Unwrap() error { return ErrAuthRequired }

// Account is a person's account on a host.
type Account struct {
	Login       string
	Name, Email string // for commits, "" = not known
	ID          int64
	// Connected: git can sign in with it on a computer that isn't the person's own.
	Connected bool
	// Version changes with the account and its token: what was read with an earlier one isn't shown any more.
	Version string
}

// Login is a login for git over https.
type Login struct {
	Username, Secret string
	Account          string
	// ForShared: it may be used on a computer that isn't the person's own.
	ForShared bool
	Kind      HostKind
}

// GitSettings are what a Git host hands to git for one turn. They never reach the person's own computer.
type GitSettings struct {
	// Config are git config keys and values, in their order. A command line shows them to nobody, but the agent can read
	// them: secrets belong in Env.
	Config [][2]string
	// Env are variables for a credential helper. A host whose tickets have a prefix adds it to the list of hidden tokens.
	Env map[string]string
}

// String keeps the values out of logs and errors.
func (s GitSettings) String() string {
	return fmt.Sprintf("%d git settings, %d variables", len(s.Config), len(s.Env))
}

// TurnRequest asks a TurnHost for the settings of one turn.
type TurnRequest struct {
	AuthContext
	Ref      RepoRef
	ThreadID string
	Cloud    bool // a sandbox or a cloud machine, else a computer that others use too
}

// PushBy is who a push would happen for. "The person" includes an agent in a turn that they are confirmed to have caused, and an
// agent on their own computer that calls with their sign-in and doesn't say that it is one.
type PushBy string

const (
	PushByNobody   PushBy = "nobody"  // ton618 itself: an idle sandbox, the last save before its date
	PushByOwnTurn  PushBy = "turn"    // the end of a turn that the person is confirmed to have caused
	PushByRequest  PushBy = "request" // the person asked for it just now
	PushBySomebody PushBy = "other"   // somebody else, or nobody knows who
)

// PushQuestion asks whether ton618 may push the work of a thread. AuthContext names the person whose account it would use.
type PushQuestion struct {
	AuthContext
	Ref      RepoRef
	ThreadID string
	By       PushBy
}

// WaitsForPerson: only the person can push. Reason is for them, and the same as long as nothing changes for them.
type WaitsForPerson struct{ Reason string }

func (e *WaitsForPerson) Error() string { return e.Reason }

// asker asks a host for a repository the way git does (Registry.Ask).
type asker func(ctx context.Context, ref RepoRef, username, secret string) error
