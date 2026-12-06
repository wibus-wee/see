package wakatime

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// Validation is the answer to whether an API key works, or why it does not.
type Validation int

const (
	// Valid means the API accepted the key.
	Valid Validation = iota
	// InvalidKey means the API answered 401 or 403: the key is wrong or
	// revoked, no matter what the network does.
	InvalidKey
	// NetworkFailure means the request never got an answer: a timeout, a
	// reset, or no route. Proxies set in the system settings apply here as
	// they do to heartbeats.
	NetworkFailure
	// ServerFailure means the API answered with another unexpected status.
	ServerFailure
)

var validateEndpoint = "https://api.wakatime.com"

// validateEndpointURL answers the users/current URL of base, which is either
// an API root or its /api/v1. A custom api_url of ~/.wakatime.cfg, a Wakapi
// server's for instance, verifies against that server as heartbeats do.
func validateEndpointURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = validateEndpoint
	}
	if strings.HasSuffix(base, "/api/v1") {
		return base + "/users/current"
	}
	return base + "/api/v1/users/current"
}

// ValidateKey asks the API once whether key authenticates. It uses the
// transport the system's proxy settings apply to, since a machine that can
// only reach the API through a proxy must not report a key as unusable.
func ValidateKey(ctx context.Context, key, apiURL string) Validation {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	u, err := url.Parse(validateEndpointURL(apiURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return NetworkFailure
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return NetworkFailure
	}
	// The API expects the key base64-encoded as the user of basic auth,
	// with an empty password.
	req.SetBasicAuth(key, "")
	client := &http.Client{Transport: netproxy.Transport()}
	resp, err := client.Do(req)
	if err != nil {
		return NetworkFailure
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return Valid
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return InvalidKey
	default:
		return ServerFailure
	}
}

func (v Validation) String() string {
	switch v {
	case Valid:
		return "valid"
	case InvalidKey:
		return "invalid key"
	case NetworkFailure:
		return "network"
	case ServerFailure:
		return "server"
	}
	return fmt.Sprintf("Validation(%d)", int(v))
}
