// Package github provides an authenticated, zero-persistence GitHub REST,
// GraphQL, and diff client backed by the user's local gh CLI.
package github

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// RepoRef uniquely identifies a repository on GitHub.com or a GitHub Enterprise host.
type RepoRef struct {
	Host  string
	Owner string
	Name  string
}

// FullName returns "owner/name".
func (r RepoRef) FullName() string {
	if r.Owner == "" || r.Name == "" {
		return ""
	}
	return r.Owner + "/" + r.Name
}

// Valid reports whether r contains valid host, owner, and repository identifiers.
func (r RepoRef) Valid() bool {
	if _, err := NormalizeHost(r.Host); err != nil {
		return false
	}
	return isValidSlug(r.Owner) && isValidSlug(r.Name)
}

// WebURL returns the canonical HTTPS repository URL.
func (r RepoRef) WebURL() string {
	host, err := NormalizeHost(r.Host)
	if err != nil || !isValidSlug(r.Owner) || !isValidSlug(r.Name) {
		return ""
	}
	return "https://" + host + "/" + r.Owner + "/" + r.Name
}

// NormalizeHost validates and lowercases a GitHub or GHE hostname (optional :port).
func NormalizeHost(raw string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return "", errors.New("empty GitHub host")
	}
	if strings.ContainsAny(host, "/\\?#@ \t\r\n") {
		return "", fmt.Errorf("invalid GitHub host %q", raw)
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.Host != host || u.Hostname() == "" {
		return "", fmt.Errorf("invalid GitHub host %q", raw)
	}
	for _, r := range u.Hostname() {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == ':') {
			return "", fmt.Errorf("invalid GitHub host %q", raw)
		}
	}
	if strings.HasPrefix(u.Hostname(), ".") || strings.HasSuffix(u.Hostname(), ".") || strings.Contains(u.Hostname(), "..") {
		return "", fmt.Errorf("invalid GitHub host %q", raw)
	}
	return host, nil
}

func isValidSlug(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// RESTBaseURL returns the HTTPS REST API base URL for host.
func RESTBaseURL(host string) (string, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return "", err
	}
	if h == "github.com" {
		return "https://api.github.com", nil
	}
	return "https://" + h + "/api/v3", nil
}

// GraphQLURL returns the HTTPS GraphQL API URL for host.
func GraphQLURL(host string) (string, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return "", err
	}
	if h == "github.com" {
		return "https://api.github.com/graphql", nil
	}
	return "https://" + h + "/api/graphql", nil
}

// ParseRepoURL parses an HTTPS, SSH, or SCP-style git remote URL into a RepoRef.
func ParseRepoURL(raw string) (RepoRef, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoRef{}, errors.New("empty repository URL")
	}
	var host, p string
	if u, err := url.Parse(raw); err == nil && u.Host != "" && u.Scheme != "" {
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git":
		default:
			return RepoRef{}, fmt.Errorf("unsupported repository URL scheme %q", u.Scheme)
		}
		host = u.Hostname()
		if port := u.Port(); port != "" && (u.Scheme == "https" || u.Scheme == "http") {
			host = host + ":" + port
		}
		p = u.Path
	} else if at := strings.Index(raw, "@"); at >= 0 && strings.Contains(raw[at:], ":") {
		rest := raw[at+1:]
		i := strings.Index(rest, ":")
		host, p = rest[:i], rest[i+1:]
	} else {
		return RepoRef{}, fmt.Errorf("unrecognized repository URL %q", raw)
	}
	normHost, err := NormalizeHost(host)
	if err != nil {
		return RepoRef{}, err
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	parts := strings.Split(p, "/")
	if len(parts) != 2 || !isValidSlug(parts[0]) || !isValidSlug(parts[1]) {
		return RepoRef{}, fmt.Errorf("unexpected repository path in %q", raw)
	}
	return RepoRef{Host: normHost, Owner: parts[0], Name: parts[1]}, nil
}

// ParsePRURL parses an HTTPS GitHub or GHE pull request URL (including sub-paths
// like /files or /commits) into its RepoRef and positive pull request number.
func ParsePRURL(raw string) (RepoRef, int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoRef{}, 0, errors.New("empty pull request URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return RepoRef{}, 0, fmt.Errorf("invalid pull request URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return RepoRef{}, 0, fmt.Errorf("pull request URL must use https: %q", raw)
	}
	if u.User != nil {
		return RepoRef{}, 0, fmt.Errorf("pull request URL must not include credentials")
	}
	normHost, err := NormalizeHost(u.Host)
	if err != nil {
		return RepoRef{}, 0, err
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[2] != "pull" {
		return RepoRef{}, 0, fmt.Errorf("unexpected pull request URL %q", raw)
	}
	if !isValidSlug(parts[0]) || !isValidSlug(parts[1]) {
		return RepoRef{}, 0, fmt.Errorf("invalid repository in pull request URL %q", raw)
	}
	num, err := strconv.Atoi(parts[3])
	if err != nil || num < 1 {
		return RepoRef{}, 0, fmt.Errorf("invalid pull request number in %q", raw)
	}
	return RepoRef{Host: normHost, Owner: parts[0], Name: parts[1]}, num, nil
}
