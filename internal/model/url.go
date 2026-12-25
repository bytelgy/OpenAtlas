package model

import (
	"net/url"
	"strings"
)

// ValidOwnerName reports whether a GitHub owner login or repository name is safe to
// embed in a canonical URL. GitHub allows ASCII letters, digits, '.', '_' and '-'.
func ValidOwnerName(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

// SplitFullName splits exactly one owner/name pair and rejects extra path segments.
func SplitFullName(fullName string) (owner, name string, ok bool) {
	fullName = strings.TrimSpace(fullName)
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	owner, name = parts[0], parts[1]
	if !ValidOwnerName(owner, 39) || !ValidOwnerName(name, 100) {
		return "", "", false
	}
	return owner, name, true
}

// CanonicalGitHubURL returns the single exact https://github.com/<owner>/<repo> URL
// for a full name, or ok=false when the full name is not a safe GitHub pair.
func CanonicalGitHubURL(fullName string) (string, bool) {
	owner, name, ok := SplitFullName(fullName)
	if !ok {
		return "", false
	}
	return "https://github.com/" + owner + "/" + name, true
}

// ValidGitHubURL enforces that displayed/opened links are exactly
// https://github.com/<owner>/<repo> with no userinfo, port, query, fragment or extra path.
// The frontend only opens this field, so rejecting any other scheme/host blocks javascript:
// and other untrusted links at the ingestion boundary.
func ValidGitHubURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
		return false
	}
	if u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	if strings.HasSuffix(u.Path, "/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 2 {
		return false
	}
	if !ValidOwnerName(parts[0], 39) || !ValidOwnerName(parts[1], 100) {
		return false
	}
	return strings.HasPrefix(raw, "https://github.com/")
}

// ValidGitHubURLForRepo reports whether raw is the exact canonical URL for fullName.
func ValidGitHubURLForRepo(raw, fullName string) bool {
	canon, ok := CanonicalGitHubURL(fullName)
	if !ok || !ValidGitHubURL(raw) {
		return false
	}
	return strings.EqualFold(raw, canon)
}