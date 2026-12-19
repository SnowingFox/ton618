package auth

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// MailMessage is a transactional email (OTP sign-in code or workspace invitation).
type MailMessage struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// Mailer sends transactional emails.
type Mailer interface {
	Send(ctx context.Context, msg MailMessage) error
	ProviderName() string
}

var (
	ErrEmailRateLimited = errors.New("email rate limit exceeded")
	ErrEmailValidation  = errors.New("invalid email address")
)

// NewMailer constructs the configured transactional email sender (cf_email | resend | smtp | dev_log).
func NewMailer(cfg config.EmailConfig) Mailer {
	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = "noreply@ton618.ai-skills.sh"
	}
	fromName := strings.TrimSpace(cfg.FromName)
	if fromName == "" {
		fromName = "Galaxia"
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "cf_email":
		if cfg.CFAccountID != "" && cfg.CFAPIToken != "" {
			return &cfEmailMailer{
				accountID: cfg.CFAccountID,
				apiToken:  cfg.CFAPIToken,
				from:      from,
				fromName:  fromName,
				client:    &http.Client{Timeout: 15 * time.Second},
			}
		}
	case "resend":
		if cfg.ResendKey != "" {
			return &resendMailer{
				apiKey:   cfg.ResendKey,
				from:     from,
				fromName: fromName,
				client:   &http.Client{Timeout: 15 * time.Second},
			}
		}
	case "smtp":
		if cfg.SMTPHost != "" {
			port := cfg.SMTPPort
			if port <= 0 {
				port = 587
			}
			return &smtpMailer{
				host:     cfg.SMTPHost,
				port:     port,
				user:     cfg.SMTPUser,
				pass:     cfg.SMTPPass,
				useTLS:   cfg.SMTPTLS,
				from:     from,
				fromName: fromName,
			}
		}
	}
	return &devLogMailer{from: from, fromName: fromName, logContent: cfg.LogContent}
}

// --- Cloudflare Email Service REST API ---

type cfEmailMailer struct {
	accountID string
	apiToken  string
	from      string
	fromName  string
	client    *http.Client
}

func (m *cfEmailMailer) ProviderName() string { return "cf_email" }

func (m *cfEmailMailer) Send(ctx context.Context, msg MailMessage) error {
	endpoint := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/email/sending/send", url.PathEscape(m.accountID))
	payload := map[string]any{
		"from": map[string]string{
			"address": m.from,
			"name":    m.fromName,
		},
		"to":      msg.To,
		"subject": msg.Subject,
		"text":    msg.Text,
		"html":    msg.HTML,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.apiToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare email send: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var reply struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result *struct {
			PermanentBounces []string `json:"permanent_bounces"`
			Suppressed       []string `json:"suppressed"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &reply)
	if resp.StatusCode == http.StatusTooManyRequests {
		return ErrEmailRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !reply.Success {
		if len(reply.Errors) > 0 {
			switch reply.Errors[0].Code {
			case 10004:
				return ErrEmailRateLimited
			case 10202:
				return ErrEmailValidation
			}
			return fmt.Errorf("cloudflare email error %d: %s", reply.Errors[0].Code, reply.Errors[0].Message)
		}
		return fmt.Errorf("cloudflare email status %d", resp.StatusCode)
	}
	if reply.Result != nil && (len(reply.Result.PermanentBounces) > 0 || len(reply.Result.Suppressed) > 0) {
		return ErrEmailValidation
	}
	return nil
}

// --- Resend ---

type resendMailer struct {
	apiKey   string
	from     string
	fromName string
	client   *http.Client
}

func (m *resendMailer) ProviderName() string { return "resend" }

func (m *resendMailer) Send(ctx context.Context, msg MailMessage) error {
	payload := map[string]any{
		"from":    fmt.Sprintf("%s <%s>", m.fromName, m.from),
		"to":      []string{msg.To},
		"subject": msg.Subject,
		"text":    msg.Text,
		"html":    msg.HTML,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("resend email send: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return ErrEmailRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("resend status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// --- SMTP ---

type smtpMailer struct {
	host     string
	port     int
	user     string
	pass     string
	useTLS   bool
	from     string
	fromName string
}

func (m *smtpMailer) ProviderName() string { return "smtp" }

func (m *smtpMailer) Send(_ context.Context, msg MailMessage) error {
	addr := fmt.Sprintf("%s:%d", m.host, m.port)
	var authObj smtp.Auth
	if m.user != "" {
		authObj = smtp.PlainAuth("", m.user, m.pass, m.host)
	}
	headers := fmt.Sprintf(
		"From: %s <%s>\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s",
		m.fromName, m.from, msg.To, msg.Subject, msg.HTML,
	)
	if m.port == 465 && m.useTLS {
		conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return fmt.Errorf("smtp tls dial: %w", err)
		}
		client, err := smtp.NewClient(conn, m.host)
		if err != nil {
			_ = conn.Close()
			return err
		}
		defer client.Close()
		if authObj != nil {
			if err := client.Auth(authObj); err != nil {
				return err
			}
		}
		if err := client.Mail(m.from); err != nil {
			return err
		}
		if err := client.Rcpt(msg.To); err != nil {
			return err
		}
		w, err := client.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(headers)); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return client.Quit()
	}
	return smtp.SendMail(addr, authObj, m.from, []string{msg.To}, []byte(headers))
}

// --- Dev log fallback ---

// devLogMailer prints mail to the server log instead of sending it. It prints the subject and
// body (which carry sign-in codes) only when logContent is set, i.e. on a developer's own
// server (config.Config.LocalDevServer); anywhere else it logs that a message was dropped.
type devLogMailer struct {
	from       string
	fromName   string
	logContent bool
	logf       func(format string, args ...any) // log.Printf; tests capture it
}

func (m *devLogMailer) ProviderName() string { return "dev_log" }

func (m *devLogMailer) Send(_ context.Context, msg MailMessage) error {
	logf := m.logf
	if logf == nil {
		logf = log.Printf
	}
	if !m.logContent {
		logf("[auth/mailer:dev_log] dropped a message to %s: no mail provider configured, and dev_log never logs message content outside local development", msg.To)
		return nil
	}
	logf("[auth/mailer:dev_log] From=%s <%s> To=%s Subject=%q\n%s", m.fromName, m.from, msg.To, msg.Subject, msg.Text)
	return nil
}

// BuildLoginCodeEmail renders a clean Galaxia monochrome 6-digit login code email.
func BuildLoginCodeEmail(to, code string) MailMessage {
	subject := fmt.Sprintf("%s is your Galaxia sign-in code", code)
	text := fmt.Sprintf("Your Galaxia sign-in code is: %s\n\nThis code expires in 10 minutes. If you didn't request it, you can ignore this email.\n", code)
	htmlBody := fmt.Sprintf(`<!doctype html>
<html>
<body style="margin:0;padding:32px;background:#f5f5f7;color:#18181b;font-family:-apple-system,BlinkMacSystemFont,'Inter',sans-serif;">
  <div style="max-width:440px;margin:0 auto;background:#ffffff;border:1px solid #e4e4e7;border-radius:12px;padding:32px;">
    <div style="font-size:13px;font-weight:600;letter-spacing:0.06em;text-transform:uppercase;color:#71717a;margin-bottom:16px;">Galaxia</div>
    <h1 style="font-size:20px;font-weight:600;margin:0 0 8px;letter-spacing:-0.02em;">Sign in to Galaxia</h1>
    <p style="font-size:14px;color:#52525b;margin:0 0 24px;line-height:1.5;">Enter this verification code to continue. It expires in 10 minutes.</p>
    <div style="font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:32px;font-weight:600;letter-spacing:0.22em;text-align:center;background:#fafafa;border:1px solid #e4e4e7;border-radius:8px;padding:18px 12px;color:#09090b;">%s</div>
    <p style="font-size:12px;color:#71717a;margin:24px 0 0;line-height:1.5;">If you didn't request this code, you can safely ignore this email.</p>
  </div>
</body>
</html>`, html.EscapeString(code))
	return MailMessage{To: to, Subject: subject, Text: text, HTML: htmlBody}
}

// BuildWorkspaceInviteEmail renders a clean Galaxia monochrome workspace invitation email.
func BuildWorkspaceInviteEmail(to, inviterName, workspaceName, inviteURL string) MailMessage {
	subject := fmt.Sprintf("%s invited you to %s on Galaxia", inviterName, workspaceName)
	text := fmt.Sprintf("%s invited you to join the %s workspace on Galaxia.\n\nAccept your invitation: %s\n\nThis invite expires in 7 days.\n", inviterName, workspaceName, inviteURL)
	htmlBody := fmt.Sprintf(`<!doctype html>
<html>
<body style="margin:0;padding:32px;background:#f5f5f7;color:#18181b;font-family:-apple-system,BlinkMacSystemFont,'Inter',sans-serif;">
  <div style="max-width:440px;margin:0 auto;background:#ffffff;border:1px solid #e4e4e7;border-radius:12px;padding:32px;">
    <div style="font-size:13px;font-weight:600;letter-spacing:0.06em;text-transform:uppercase;color:#71717a;margin-bottom:16px;">Galaxia</div>
    <h1 style="font-size:20px;font-weight:600;margin:0 0 8px;letter-spacing:-0.02em;">Join %s</h1>
    <p style="font-size:14px;color:#52525b;margin:0 0 24px;line-height:1.5;">%s invited you to collaborate on threads, machines and reviews in <strong>%s</strong>.</p>
    <a href="%s" style="display:inline-block;background:#18181b;color:#ffffff;text-decoration:none;font-size:14px;font-weight:500;padding:10px 18px;border-radius:8px;">Accept invitation</a>
    <p style="font-size:12px;color:#71717a;margin:24px 0 0;line-height:1.5;">This invitation expires in 7 days.</p>
  </div>
</body>
</html>`, html.EscapeString(workspaceName), html.EscapeString(inviterName), html.EscapeString(workspaceName), html.EscapeString(inviteURL))
	return MailMessage{To: to, Subject: subject, Text: text, HTML: htmlBody}
}
