package wakatime

import (
	"strings"
)

// FailureKind classifies what stopped tracking, so settings can say what to
// fix instead of blaming key and network alike.
type FailureKind int

const (
	// FailureNone is no failure.
	FailureNone FailureKind = iota
	// FailureInstall means the WakaTime CLI could not be downloaded or
	// started: no answer from GitHub, a checksum mismatch, or an
	// unwritable cache.
	FailureInstall
	// FailureAuth means the API rejected the key: it is wrong, revoked, or
	// malformed.
	FailureAuth
	// FailureNetwork means heartbeats never reached the API: no route, a
	// reset, or a timeout on the way.
	FailureNetwork
	// FailureServer means the API answered with a failure of its own.
	FailureServer
	// FailureInternal means the CLI itself failed: its invocation,
	// configuration, or offline queue.
	FailureInternal
)

// Failure is the most recent thing that stopped tracking. Detail is a short
// diagnostic without credentials or file paths, for logs rather than display.
type Failure struct {
	Kind   FailureKind
	Detail string
}

// exit codes of the pinned wakatime-cli, from its pkg/exitcode: success, a
// generic failure, an API error (network or server), an authentication
// failure, a config parse failure, and a postponed send under backoff.
const (
	exitSuccess = 0
	exitGeneric = 1
	exitAPI     = 102
	exitConfig  = 103
	exitAuth    = 104
	exitBackoff = 112
)

// classifyExit maps a CLI exit to a failure kind. A backoff is not a
// failure: the heartbeat sits in the CLI's offline queue and goes out when
// the rate limit lifts. Network and server errors both surface as
// exitAPI; the output decides, and heartbeats are safe in the queue either
// way.
func classifyExit(code int, output string) FailureKind {
	switch code {
	case exitSuccess, exitBackoff:
		return FailureNone
	case exitAuth:
		return FailureAuth
	case exitAPI:
		if looksLikeServerError(output) {
			return FailureServer
		}
		return FailureNetwork
	case exitGeneric, exitConfig:
		return FailureInternal
	default:
		return FailureInternal
	}
}

// looksLikeServerError distinguishes the API answering with a failure from
// the request never reaching it. The CLI wraps both in the same exit code;
// its messages name a status when the server answered one.
func looksLikeServerError(output string) bool {
	s := strings.ToLower(output)
	for _, marker := range []string{"500", "502", "503", "504", "bad gateway", "service unavailable", "internal server error"} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}
