package app

import (
	"context"
	"fmt"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/git"
)

// Fetch, Pull and Push, as Xcode's Source Control menu, and how far the
// branch is from the one it tracks, as Peek counts incoming commits.

// syncGit runs a command that talks to a remote, one at a time, saying
// what it does in the toolbar.
func (a *App) syncGit(doing, done string, args ...string) {
	a.runSyncGit(doing, done, false, false, args...)
}

const gitFetchInterval = 2 * time.Minute

func (a *App) maybeFetchGit(now time.Time) {
	if !a.cfg.GitAutoFetchEnabled() || a.git.busy || a.git.loading || !a.hasRemote() ||
		!a.git.lastFetch.IsZero() && now.Sub(a.git.lastFetch) < gitFetchInterval {
		return
	}
	// Offline stands auto-fetch down whole: no process, no failure count,
	// no log. Nothing is scheduled to lift it — the fetch or push the
	// user runs when the network is back does, so recovery costs nothing
	// while the machine is away and nothing once it returns.
	if a.git.offline {
		return
	}
	// A fetch that cannot reach its remote backs off instead of spinning
	// every two minutes: the next try is a fetch interval later per
	// failure, up to eight.
	if a.git.fetchFailures > 0 {
		backoff := gitFetchInterval << min(a.git.fetchFailures-1, 3)
		if now.Sub(a.git.lastFetch) < backoff {
			return
		}
	}
	a.runSyncGit("Fetching…", "", true, false, "fetch", "--all", "--prune")
}

func (a *App) runSyncGit(doing, done string, background, refresh bool, args ...string) {
	if a.git.busy || a.git.root == "" {
		return
	}
	a.git.busy, a.git.syncing = true, doing
	a.git.autoFetching = background
	a.git.lastFetch = time.Now()
	ctx, root, gen, scopeSeq := a.wsCtx, a.git.root, a.gen, a.git.scopeSeq
	go func() {
		if background {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
		}
		_, err := git.Network(ctx, root, args...)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq {
				return
			}
			a.git.busy, a.git.syncing = false, ""
			a.git.autoFetching = false
			if err != nil {
				if background {
					// A background failure the network explains marks the app
					// offline once, quietly: the fetch was never the user's,
					// and the log line would repeat with every retry.
					if git.Reachable(err) {
						a.git.fetchFailures++
						a.logf("git auto-fetch: %v", err)
					} else {
						a.git.offline = true
					}
				} else {
					a.git.offline = !git.Reachable(err)
					a.fail(locales.MsgGit() + gitErrLine(err))
				}
			} else {
				a.git.fetchFailures, a.git.offline = 0, false
				if background {
					// A fetch that moves refs produces the metadata event whose
					// status read reports incoming commits. One that moves none
					// produces no status refresh at all.
					a.git.fetchNotified = true
				} else {
					a.flash(done)
					a.clearNotifyIncoming()
				}
				if args[0] == "pull" && !a.watching {
					a.refreshAll()
				}
			}
			if refresh {
				a.refreshGit()
			}
		})
	}()
}

func (a *App) gitFetch() { a.gitFetchAfter(false) }

func (a *App) gitFetchAfter(refresh bool) {
	a.runSyncGit("Fetching…", "Fetched.", false, refresh, "fetch", "--all", "--prune")
}

// gitPull brings the branch up to its upstream without a merge commit,
// as Peek's one-click pull: one that would need a merge says so.
func (a *App) gitPull() {
	if a.git.upstream == "" {
		a.fail(locales.MsgTheBranchTracksNoRemoteBranchToPull())
		return
	}
	a.syncGit("Pulling…", "Pulled from "+a.git.upstream+".", "pull", "--ff-only")
}

// gitPush pushes the branch, to the branch it tracks, or to a new one of
// its name on the first remote, which it then tracks.
func (a *App) gitPush() {
	switch {
	case a.git.upstream != "":
		a.syncGit("Pushing…", "Pushed to "+a.git.upstream+".", "push")
	case len(a.git.remotes) == 0:
		a.fail(locales.MsgTheRepositoryHasNoRemoteToPushTo())
	default:
		remote := a.git.remotes[0]
		a.syncGit("Pushing…", "Pushed to "+remote+"/"+a.git.branch+".", "push", "--set-upstream", remote, "HEAD")
	}
}

// syncButtons are Pull and Push, in the Git navigator's title line;
// they take the accent, and their count, when there are commits to bring
// or send. Fetch is the refresh button's, as Xcode's Fetch and Refresh
// Status.
func (a *App) syncButtons() {
	if !a.hasRemote() {
		return
	}
	tracks := ""
	if a.git.upstream != "" {
		tracks = " (" + a.git.upstream + ")"
	}
	pull := locales.MsgPull() + tracks
	if a.git.behind > 0 {
		pull = locales.Catalog.Format(i18n.Locale(), "msgPullDIncomingCommits", map[string]any{"count": a.git.behind, "tracks": tracks})
	}
	countButton(icons.Pull, locales.MsgPull(), pull, a.git.behind, a.git.busy || a.git.upstream == "").OnClick(func() {
		a.gitPull()
	})
	push := locales.MsgPush() + tracks
	switch {
	case a.git.ahead > 0:
		push = locales.Catalog.Format(i18n.Locale(), "msgPushDCommits", map[string]any{"count": a.git.ahead, "tracks": tracks})
	case a.git.upstream == "":
		push = locales.Catalog.Format(i18n.Locale(), "msgPushSToTheRemoteS", map[string]any{"branch": a.git.branch, "remote": a.git.remotes[0]})
	}
	countButton(icons.Push, locales.MsgPush(), push, a.git.ahead, a.git.busy).OnClick(func() {
		a.gitPush()
	})
}

func (a *App) hasRemote() bool { return len(a.git.remotes) > 0 || a.git.upstream != "" }

// fetchAndRefresh reads the repository again, after fetching from its
// remotes when it has any.
func (a *App) fetchAndRefresh() {
	a.git.history.stale = true
	if a.hasRemote() {
		a.gitFetchAfter(true)
		return
	}
	a.refreshGit()
}

// countButton is a glyph button with a count beside its glyph, in the
// accent, while there is one.
func countButton(icon *ui.SVG, label, tip string, n int, disabled bool) ui.Element {
	if n == 0 {
		return glyphButton(icon, label, tip, false, disabled)
	}
	b := ui.ButtonBase().Key(label).Label(label).Tooltip(tip).Style(s.Padding(3, 4, 3, 3), s.Radius(4), s.NoShrink(true)).KeepFocus().Disabled(disabled)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if !disabled && (b.Hovered() || b.Pressed()) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(colors().Pill)
	}
	accent := s.Palette.Accent
	b.Children(func() {
		ui.Row().Style(s.Gap(1), s.Align(s.Center)).Children(func() {
			symbolIcon(icon, 14, accent)
			ui.Text(fmt.Sprint(n)).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(accent))
		})
	})
	return b
}

// aheadBehind is ↑ahead ↓behind, leaving out a zero.
func aheadBehind(ahead, behind int) string {
	var parts []string
	if ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d", ahead))
	}
	if behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d", behind))
	}
	return strings.Join(parts, " ")
}
