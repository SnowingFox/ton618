package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

// decodeText is decodeJSON for what is kept to be read, an issue or a memory for example. What an agent writes there has no
// tokens; a person's text stays as it is. Not for requests that hand over a key on purpose.
func decodeText[T any](r *http.Request, dst *T) error {
	if err := decodeJSON(r, dst); err != nil {
		return err
	}
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn || strings.TrimSpace(r.Header.Get(ActingThreadHeader)) != "" {
		*dst = hiddentoken.In(*dst)
	}
	return nil
}
