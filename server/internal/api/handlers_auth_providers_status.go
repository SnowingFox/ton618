package api

import "net/http"

// AuthProviders is GET /api/auth/providers (public): what the sign-in page can offer.
type AuthProviders struct {
	GitHub        bool   `json:"github"`
	Google        bool   `json:"google"`
	SSO           bool   `json:"sso"`
	SSOName       string `json:"ssoName,omitempty"`
	Email         bool   `json:"email"`
	EmailProvider string `json:"emailProvider,omitempty"`
	// InviteEmails: this server sends email (a real mail provider), so an email invitation
	// reaches the person; otherwise they find it when they sign in with that address (TON-197).
	InviteEmails bool `json:"inviteEmails"`
	// Password: username + password sign-in is on (TON618_PASSWORD_SIGNIN, testing only).
	Password      bool `json:"password"`
	StripeEnabled bool `json:"stripeEnabled"`
	// BillingCheckout is how self-serve checkout works here: stripe | instant (dev only) |
	// unavailable (no payment provider; checkout is 503 billing_unavailable).
	BillingCheckout string `json:"billingCheckout"`
	AppSlug         string `json:"appSlug,omitempty"`
	InstallURL      string `json:"installUrl,omitempty"`
	LocalMode       bool   `json:"localMode"`
	// DevAuth: developer mock sign-in (/api/dev/auth/*) is enabled on this server.
	DevAuth bool `json:"devAuth"`
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	out := AuthProviders{
		LocalMode:       s.cfg.AuthMode != "jwt",
		Google:          s.googleOAuth != nil && s.googleOAuth.Enabled(),
		Email:           s.otpSvc != nil,
		Password:        s.passwordSvc != nil,
		StripeEnabled:   s.stripe != nil && s.stripe.Enabled(),
		BillingCheckout: s.checkoutMode(),
		DevAuth:         s.devAuth,
	}
	if s.ssoOAuth != nil && s.ssoOAuth.Enabled() {
		out.SSO = true
		out.SSOName = s.ssoOAuth.DisplayName()
	}
	out.InviteEmails = s.mailer != nil && s.mailer.ProviderName() != "dev_log"
	// The mail provider is only worth naming when email sign-in is offered.
	if out.Email && s.mailer != nil {
		out.EmailProvider = s.mailer.ProviderName()
	}
	// github is the sign-in button. TON618_GITHUB_SIGNIN=off hides it even with an App, whose
	// slug and install link stay (onboarding and Integrations still install it; TON-351).
	if s.github != nil {
		if info, err := s.github.App(r.Context()); err == nil {
			if out.GitHub = true; s.hasGitHub() {
				out.AppSlug, out.InstallURL = info.Slug, info.InstallURL
			}
		}
	}
	if !out.GitHub && s.standaloneGitHubEnabled() {
		out.GitHub = true
	}
	out.GitHub = out.GitHub && s.cfg.GitHubSignInEnabled()
	writeJSON(w, http.StatusOK, out)
}
