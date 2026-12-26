package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// PreviewPass names the person a restricted preview was opened for (TON-511). It stands in the address of the preview's
// page, so it is sealed: the page can use it for its own requests and learns nothing about the person.
type PreviewPass struct {
	UserID     string    `json:"u,omitempty"`
	SessionSID string    `json:"s,omitempty"`
	Local      bool      `json:"l,omitempty"` // the local owner, who has no session
	Expires    time.Time `json:"e"`
}

// SealPreviewPass returns pass as URL-safe text that only opens for previewID on this server.
func (s *Service) SealPreviewPass(previewID string, pass PreviewPass) (string, error) {
	aead, err := s.previewPassAEAD()
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(pass)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, []byte(previewID))), nil
}

// OpenPreviewPass reads a pass of previewID. It fails for another preview, a changed text and one that has expired.
// Whether the person is still signed in and may open the preview is for the caller to ask.
func (s *Service) OpenPreviewPass(previewID, text string) (PreviewPass, error) {
	aead, err := s.previewPassAEAD()
	if err != nil {
		return PreviewPass{}, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(raw) < aead.NonceSize() {
		return PreviewPass{}, errors.Join(ErrInvalidToken, err)
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(previewID))
	if err != nil {
		return PreviewPass{}, ErrInvalidToken
	}
	var pass PreviewPass
	if err := json.Unmarshal(plain, &pass); err != nil {
		return PreviewPass{}, ErrInvalidToken
	}
	if !s.now().Before(pass.Expires) {
		return PreviewPass{}, ErrExpired
	}
	return pass, nil
}

func (s *Service) previewPassAEAD() (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, s.csrfKey())
	mac.Write([]byte("ton618-preview-pass-v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
