package db

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Keyset paging for the panel Issues list (TON-338): "Show more" continues after the last row
// already shown, keyed by the list order (created_at DESC, number DESC, id ASC). An insert or a
// removal above that row never shifts the next page, unlike an offset, so no row is skipped or
// repeated.

// IssueCursor is the order key of the last row of a page.
type IssueCursor struct {
	CreatedAt time.Time
	Number    int
	ID        string
}

// EncodeIssueCursor encodes c as an opaque URL-safe token.
func EncodeIssueCursor(c IssueCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.Itoa(c.Number) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeIssueCursor parses a token from EncodeIssueCursor.
func DecodeIssueCursor(token string) (IssueCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return IssueCursor{}, fmt.Errorf("invalid cursor")
	}
	parts := strings.SplitN(string(raw), "|", 3)
	if len(parts) != 3 || !validCursorID(parts[2]) {
		return IssueCursor{}, fmt.Errorf("invalid cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return IssueCursor{}, fmt.Errorf("invalid cursor")
	}
	// issues.number is an INTEGER: a number outside int32 can't name a row and the driver
	// can't encode it, so it is a malformed cursor (400), not a database error.
	n, err := strconv.ParseInt(parts[1], 10, 32)
	if err != nil {
		return IssueCursor{}, fmt.Errorf("invalid cursor")
	}
	return IssueCursor{CreatedAt: at, Number: int(n), ID: parts[2]}, nil
}

// issueAfterCursorSQL matches rows that sort after c in the list order.
func issueAfterCursorSQL(addArg func(any) string, c IssueCursor) string {
	at, n, id := addArg(c.CreatedAt), addArg(c.Number), addArg(c.ID)
	return fmt.Sprintf(`(i.created_at < %[1]s OR (i.created_at = %[1]s AND (i.number < %[2]s OR (i.number = %[2]s AND i.id > %[3]s))))`, at, n, id)
}

// likeContains is a LIKE pattern matching s literally anywhere: %, _ and the escape character
// \ are escaped, so a search for "90%" or "stage_2" matches only those characters.
func likeContains(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// CursorOf is the order key of iss, for the page that ends with it.
func CursorOf(iss protocol.Issue) (IssueCursor, bool) {
	at, err := time.Parse(time.RFC3339Nano, iss.CreatedAt)
	if err != nil || iss.ID == "" {
		return IssueCursor{}, false
	}
	return IssueCursor{CreatedAt: at, Number: iss.Number, ID: iss.ID}, true
}

// validCursorID accepts the printable ids issues use (UUIDs and seeded test ids), so a forged
// cursor can never carry bytes PostgreSQL rejects in text (a NUL is SQLSTATE 22021).
func validCursorID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return false
		}
	}
	return true
}
