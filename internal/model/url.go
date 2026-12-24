package model

import (
	"net/url"
	"strings"
)

// ValidGitHubURL enforces that displayed/opened links are https://github.com/<owner>/<repo>.
// The frontend only opens this field, so rejecting any other scheme/host blocks javascript: and
// other untrusted links at the ingestion boundary.
func ValidGitHubURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "github.com") {
		return false
	}
	if u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return len(parts) >= 2 && parts[0] != "" && parts[1] != ""
}