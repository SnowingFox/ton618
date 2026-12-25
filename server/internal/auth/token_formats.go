package auth

import "github.com/SnowingFox/ton618/server/internal/hiddentoken"

// Every secret of NewSecret looks the same after its prefix. The local secret can be written by hand (ReadLocalSecret).
func init() {
	for _, prefix := range []string{APIKeyPrefix, NodeTokenPrefix, TurnTokenPrefix, SessionPrefix} {
		hiddentoken.Add(hiddentoken.Format{Prefix: prefix, Chars: hiddentoken.AlphaNumeric, Min: secretBase62Len})
	}
	hiddentoken.Add(hiddentoken.Format{Prefix: LocalSecretPrefix, Chars: hiddentoken.URLSafe, Min: localSecretMin})
}
