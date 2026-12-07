// Package evidence owns references to durable run artifacts.
package evidence

import (
	"os"
	"path/filepath"
)

// ArtifactRef points to evidence inside the run directory. Paths are relative
// so a run directory can move or be archived without rewriting its trace.
type ArtifactRef struct {
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Bytes     int    `json:"bytes"`
}

// FileArtifact references an existing file inside a run directory.
func FileArtifact(runDir, path, mediaType string) ArtifactRef {
	rel, err := filepath.Rel(runDir, path)
	if err != nil {
		rel = path
	}
	ref := ArtifactRef{Path: filepath.ToSlash(rel), MediaType: mediaType}
	if info, err := os.Stat(path); err == nil {
		ref.Bytes = int(info.Size())
	}
	return ref
}
