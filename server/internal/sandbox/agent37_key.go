package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// A key of another Agent37 workspace finds none of our sandboxes, and each of them would look deleted. So the service
// remembers a mark of the key that its sandboxes were made with, never the key.

type agent37Stored struct {
	KeyMark string `json:"keyMark,omitempty"`
}

func keyMark(key string) string {
	sum := sha256.Sum256([]byte("ton618 agent37 key\x00" + key))
	return hex.EncodeToString(sum[:6])
}

// agent37KeyMark is what the service row has to remember: the mark of the present key, or that of the former one as long
// as there are sandboxes from then.
func (s *Service) agent37KeyMark(ctx context.Context) (json.RawMessage, error) {
	now := agent37Stored{KeyMark: keyMark(s.cfg.EnvAgent37.APIKey)}
	switch cur, err := s.db.GetCloudService(ctx, EnvAgent37ServiceID); {
	case errors.Is(err, db.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		var was agent37Stored
		_ = json.Unmarshal(cur.Config, &was)
		if was.KeyMark == "" || was == now {
			break
		}
		rows, err := s.db.ListLiveCloudSandboxes(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.ServiceID == EnvAgent37ServiceID && r.ProviderRef != "" {
				now = was
				break
			}
		}
	}
	return json.Marshal(now)
}

// Agent37KeyChanged reports whether the service has sandboxes that were made with another key.
func Agent37KeyChanged(row db.CloudServiceRow, key string) bool {
	var was agent37Stored
	_ = json.Unmarshal(row.Config, &was)
	return was.KeyMark != "" && was.KeyMark != keyMark(key)
}
