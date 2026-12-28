package sandbox

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// E2BAddress is where an E2B service's API is: apiURL, else the one of its domain (default e2b.app).
func E2BAddress(apiURL, domain string) string {
	if api := strings.TrimRight(strings.TrimSpace(apiURL), "/"); api != "" {
		return api
	}
	return "https://api." + firstNonEmpty(strings.TrimSpace(domain), "e2b.app")
}

// serviceAccount names the provider account that r uses: address and key. It is empty when r has no key.
func serviceAccount(r db.CloudServiceRow) string {
	if r.APIKey == "" {
		return ""
	}
	address := ""
	if r.Provider == string(ProviderOpen) {
		var c protocol.CloudServiceOpenConfig
		_ = json.Unmarshal(r.Config, &c)
		address = c.URL
	} else {
		var c protocol.CloudServiceE2BConfig
		_ = json.Unmarshal(r.Config, &c)
		address = E2BAddress(c.APIURL, c.Domain)
	}
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		host, port := strings.ToLower(u.Hostname()), u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
		}
		address = u.Scheme + "://" + host + ":" + port + u.Path
	}
	return r.Provider + "\x00" + address + "\x00" + r.APIKey
}

// oneEntryPerAccount refuses an entry for a provider account that another one has already (TON-421): each would list the
// other's sandboxes, and the limits would count them twice. An entry that keeps its account can always be changed, so an
// operator can turn off one that is there twice from before.
func oneEntryPerAccount(row db.CloudServiceRow, all []db.CloudServiceRow) error {
	account, same := serviceAccount(row), ""
	for _, r := range all {
		switch {
		case account == "" || serviceAccount(r) != account:
		case r.ID == row.ID:
			return nil
		default:
			same = r.Name
		}
	}
	if same != "" {
		return fmt.Errorf("the service %q already uses this address and API key; change that one instead", same)
	}
	return nil
}
