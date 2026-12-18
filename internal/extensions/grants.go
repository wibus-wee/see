package extensions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"see/internal/config"
)

// GrantStatus describes whether an extension capability is currently permitted.
type GrantStatus uint8

const (
	GrantAllowed GrantStatus = iota
	GrantNeedsApproval
	GrantPartiallySuspended // upgraded or changed command signature introduced unapproved capabilities
	GrantDenied
)

var (
	ErrCapabilityNotGranted = errors.New("extension capability not granted")
	ErrGrantSuspended       = errors.New("extension capability suspended pending re-approval after update")
)

type digestPayload struct {
	ID           string             `json:"id"`
	Version      string             `json:"version"`
	Capabilities []Capability       `json:"capabilities"`
	Commands     []CommandContrib   `json:"commands,omitempty"`
	Formatters   []FormatterContrib `json:"formatters,omitempty"`
	LSPPresets   []LSPPreset        `json:"lspPresets,omitempty"`
	SecretKeys   []string           `json:"secretKeys,omitempty"`
}

// Digest computes the SHA-256 fingerprint binding an extension's version,
// requested capabilities, and command signatures.
func Digest(ext *Extension) string {
	caps := ext.EffectiveCapabilities()
	cmds := slices.Clone(ext.Manifest.Commands)
	slices.SortFunc(cmds, func(a, b CommandContrib) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	fmts := slices.Clone(ext.Manifest.Formatters)
	slices.SortFunc(fmts, func(a, b FormatterContrib) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	secrets := slices.Clone(ext.Manifest.SecretKeys)
	slices.Sort(secrets)

	raw, _ := json.Marshal(digestPayload{
		ID:           ext.Manifest.ID,
		Version:      ext.Manifest.Version,
		Capabilities: caps,
		Commands:     cmds,
		Formatters:   fmts,
		LSPPresets:   ext.Manifest.LSPPresets,
		SecretKeys:   secrets,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Check evaluates whether cap is authorized for ext under st.
// If the extension version or command/capability digest changed, any newly
// requested capabilities or altered execution signatures return GrantPartiallySuspended
// (or GrantNeedsApproval) rather than inheriting stale consent.
func Check(st *config.State, ext *Extension, cap Capability) GrantStatus {
	if ext == nil {
		return GrantDenied
	}
	requested := ext.EffectiveCapabilities()
	if !slices.Contains(requested, cap) {
		return GrantDenied
	}
	if st == nil || st.ExtensionGrants == nil {
		return GrantNeedsApproval
	}
	grant, ok := st.ExtensionGrants[ext.Manifest.ID]
	if !ok {
		return GrantNeedsApproval
	}
	if !slices.Contains(grant.Capabilities, string(cap)) {
		// Previously granted extension added a new capability in an upgrade.
		if len(grant.Capabilities) > 0 {
			return GrantPartiallySuspended
		}
		return GrantNeedsApproval
	}
	if grant.Version != ext.Manifest.Version || grant.Digest != Digest(ext) {
		// Command parameters or version changed: suspend sensitive execution/hooks until re-approved.
		return GrantPartiallySuspended
	}
	return GrantAllowed
}

// MissingCapabilities returns the capabilities requested by ext that are not
// currently allowed under st.
func MissingCapabilities(st *config.State, ext *Extension) []Capability {
	if ext == nil {
		return nil
	}
	var missing []Capability
	for _, c := range ext.EffectiveCapabilities() {
		if Check(st, ext, c) != GrantAllowed {
			missing = append(missing, c)
		}
	}
	return missing
}

// Approve grants the specified capabilities for ext's current version and digest,
// persisting the grant to st (state.json).
func Approve(st *config.State, ext *Extension, caps []Capability) error {
	if st == nil || ext == nil {
		return errors.New("state and extension are required")
	}
	if st.ExtensionGrants == nil {
		st.ExtensionGrants = map[string]config.ExtensionGrant{}
	}
	var capStrs []string
	for _, c := range caps {
		if !validCapabilities[c] {
			continue
		}
		if !slices.Contains(capStrs, string(c)) {
			capStrs = append(capStrs, string(c))
		}
	}
	slices.Sort(capStrs)
	st.ExtensionGrants[ext.Manifest.ID] = config.ExtensionGrant{
		Version:      ext.Manifest.Version,
		Digest:       Digest(ext),
		Capabilities: capStrs,
	}
	return st.Save()
}

// RevokeCapability removes a single capability from extID's grant in st.
func RevokeCapability(st *config.State, extID string, cap Capability) error {
	if st == nil || st.ExtensionGrants == nil {
		return nil
	}
	g, ok := st.ExtensionGrants[extID]
	if !ok {
		return nil
	}
	g.Capabilities = slices.DeleteFunc(g.Capabilities, func(s string) bool { return s == string(cap) })
	if len(g.Capabilities) == 0 {
		delete(st.ExtensionGrants, extID)
	} else {
		st.ExtensionGrants[extID] = g
	}
	return st.Save()
}
