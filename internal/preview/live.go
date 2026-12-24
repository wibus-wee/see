package preview

// LivePreviewState implements error-tolerant split preview rendering: when
// intermediate edits produce broken syntax (e.g. unclosed `</svg>`), the last
// valid rendered frame stays displayed alongside a gentle banner (`REQ-VIEW-070`).
type LivePreviewState struct {
	LastValidFrame   any
	LastValidVersion uint64
	LatestVersion    uint64
	ErrorBanner      string
	Stale            bool
}

// Update invokes parse for version. If parse fails, LastValidFrame is preserved
// intact and Stale + ErrorBanner become non-empty.
func (l *LivePreviewState) Update(version uint64, parse func() (any, error)) {
	if version < l.LatestVersion {
		return
	}
	l.LatestVersion = version
	frame, err := parse()
	if err != nil {
		l.Stale = true
		l.ErrorBanner = err.Error()
		return
	}
	l.LastValidFrame = frame
	l.LastValidVersion = version
	l.Stale = false
	l.ErrorBanner = ""
}
