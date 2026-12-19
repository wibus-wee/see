package app

import (
	s "github.com/egoist/mygo/style"

	"see/internal/git"
)

func (a *App) revealLogCommit(hash string) {
	if hash == "" || a.git.root == "" {
		return
	}
	a.openGitLog()
	v := a.focus.diffs[gitLogTab].log
	if v.path != "" {
		// A commit named from outside the file's history is not its,
		// so the reveal reads the repository's again.
		v.path = ""
		a.git.history.stale = true
	}
	v.pending, v.reading = hash, false
	v.query.Set("")
	bumpGitView(v.viewRevision)
}

func (a *App) resolveLogTarget(v *gitLogView) {
	if v.pending == "" || v.reading {
		return
	}
	h := &a.git.history
	if h.loading {
		return
	}
	for i, cm := range h.commits {
		if cm.Hash == v.pending {
			a.chooseLogCommit(v, cm)
			if v.list != nil {
				v.list.ScrollTo(i, s.Center)
			}
			return
		}
	}
	if !h.done && h.err == "" {
		a.loadHistory(false)
		return
	}
	v.reading = true
	hash, gen, scopeSeq, root, ctx := v.pending, a.gen, a.git.scopeSeq, a.git.root, a.gitCtx()
	a.safeGo("app/gitlog_reveal/resolveLogTarget", func() {
		cm, err := git.ReadCommit(ctx, root, hash)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || v.pending != hash {
				return
			}
			v.reading, v.pending = false, ""
			if err != nil {
				a.fail(logText("blameRevealFailed") + gitErrLine(err))
				return
			}
			a.chooseLogCommit(v, cm)
		})
	})
}
