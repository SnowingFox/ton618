package api

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// validateExternalHTTPURL ensures a user- or agent-supplied external link (such as prUrl or
// githubIssueUrl) uses an explicit http:// or https:// scheme with a non-empty host and no
// control characters or whitespace. Rejects javascript:, data:, file:, vbscript:, protocol-
// relative URLs, and scheme-relative forms before they are stored or rendered in href/window.open.
func validateExternalHTTPURL(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return "", fmt.Errorf("%s must not contain whitespace or control characters", field)
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%s must be a valid http:// or https:// URL", field)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Opaque != "" || u.Hostname() == "" {
		return "", fmt.Errorf("%s must be an http:// or https:// URL", field)
	}
	if !strings.HasPrefix(strings.ToLower(trimmed), scheme+"://") {
		return "", fmt.Errorf("%s must be an http:// or https:// URL", field)
	}
	return trimmed, nil
}

// normalizeIssuePRLink validates prUrl and infers missing GitHub repo/PR number metadata from it.
func normalizeIssuePRLink(rawURL, rawRepo string, rawNum int) (prURL, repo string, prNum int, err error) {
	if strings.TrimSpace(rawURL) == "" {
		return "", "", 0, fmt.Errorf("prUrl is required for pr link")
	}
	prURL, err = validateExternalHTTPURL("prUrl", rawURL)
	if err != nil {
		return "", "", 0, err
	}
	repo = strings.TrimSpace(rawRepo)
	prNum = rawNum
	if m := ghPRURLRe.FindStringSubmatch(prURL); len(m) >= 4 {
		if repo == "" {
			repo = m[1] + "/" + m[2]
		}
		if prNum <= 0 {
			if n, nErr := strconv.Atoi(m[3]); nErr == nil {
				prNum = n
			}
		}
	}
	return prURL, repo, prNum, nil
}
