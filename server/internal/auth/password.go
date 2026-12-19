package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// Username + password sign-in (TON-189, GALAXIA_PASSWORD_SIGNIN). A testing convenience for
// self-hosted servers that have no other way to sign several people in; off by default and
// never on the public hosted server. Accounts are created on the server host only
// (`galaxia-server password-user`), never by sign-up.

const (
	PasswordMinLength = 10
	PasswordMaxLength = 256

	// Failed sign-ins: an account (by the login typed, whether or not it exists) locks for
	// PasswordLockoutWindow after PasswordLockoutThreshold failures; one client address may try
	// PasswordIPLimit times per PasswordLockoutWindow across all accounts.
	PasswordLockoutThreshold = 8
	PasswordLockoutWindow    = 15 * time.Minute
	PasswordIPLimit          = 40

	pwFailKVPrefix = "auth:pw:fail:"
	pwLockKVPrefix = "auth:pw:lock:"
	pwIPKVPrefix   = "auth:pw:ip:"
)

// argon2id parameters (RFC 9106 second recommendation, with 64 MiB memory).
const (
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

var (
	// ErrBadCredentials is the only answer to a failed sign-in: unknown user, wrong password,
	// disabled account and an account outside the allowlist all look the same.
	ErrBadCredentials    = errors.New("incorrect username or password")
	ErrPasswordLockedOut = errors.New("too many failed attempts; try again in 15 minutes")
	ErrPasswordTooShort  = fmt.Errorf("the password needs at least %d characters", PasswordMinLength)
	ErrPasswordTooLong   = fmt.Errorf("the password can have at most %d characters", PasswordMaxLength)
	ErrInvalidUsername   = errors.New("a username is 2-64 characters: letters, digits, '.', '_' or '-'")
	errMalformedHash     = errors.New("malformed password hash")
)

// HashPassword returns an argon2id PHC string ($argon2id$v=19$m=…,t=…,p=…$salt$key).
func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches the PHC hash (constant-time compare).
func VerifyPassword(hash, password string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errMalformedHash
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 || m > 1<<20 || t > 16 {
		return false, errMalformedHash
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false, errMalformedHash
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, errMalformedHash
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash is compared against when the login matches no account, so an unknown username
// costs the same time as a wrong password.
var dummyHash = func() string {
	h, _ := HashPassword("galaxia-no-such-account-placeholder")
	return h
}()

// ValidatePassword checks the length rules for a new password.
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < PasswordMinLength:
		return ErrPasswordTooShort
	case len(password) > PasswordMaxLength:
		return ErrPasswordTooLong
	}
	return nil
}

// NormalizeUsername validates a username and returns it lowercased.
func NormalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if len(u) < 2 || len(u) > 64 {
		return "", ErrInvalidUsername
	}
	for _, c := range u {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return "", ErrInvalidUsername
		}
	}
	return u, nil
}

// GeneratePassword returns a random password of n characters from an unambiguous alphabet
// (no 0/O, 1/l/I), for accounts created without a typed password.
func GeneratePassword(n int) (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	if n < PasswordMinLength {
		n = PasswordMinLength
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		x, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[x.Int64()])
	}
	return b.String(), nil
}

// PasswordStore is the database side of password sign-in.
type PasswordStore interface {
	GetPasswordAccountByLogin(ctx context.Context, login string) (db.PasswordAccount, error)
	GetPasswordAccount(ctx context.Context, userID string) (db.PasswordAccount, error)
	SetPasswordHash(ctx context.Context, userID, hash string) error
}

// PasswordService signs people in with a username (or email) and password.
type PasswordService struct {
	store     PasswordStore
	values    kv.ValueStore
	counters  kv.Store
	allowlist map[string]bool // lowercased usernames; empty = every enabled account
}

// NewPasswordService builds the service. allowlist (GALAXIA_PASSWORD_ALLOWLIST) limits sign-in
// to those usernames when non-empty. values holds lockouts; counters the per-address limit
// (either may be nil in tests: no limiting).
func NewPasswordService(store PasswordStore, values kv.ValueStore, counters kv.Store, allowlist []string) *PasswordService {
	al := map[string]bool{}
	for _, u := range allowlist {
		if u = strings.ToLower(strings.TrimSpace(u)); u != "" {
			al[u] = true
		}
	}
	return &PasswordService{store: store, values: values, counters: counters, allowlist: al}
}

// Allowed reports whether username may sign in under the allowlist.
func (p *PasswordService) Allowed(username string) bool {
	return len(p.allowlist) == 0 || p.allowlist[strings.ToLower(strings.TrimSpace(username))]
}

// Authenticate checks login + password and returns the user id. Every failure is
// ErrBadCredentials (or ErrPasswordLockedOut once the account or address is over its limit).
func (p *PasswordService) Authenticate(ctx context.Context, login, password, clientAddr string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(login))
	if key == "" || password == "" || len(key) > 254 || len(password) > PasswordMaxLength {
		return "", ErrBadCredentials
	}
	if p.overIPLimit(ctx, clientAddr) || p.locked(ctx, key) {
		return "", ErrPasswordLockedOut
	}
	acct, err := p.store.GetPasswordAccountByLogin(ctx, key)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return "", err
	}
	hash := dummyHash
	if err == nil {
		hash = acct.PasswordHash
	}
	ok, verr := VerifyPassword(hash, password)
	if err != nil || verr != nil || !ok || acct.DisabledAt != nil || !p.Allowed(acct.Username) {
		p.recordFailure(ctx, key)
		return "", ErrBadCredentials
	}
	p.clearFailures(ctx, key)
	return acct.UserID, nil
}

// ChangePassword replaces userID's password after checking the current one.
func (p *PasswordService) ChangePassword(ctx context.Context, userID, current, next string) error {
	acct, err := p.store.GetPasswordAccount(ctx, userID)
	if err != nil {
		return err
	}
	lockKey := "user:" + userID
	if p.locked(ctx, lockKey) {
		return ErrPasswordLockedOut
	}
	if ok, err := VerifyPassword(acct.PasswordHash, current); err != nil || !ok {
		p.recordFailure(ctx, lockKey)
		return ErrBadCredentials
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	p.clearFailures(ctx, lockKey)
	return p.store.SetPasswordHash(ctx, userID, hash)
}

func (p *PasswordService) overIPLimit(ctx context.Context, addr string) bool {
	if p.counters == nil || addr == "" {
		return false
	}
	window := time.Now().Unix() / int64(PasswordLockoutWindow/time.Second)
	n, err := p.counters.Incr(ctx, pwIPKVPrefix+addr+":"+strconv.FormatInt(window, 10), PasswordLockoutWindow)
	return err == nil && n > PasswordIPLimit
}

func (p *PasswordService) locked(ctx context.Context, key string) bool {
	if p.values == nil {
		return false
	}
	_, locked, _ := p.values.GetValue(ctx, pwLockKVPrefix+key)
	return locked
}

func (p *PasswordService) recordFailure(ctx context.Context, key string) {
	if p.values == nil {
		return
	}
	count := 1
	if raw, ok, err := p.values.GetValue(ctx, pwFailKVPrefix+key); err == nil && ok {
		if prev, err := strconv.Atoi(string(raw)); err == nil && prev > 0 {
			count = prev + 1
		}
	}
	_ = p.values.SetValue(ctx, pwFailKVPrefix+key, []byte(strconv.Itoa(count)), PasswordLockoutWindow)
	if count >= PasswordLockoutThreshold {
		_ = p.values.SetValue(ctx, pwLockKVPrefix+key, []byte("1"), PasswordLockoutWindow)
	}
}

func (p *PasswordService) clearFailures(ctx context.Context, key string) {
	if p.values == nil {
		return
	}
	_ = p.values.DeleteValue(ctx, pwFailKVPrefix+key)
	_ = p.values.DeleteValue(ctx, pwLockKVPrefix+key)
}
