package ops

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	productgit "see/internal/git"
	"see/internal/proc"
)

// CradlePressureRepoURL and CradlePressureRepoCommit pin the first real-world
// pressure corpus. Update the commit deliberately; a run must never chase a
// moving branch.
const CradlePressureRepoURL = "https://github.com/wibus-wee/cradle-app.git"
const CradlePressureRepoCommit = "a7fbda980a509afb27783514d338b33c651ea765"

func CradlePressureRepoClone(dir string) FixtureRepoCloneOp {
	return FixtureRepoCloneOp{URL: CradlePressureRepoURL, Commit: CradlePressureRepoCommit, Dir: dir, Submodules: true}
}

// FixtureRepoCloneOp materializes a fresh mutable checkout of a pinned real
// repository. It is external-world setup: the clone owns .git so journeys can
// exercise Git behavior, while mutations happen only inside Dir.
type FixtureRepoCloneOp struct {
	URL        string `json:"url"`
	Commit     string `json:"commit"`
	Dir        string `json:"dir"`
	Submodules bool   `json:"submodules,omitempty"`
	TimeoutMS  int    `json:"timeoutMS,omitempty"`
}

func (FixtureRepoCloneOp) Name() string { return "fixture.repo.clone" }

func (op FixtureRepoCloneOp) OperationTimeout() time.Duration {
	if op.TimeoutMS > 0 {
		return time.Duration(op.TimeoutMS) * time.Millisecond
	}
	return 10 * time.Minute
}

func (op FixtureRepoCloneOp) TraceParams() any {
	return fixtureRepoCloneTraceParams{
		URL:        redactRepoURL(op.URL),
		Commit:     op.Commit,
		Dir:        op.Dir,
		Submodules: op.Submodules,
		TimeoutMS:  op.TimeoutMS,
	}
}

type fixtureRepoCloneTraceParams struct {
	URL        string `json:"url"`
	Commit     string `json:"commit"`
	Dir        string `json:"dir"`
	Submodules bool   `json:"submodules,omitempty"`
	TimeoutMS  int    `json:"timeoutMS,omitempty"`
}

type FixtureRepoCloneResult struct {
	Dir      string      `json:"dir"`
	Commit   string      `json:"commit"`
	Files    int         `json:"files"`
	Bytes    int64       `json:"bytes"`
	Artifact ArtifactRef `json:"artifact"`
}

func (op FixtureRepoCloneOp) Run(ctx context.Context, c *OperationContext) (FixtureRepoCloneResult, error) {
	var output bytes.Buffer
	runErr := op.validate()
	run := func(stage string, args ...string) bool {
		if runErr != nil {
			return false
		}
		cmd := proc.CommandContext(ctx, "git", append([]string{"-c", "core.autocrlf=false"}, args...)...)
		cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_LITERAL_PATHSPECS=1")
		cmd.Stdout = &output
		cmd.Stderr = &output
		if err := cmd.Run(); err != nil {
			runErr = fmt.Errorf("%s: %w: %s", stage, err, logTail(sanitizeRepoLog(output.String(), op.URL), 12))
		}
		return runErr == nil
	}

	if runErr == nil {
		runErr = prepareEmptyCloneTarget(op.Dir)
	}
	if runErr == nil {
		run("initialize repository", "init", op.Dir)
		run("add origin", "-C", op.Dir, "remote", "add", "origin", op.URL)
		run("fetch pinned commit", "-C", op.Dir, "fetch", "--depth", "1", "origin", op.Commit)
		run("checkout pinned commit", "-C", op.Dir, "checkout", "-b", "e2e-base", "FETCH_HEAD")
		if op.Submodules {
			run("update submodules", "-C", op.Dir, "submodule", "update", "--init", "--recursive", "--depth", "1")
		}
	}

	var result FixtureRepoCloneResult
	if runErr == nil {
		head := productgit.Head(ctx, op.Dir)
		if head == "" {
			runErr = errors.New("cloned repository has no HEAD")
		} else if !strings.EqualFold(head, op.Commit) {
			runErr = fmt.Errorf("cloned HEAD %s does not match pinned commit %s", head, op.Commit)
		} else {
			files, size, err := measureWorkingTree(op.Dir)
			if err != nil {
				runErr = err
			} else {
				result = FixtureRepoCloneResult{Dir: op.Dir, Commit: head, Files: files, Bytes: size}
			}
		}
	}

	log := sanitizeRepoLog(output.String(), op.URL)
	artifact, artifactErr := c.WriteArtifact("fixture-repo-clone", "log", "text/plain; charset=utf-8", []byte(log))
	if artifactErr == nil {
		result.Artifact = artifact
	}
	if runErr != nil {
		if artifactErr != nil {
			runErr = errors.Join(runErr, artifactErr)
		}
		return FixtureRepoCloneResult{}, runErr
	}
	if artifactErr != nil {
		return FixtureRepoCloneResult{}, artifactErr
	}
	return result, nil
}

func (op FixtureRepoCloneOp) validate() error {
	if op.URL == "" {
		return errors.New("fixture repo clone needs a URL")
	}
	if op.Dir == "" {
		return errors.New("fixture repo clone needs a directory")
	}
	if op.TimeoutMS < 0 {
		return errors.New("fixture repo clone timeout is negative")
	}
	if len(op.Commit) != 40 && len(op.Commit) != 64 {
		return errors.New("fixture repo commit must be a full hex object ID")
	}
	if _, err := hex.DecodeString(op.Commit); err != nil {
		return errors.New("fixture repo commit must be hexadecimal")
	}
	return nil
}

func prepareEmptyCloneTarget(dir string) error {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) != 0 {
		return fmt.Errorf("fixture repo target %s is not empty", dir)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.MkdirAll(filepath.Dir(dir), 0o777)
}

func measureWorkingTree(root string) (files int, size int64, err error) {
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	return files, size, err
}

func redactRepoURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	redacted := false
	if u.User != nil {
		u.User = url.User("redacted")
		redacted = true
	}
	if len(u.Query()) != 0 {
		query := u.Query()
		for key := range query {
			query[key] = []string{"redacted"}
		}
		u.RawQuery = query.Encode()
		redacted = true
	}
	if !redacted {
		return raw
	}
	return u.String()
}

func sanitizeRepoLog(log, rawURL string) string {
	return strings.ReplaceAll(log, rawURL, redactRepoURL(rawURL))
}

func logTail(log string, lines int) string {
	parts := strings.Split(strings.TrimSpace(log), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}
