package auth

import "github.com/SnowingFox/ton618/server/internal/hiddentoken"

func init() {
	for _, prefix := range []string{APIKeyPrefix, NodeTokenPrefix, TurnTokenPrefix, SessionPrefix} {
		hiddentoken.Add(hiddentoken.Format{Prefix: prefix, Chars: hiddentoken.AlphaNumeric, Min: hiddentoken.CutOff})
	}
	hiddentoken.Add(hiddentoken.Format{Prefix: LocalSecretPrefix, Chars: hiddentoken.URLSafe, Min: hiddentoken.CutOff}) // it can be written by hand (ReadLocalSecret)
}
