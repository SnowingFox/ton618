package db

// SecretSealer seals secrets the db layer stores at rest (grants.SecretBox satisfies it).
// The additional data binds a sealed value to its row and field, so a value copied to another
// row or column does not open.
type SecretSealer interface {
	Seal(plaintext, aad []byte) ([]byte, error)
	Open(sealed, aad []byte) ([]byte, error)
}

// SetSecretSealer turns on sealing at rest. Call it once at startup, before the server
// serves requests. Without a sealer, secrets are stored and read as plaintext.
func (d *DB) SetSecretSealer(s SecretSealer) { d.sealer = s }

// secretSealer returns the configured sealer, or nil when sealing is off.
func (d *DB) secretSealer() SecretSealer {
	if d == nil {
		return nil
	}
	return d.sealer
}
