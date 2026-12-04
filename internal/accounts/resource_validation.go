package accounts

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

var npmPackagePattern = regexp.MustCompile(`^npm:(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*(?:@[A-Za-z0-9][A-Za-z0-9._-]*)?$`)

func validResourceKind(kind string) bool { return kind == "skills" || kind == "extensions" }

func validateResourceRequest(request ResourceRequest) error {
	if !validResourceKind(request.Kind) {
		return ErrResourceInvalid
	}
	if request.Source == "npm" {
		if request.Scope != ScopeUser || !validPackageName(request.Package) {
			return ErrResourceInvalid
		}
		return nil
	}
	if !validResourceName(request.Name) {
		return ErrResourceInvalid
	}
	switch request.Source {
	case "zip":
		if request.Kind != "skills" || len(request.Archive) == 0 {
			return ErrResourceInvalid
		}
	case "git":
		if !validHTTPSGitURL(request.URL) {
			return ErrResourceInvalid
		}
	case "npm":
		if request.Scope != ScopeUser || !validPackageName(request.Package) {
			return ErrResourceInvalid
		}
	default:
		return ErrResourceInvalid
	}
	return nil
}

func validPackageName(value string) bool {
	return npmPackagePattern.MatchString(value)
}

func validResourceName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) {
		return false
	}
	for _, char := range name {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' || strings.ContainsRune("._-", char)) {
			return false
		}
	}
	return true
}

func beneathResourceRoot(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func validHTTPSGitURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" &&
		parsed.User == nil && parsed.Fragment == "" && parsed.RawQuery == ""
}
