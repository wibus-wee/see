package wakatime

import (
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/egoist/mygo/netproxy"
)

// proxyEnvNames mirrors netproxy's: once any is present the process
// environment already decides, and the system settings are not read.
var proxyEnvNames = [...]string{
	"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
	"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
}

// proxyEnv returns the variables a WakaTime CLI child needs for the API of
// apiURL. An app started from Finder or a launcher does not inherit a shell's
// proxy variables, and Go does not read the system's proxy settings for
// child processes, so heartbeats and the CLI download would go direct on
// machines that can only reach the network through the system's proxy. The
// CLI reads the environment like any Go program; nothing is added when the
// environment already decides, when the user's WakaTime configuration sets
// its own proxy, or when the system has none for that host.
func proxyEnv(apiURL string) []string {
	for _, name := range proxyEnvNames {
		if os.Getenv(name) != "" {
			return nil
		}
	}
	probe := &http.Request{URL: &url.URL{Scheme: "https", Host: "api.wakatime.com"}}
	if base := strings.TrimRight(strings.TrimSpace(apiURL), "/"); base != "" {
		if u, err := url.Parse(base); err == nil && u.Host != "" {
			scheme := u.Scheme
			if scheme != "http" && scheme != "https" {
				scheme = "https"
			}
			probe = &http.Request{URL: &url.URL{Scheme: scheme, Host: u.Host}}
		}
	}
	proxy, err := netproxy.Proxy(probe)
	if err != nil || proxy == nil {
		return nil
	}
	// A proxy that needs credentials only reaches the CLI through the URL's
	// userinfo; the system settings can hold them.
	value := proxy.String()
	return []string{"HTTPS_PROXY=" + value, "https_proxy=" + value}
}
