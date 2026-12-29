package protocol

// Why a turn in Cloud was stopped, beside CloudErrOutOfCredits: a spending cap was passed by far (TON-626). Billing and WorkPause
// use the same codes.
const (
	CloudErrMemberCap       = "member_cap"
	CloudErrOrganizationCap = "organization_cap"
)

// What is full when a sandbox may not run now (CheckoutPlace, TON-424).
const (
	CloudPlacePerson    = "person"
	CloudPlaceWorkspace = "workspace"
	CloudPlaceService   = "service"
	CloudPlaceCredits   = "credits" // no room is missing, but money (TON-621)
	CloudPlaceMemory    = "memory"
	CloudPlaceCount     = "count"
)
