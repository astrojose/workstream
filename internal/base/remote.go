package base

import (
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/astrojose/workstream/internal/apperr"
	"github.com/astrojose/workstream/internal/store"
)

// repositoryKey gives equivalent HTTPS and SSH remotes the same directory.
func repositoryKey(remote string) (string, error) {
	invalid := apperr.New(apperr.Invalid, "provide an HTTPS or SSH Git repository URL without embedded credentials")
	raw := remote
	if !strings.Contains(raw, "://") {
		host, path, ok := strings.Cut(raw, ":")
		if !ok || strings.ContainsAny(host, "/\\") {
			return "", invalid
		}
		raw = "ssh://" + host + "/" + strings.TrimPrefix(path, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return "", invalid
	}
	port := u.Port()
	switch u.Scheme {
	case "https":
		if u.User != nil {
			return "", invalid
		}
		if port == "443" {
			port = ""
		}
	case "ssh":
		if u.User != nil {
			if _, ok := u.User.Password(); ok {
				return "", invalid
			}
		}
		if port == "22" {
			port = ""
		}
	default:
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if port != "" {
		host = net.JoinHostPort(host, port)
	}
	if err := store.Component("Git host", host); err != nil {
		return "", invalid
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if strings.EqualFold(u.Hostname(), "github.com") {
		path = strings.ToLower(path)
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return "", invalid
	}
	for _, part := range parts {
		if err := store.Name("repository path component", part); err != nil {
			return "", invalid
		}
	}
	return filepath.Join(host, filepath.Join(parts...)), nil
}
