package protocol

// What is full when a sandbox may not run now (CheckoutPlace, TON-424).
const (
	CloudPlacePerson    = "person"
	CloudPlaceWorkspace = "workspace"
	CloudPlaceService   = "service"
	CloudPlaceCredits   = "credits" // no room is missing, but money (TON-621)
	CloudPlaceMemory    = "memory"
	CloudPlaceCount     = "count"
)
