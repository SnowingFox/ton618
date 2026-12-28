package protocol

// CloudServiceOpenConfig is the endpoint of a service that speaks the open provider protocol
// (docs/cloud/PROVIDER-PROTOCOL.md).
type CloudServiceOpenConfig struct {
	URL   string `json:"url"`             // up to /v1, without it
	Image string `json:"image,omitempty"` // base image of new sandboxes ("" = the provider's own)
}
