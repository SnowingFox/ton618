package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

const (
	OTPCodeTTL           = 10 * time.Minute
	OTPResendCooldown    = 60 * time.Second
	OTPMaxAttempts       = 5
	OTPLockoutThreshold  = 10
	OTPLockoutWindow     = 15 * time.Minute
	otpFailKVPrefix      = "auth:otp:fail:"
	otpLockoutKVPrefix   = "auth:otp:lock:"
)

var (
	ErrInvalidEmail  = errors.New("please enter a valid email address")
	ErrOTPCooldown   = errors.New("please wait before requesting another code")
	ErrOTPInvalid    = errors.New("invalid or expired verification code")
	ErrOTPLockedOut  = errors.New("too many failed attempts; please try again in 15 minutes")
)

// NormalizeEmail validates and lowercases an email address.
func NormalizeEmail(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || len(s) > 254 {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(s)
	if err != nil || !strings.EqualFold(parsed.Address, s) || !strings.Contains(s, "@") {
		return "", ErrInvalidEmail
	}
	_, domain, ok := strings.Cut(s, "@")
	if !ok || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrInvalidEmail
	}
	return s, nil
}

// GenerateOTPCode returns a cryptographically random 6-digit numeric code.
func GenerateOTPCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// HashOTPCode computes a purpose- and email-scoped HMAC-SHA256 digest of a 6-digit code.
func (s *Service) HashOTPCode(email, purpose, code string) string {
	mac := hmac.New(sha256.New, s.csrfKey())
	mac.Write([]byte("galaxia-otp-v1:"))
	mac.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	mac.Write([]byte{0})
	mac.Write([]byte(purpose))
	mac.Write([]byte{0})
	mac.Write([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

// OTPService manages issuing and verifying 6-digit email verification codes.
type OTPService struct {
	db     *db.DB
	auth   *Service
	mailer Mailer
	kv     kv.ValueStore
	now    func() time.Time
}

func NewOTPService(store *db.DB, authSvc *Service, mailer Mailer, values kv.ValueStore) *OTPService {
	return &OTPService{
		db:     store,
		auth:   authSvc,
		mailer: mailer,
		kv:     values,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// SendCode validates email, enforces resend cooldown, persists a hashed 6-digit code, and sends it.
// Returns the raw code ONLY when the mailer is dev_log (for tests); handlers must never return it to clients.
func (o *OTPService) SendCode(ctx context.Context, rawEmail, purpose string) (cooldownSeconds int, err error) {
	email, err := NormalizeEmail(rawEmail)
	if err != nil {
		return 0, err
	}
	if purpose == "" {
		purpose = "signin"
	}
	if o.isLockedOut(ctx, email) {
		return 0, ErrOTPLockedOut
	}
	if lastAt, ok, err := o.db.LastEmailCodeCreatedAt(ctx, email, purpose); err == nil && ok {
		elapsed := o.now().Sub(lastAt)
		if elapsed < OTPResendCooldown {
			rem := int((OTPResendCooldown - elapsed + time.Second - 1) / time.Second)
			if rem < 1 {
				rem = 1
			}
			return rem, ErrOTPCooldown
		}
	}
	code, err := GenerateOTPCode()
	if err != nil {
		return 0, err
	}
	hash := o.auth.HashOTPCode(email, purpose, code)
	if _, err := o.db.CreateEmailVerificationCode(ctx, email, purpose, hash, OTPCodeTTL, OTPMaxAttempts); err != nil {
		return 0, err
	}
	if o.mailer != nil {
		if err := o.mailer.Send(ctx, BuildLoginCodeEmail(email, code)); err != nil {
			return 0, err
		}
	}
	return int(OTPResendCooldown / time.Second), nil
}

// VerifyCode validates a 6-digit code in constant time, enforcing per-code attempt limits and
// cross-code per-email lockout.
func (o *OTPService) VerifyCode(ctx context.Context, rawEmail, purpose, rawCode string) (string, error) {
	email, err := NormalizeEmail(rawEmail)
	if err != nil {
		return "", err
	}
	if purpose == "" {
		purpose = "signin"
	}
	code := strings.TrimSpace(rawCode)
	if len(code) != 6 {
		return "", ErrOTPInvalid
	}
	if o.isLockedOut(ctx, email) {
		return "", ErrOTPLockedOut
	}
	row, err := o.db.GetLatestPendingEmailCode(ctx, email, purpose)
	if errors.Is(err, db.ErrNotFound) {
		// Missing live code does not increment cross-code lockout (prevents third-party DoS).
		return "", ErrOTPInvalid
	}
	if err != nil {
		return "", err
	}
	updated, err := o.db.IncrementEmailCodeAttempt(ctx, row.ID)
	if errors.Is(err, db.ErrNotFound) {
		return "", ErrOTPInvalid
	}
	if err != nil {
		return "", err
	}
	wantHash := o.auth.HashOTPCode(email, purpose, code)
	if subtle.ConstantTimeCompare([]byte(updated.CodeHash), []byte(wantHash)) != 1 {
		o.recordFailure(ctx, email)
		return "", ErrOTPInvalid
	}
	ok, err := o.db.ConsumeEmailVerificationCode(ctx, row.ID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrOTPInvalid
	}
	o.clearFailures(ctx, email)
	return email, nil
}

func (o *OTPService) isLockedOut(ctx context.Context, email string) bool {
	if o.kv == nil {
		return false
	}
	_, locked, _ := o.kv.GetValue(ctx, otpLockoutKVPrefix+email)
	return locked
}

func (o *OTPService) recordFailure(ctx context.Context, email string) {
	if o.kv == nil {
		return
	}
	key := otpFailKVPrefix + email
	count := 1
	if raw, ok, err := o.kv.GetValue(ctx, key); err == nil && ok {
		var prev int
		if _, scanErr := fmt.Sscanf(string(raw), "%d", &prev); scanErr == nil && prev > 0 {
			count = prev + 1
		}
	}
	_ = o.kv.SetValue(ctx, key, []byte(fmt.Sprintf("%d", count)), OTPLockoutWindow)
	if count >= OTPLockoutThreshold {
		_ = o.kv.SetValue(ctx, otpLockoutKVPrefix+email, []byte("1"), OTPLockoutWindow)
	}
}

func (o *OTPService) clearFailures(ctx context.Context, email string) {
	if o.kv == nil {
		return
	}
	_ = o.kv.DeleteValue(ctx, otpFailKVPrefix+email)
	_ = o.kv.DeleteValue(ctx, otpLockoutKVPrefix+email)
}
