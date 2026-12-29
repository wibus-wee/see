package github

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"see/internal/safego"
)

// PRCommit summarizes a commit belonging to a pull request.
type PRCommit struct {
	SHA     string
	Subject string
	Author  string
	Date    string
}

// Comment represents a single review thread comment.
type Comment struct {
	OriginalDiffHunk string `json:"diffHunk"`
	Body             string `json:"body"`
	Author           struct {
		Login string `json:"login"`
	} `json:"author"`
}

// Thread represents a pull request review discussion thread.
type Thread struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	Line         int       `json:"line"`
	OriginalLine int       `json:"originalLine"`
	DiffSide     string    `json:"diffSide"`
	IsResolved   bool      `json:"isResolved"`
	IsOutdated   bool      `json:"isOutdated"`
	Comments     []Comment `json:"-"`
}

// Draft represents a local inline review comment ready for submission.
type Draft struct {
	Path      string
	Side      string
	Body      string
	StartLine int
	Line      int
}

// Review holds a loaded pull request along with its diff, discussions, commits, and interval diff.
type Review struct {
	Repo           RepoRef
	Author         string
	BaseRefName    string
	HeadRefName    string
	State          string
	IsDraft        bool
	ReviewDecision ReviewDecision
	CheckState     CheckRollupState
	IntervalError  string
	Number         int
	Title          string
	URL            string
	BaseSHA        string
	HeadSHA        string
	PreviousSHA    string
	Diff           string
	IntervalDiff   string
	Threads        []Thread
	Commits        []PRCommit
}

// ListOptions controls ListPullRequests queries.
type ListOptions struct {
	CurrentBranch string
	First         int
	After         string
	IncludeClosed bool
	ClosedAfter   string
}

// PullRequestList holds the merged PR list, triage metadata, pagination cursors, and StackForest.
type PullRequestList struct {
	Repo                 RepoRef
	DefaultBranch        string
	ViewerLogin          string
	Open                 []PullRequestSummary
	BranchPR             *PullRequestSummary
	ReviewRequestedCount int
	HasNextOpen          bool
	EndCursorOpen        string
	Closed               []PullRequestSummary
	HasNextClosed        bool
	EndCursorClosed      string
	Forest               StackForest
	FetchedAt            time.Time
}

// StackThread pairs an unresolved review thread with its owning PR number.
type StackThread struct {
	PRNumber int
	Thread   Thread
}

// StaleLink records a parent -> child PR edge where the child does not contain the parent's latest head.
type StaleLink struct {
	ParentNumber int
	ChildNumber  int
	Reason       string
}

// StackOverview represents a Combined Stack Preview across an ordered root-to-tip path.
type StackOverview struct {
	Repo       RepoRef
	Path       []PullRequestSummary
	Diff       string
	FilePRs    map[string][]int
	Threads    []StackThread
	StaleLinks []StaleLink
}

// StackApproveTarget identifies one PR layer to approve inside ApproveStack.
type StackApproveTarget struct {
	Number  int
	HeadSHA string
	Body    string
}

// StackApproveResult records the per-PR outcome of ApproveStack.
type StackApproveResult struct {
	Number   int
	Approved bool
	Skipped  bool
	Err      error
}

type gqlPRSummaryNode struct {
	Number          int    `json:"number"`
	Title           string `json:"title"`
	URL             string `json:"url"`
	State           string `json:"state"`
	IsDraft         bool   `json:"isDraft"`
	UpdatedAt       string `json:"updatedAt"`
	BaseRefName     string `json:"baseRefName"`
	HeadRefName     string `json:"headRefName"`
	BaseRefOid      string `json:"baseRefOid"`
	HeadRefOid      string `json:"headRefOid"`
	Additions       int    `json:"additions"`
	Deletions       int    `json:"deletions"`
	ChangedFiles    int    `json:"changedFiles"`
	ReviewDecision  string `json:"reviewDecision"`
	Author          *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatarUrl"`
	} `json:"author"`
	HeadRepository *struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"headRepository"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	ReviewThreads struct {
		Nodes []struct {
			IsResolved bool `json:"isResolved"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
}

func (n gqlPRSummaryNode) toSummary(viewerLogin string) PullRequestSummary {
	s := PullRequestSummary{
		Number:         n.Number,
		Title:          n.Title,
		URL:            n.URL,
		State:          n.State,
		IsDraft:        n.IsDraft,
		BaseRefName:    n.BaseRefName,
		HeadRefName:    n.HeadRefName,
		BaseSHA:        n.BaseRefOid,
		HeadSHA:        n.HeadRefOid,
		Additions:      n.Additions,
		Deletions:      n.Deletions,
		ChangedFiles:   n.ChangedFiles,
		ReviewDecision: ReviewDecision(n.ReviewDecision),
	}
	if t, err := time.Parse(time.RFC3339, n.UpdatedAt); err == nil {
		s.UpdatedAt = t
	}
	if n.Author != nil {
		s.Author = n.Author.Login
		s.AuthorAvatarURL = n.Author.AvatarURL
		if viewerLogin != "" && strings.EqualFold(n.Author.Login, viewerLogin) {
			s.AuthoredByViewer = true
		}
	}
	if n.HeadRepository != nil {
		s.HeadRepoFullName = n.HeadRepository.NameWithOwner
	}
	for _, lbl := range n.Labels.Nodes {
		if lbl.Name != "" {
			s.Labels = append(s.Labels, lbl.Name)
		}
	}
	if len(n.Commits.Nodes) > 0 && n.Commits.Nodes[0].Commit.StatusCheckRollup != nil {
		s.CheckState = CheckRollupState(n.Commits.Nodes[0].Commit.StatusCheckRollup.State)
	}
	for _, th := range n.ReviewThreads.Nodes {
		if !th.IsResolved {
			s.UnresolvedThreads++
		}
	}
	return s
}

const prSummaryFragment = `fragment PRSummaryFields on PullRequest {
  number title url state isDraft updatedAt
  baseRefName headRefName baseRefOid headRefOid
  additions deletions changedFiles reviewDecision
  author { login avatarUrl }
  headRepository { nameWithOwner }
  labels(first: 10) { nodes { name } }
  commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  reviewThreads(first: 100) { nodes { isResolved } }
}`

const listOpenPRsQuery = prSummaryFragment + `
query($owner:String!,$name:String!,$first:Int!,$after:String,$qReview:String!,$qMine:String!,$hasBranch:Boolean!,$headRef:String){
  viewer { login }
  repository(owner:$owner,name:$name) {
    defaultBranchRef { name }
    openPRs: pullRequests(states:[OPEN],first:$first,after:$after,orderBy:{field:UPDATED_AT,direction:DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { ...PRSummaryFields }
    }
    branchPR: pullRequests(states:[OPEN],headRefName:$headRef,first:5) @include(if:$hasBranch) {
      nodes { ...PRSummaryFields }
    }
  }
  reviewRequested: search(query:$qReview,type:ISSUE,first:50) {
    issueCount
    nodes { ... on PullRequest { ...PRSummaryFields } }
  }
  authored: search(query:$qMine,type:ISSUE,first:50) {
    nodes { ... on PullRequest { ...PRSummaryFields } }
  }
}`

const listClosedPRsQuery = prSummaryFragment + `
query($owner:String!,$name:String!,$first:Int!,$after:String){
  viewer { login }
  repository(owner:$owner,name:$name) {
    closedPRs: pullRequests(states:[CLOSED,MERGED],first:$first,after:$after,orderBy:{field:UPDATED_AT,direction:DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { ...PRSummaryFields }
    }
  }
}`

// ListPullRequests fetches open PRs (including server-side review-requested, authored,
// and current-branch PRs in a single aliased GraphQL round-trip) or lazy closed/merged PRs.
func (c *Client) ListPullRequests(ctx context.Context, repo RepoRef, opts ListOptions) (*PullRequestList, error) {
	if !repo.Valid() {
		return nil, fmt.Errorf("invalid repository reference %+v", repo)
	}
	first := opts.First
	if first <= 0 || first > 100 {
		first = 50
	}

	if opts.IncludeClosed {
		var resp struct {
			Viewer struct {
				Login string `json:"login"`
			} `json:"viewer"`
			Repository struct {
				ClosedPRs struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []gqlPRSummaryNode `json:"nodes"`
				} `json:"closedPRs"`
			} `json:"repository"`
		}
		vars := map[string]any{
			"owner": repo.Owner,
			"name":  repo.Name,
			"first": first,
		}
		if opts.ClosedAfter != "" {
			vars["after"] = opts.ClosedAfter
		}
		if err := c.DoGraphQL(ctx, repo.Host, listClosedPRsQuery, vars, &resp); err != nil {
			return nil, err
		}
		closed := make([]PullRequestSummary, 0, len(resp.Repository.ClosedPRs.Nodes))
		for _, n := range resp.Repository.ClosedPRs.Nodes {
			if n.Number > 0 {
				closed = append(closed, n.toSummary(resp.Viewer.Login))
			}
		}
		return &PullRequestList{
			Repo:            repo,
			ViewerLogin:     resp.Viewer.Login,
			Closed:          closed,
			HasNextClosed:   resp.Repository.ClosedPRs.PageInfo.HasNextPage,
			EndCursorClosed: resp.Repository.ClosedPRs.PageInfo.EndCursor,
			FetchedAt:       time.Now(),
		}, nil
	}

	vars := map[string]any{
		"owner":     repo.Owner,
		"name":      repo.Name,
		"first":     first,
		"qReview":   fmt.Sprintf("repo:%s is:pr is:open review-requested:@me", repo.FullName()),
		"qMine":     fmt.Sprintf("repo:%s is:pr is:open author:@me", repo.FullName()),
		"hasBranch": opts.CurrentBranch != "",
	}
	if opts.After != "" {
		vars["after"] = opts.After
	}
	if opts.CurrentBranch != "" {
		vars["headRef"] = opts.CurrentBranch
	}

	var resp struct {
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
		Repository struct {
			DefaultBranchRef *struct {
				Name string `json:"name"`
			} `json:"defaultBranchRef"`
			OpenPRs struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []gqlPRSummaryNode `json:"nodes"`
			} `json:"openPRs"`
			BranchPR struct {
				Nodes []gqlPRSummaryNode `json:"nodes"`
			} `json:"branchPR"`
		} `json:"repository"`
		ReviewRequested struct {
			IssueCount int                `json:"issueCount"`
			Nodes      []gqlPRSummaryNode `json:"nodes"`
		} `json:"reviewRequested"`
		Authored struct {
			Nodes []gqlPRSummaryNode `json:"nodes"`
		} `json:"authored"`
	}
	if err := c.DoGraphQL(ctx, repo.Host, listOpenPRsQuery, vars, &resp); err != nil {
		return nil, err
	}

	viewer := resp.Viewer.Login
	defaultBranch := ""
	if resp.Repository.DefaultBranchRef != nil {
		defaultBranch = resp.Repository.DefaultBranchRef.Name
	}

	byNum := make(map[int]PullRequestSummary)
	var order []int
	add := func(s PullRequestSummary) {
		if s.Number <= 0 {
			return
		}
		if prev, ok := byNum[s.Number]; ok {
			byNum[s.Number] = mergePRSummary(prev, s)
			return
		}
		order = append(order, s.Number)
		byNum[s.Number] = s
	}

	for _, n := range resp.Repository.OpenPRs.Nodes {
		add(n.toSummary(viewer))
	}
	var branchPR *PullRequestSummary
	for _, n := range resp.Repository.BranchPR.Nodes {
		if n.Number <= 0 {
			continue
		}
		s := n.toSummary(viewer)
		add(s)
		if branchPR == nil {
			cp := byNum[s.Number]
			branchPR = &cp
		}
	}
	for _, n := range resp.ReviewRequested.Nodes {
		if n.Number <= 0 {
			continue
		}
		s := n.toSummary(viewer)
		s.ReviewRequested = true
		add(s)
	}
	for _, n := range resp.Authored.Nodes {
		if n.Number <= 0 {
			continue
		}
		s := n.toSummary(viewer)
		s.AuthoredByViewer = true
		add(s)
	}

	open := make([]PullRequestSummary, 0, len(order))
	for _, num := range order {
		open = append(open, byNum[num])
	}
	if branchPR != nil {
		cp := byNum[branchPR.Number]
		branchPR = &cp
	}

	forest := BuildStacks(repo.FullName(), defaultBranch, open)
	return &PullRequestList{
		Repo:                 repo,
		DefaultBranch:        defaultBranch,
		ViewerLogin:          viewer,
		Open:                 open,
		BranchPR:             branchPR,
		ReviewRequestedCount: resp.ReviewRequested.IssueCount,
		HasNextOpen:          resp.Repository.OpenPRs.PageInfo.HasNextPage,
		EndCursorOpen:        resp.Repository.OpenPRs.PageInfo.EndCursor,
		Forest:               forest,
		FetchedAt:            time.Now(),
	}, nil
}

const findPRByBranchQuery = `query($owner:String!,$name:String!,$headRef:String!){
  repository(owner:$owner,name:$name) {
    pullRequests(states:[OPEN],headRefName:$headRef,first:1,orderBy:{field:UPDATED_AT,direction:DESC}) {
      nodes { number }
    }
  }
}`

// FindPRNumberForBranch resolves the most recent open PR number for branch.
func (c *Client) FindPRNumberForBranch(ctx context.Context, repo RepoRef, branch string) (int, error) {
	if !repo.Valid() {
		return 0, fmt.Errorf("invalid repository reference %+v", repo)
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return 0, fmt.Errorf("no checked-out branch to locate a pull request")
	}
	var resp struct {
		Repository struct {
			PullRequests struct {
				Nodes []struct {
					Number int `json:"number"`
				} `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	err := c.DoGraphQL(ctx, repo.Host, findPRByBranchQuery, map[string]any{
		"owner":   repo.Owner,
		"name":    repo.Name,
		"headRef": branch,
	}, &resp)
	if err != nil {
		return 0, err
	}
	if len(resp.Repository.PullRequests.Nodes) == 0 || resp.Repository.PullRequests.Nodes[0].Number <= 0 {
		return 0, fmt.Errorf("no open pull request found for branch %q", branch)
	}
	return resp.Repository.PullRequests.Nodes[0].Number, nil
}

const loadPRQuery = `query($owner:String!,$name:String!,$number:Int!,$threadCursor:String){
  viewer { login }
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      number title url state isDraft
      baseRefName headRefName baseRefOid headRefOid reviewDecision
      author { login }
      commits(first:100) {
        nodes {
          commit {
            oid messageHeadline
            authoredDate
            author { name user { login } }
            statusCheckRollup { state }
          }
        }
      }
      reviews(first:100) {
        nodes {
          author { login }
          submittedAt
          commit { oid }
        }
      }
      reviewThreads(first:100,after:$threadCursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id path line originalLine diffSide isResolved isOutdated
          comments(first:100) {
            nodes { author { login } body diffHunk }
          }
        }
      }
    }
  }
}`

const loadPRThreadsPageQuery = `query($owner:String!,$name:String!,$number:Int!,$threadCursor:String!){
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      headRefOid
      reviewThreads(first:100,after:$threadCursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id path line originalLine diffSide isResolved isOutdated
          comments(first:100) {
            nodes { author { login } body diffHunk }
          }
        }
      }
    }
  }
}`

type gqlThreadNode struct {
	Thread
	Comments struct {
		Nodes []Comment `json:"nodes"`
	} `json:"comments"`
}

// LoadPullRequest loads a single pull request using 2 concurrent HTTP calls:
// 1 consolidated GraphQL query (metadata, commits, reviews, checks, threads) and
// 1 ETag-cached REST raw diff fetch, plus conditional interval diff when previously reviewed.
func (c *Client) LoadPullRequest(ctx context.Context, repo RepoRef, number int) (*Review, error) {
	if !repo.Valid() || number < 1 {
		return nil, fmt.Errorf("invalid pull request %s #%d", repo.FullName(), number)
	}

	branchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		errOnce sync.Once
		firstEr error
		wg      sync.WaitGroup

		review   *Review
		fullDiff string
	)
	fail := func(err error) {
		if err == nil {
			return
		}
		errOnce.Do(func() {
			firstEr = err
			cancel()
		})
	}

	// Branch A: consolidated GraphQL metadata, commits, reviews, and paginated threads.
	wg.Add(1)
	safego.Go("github/loadPR/graphql", func() {
		defer wg.Done()
		var resp struct {
			Viewer struct {
				Login string `json:"login"`
			} `json:"viewer"`
			Repository struct {
				PullRequest *struct {
					Number         int    `json:"number"`
					Title          string `json:"title"`
					URL            string `json:"url"`
					State          string `json:"state"`
					IsDraft        bool   `json:"isDraft"`
					BaseRefName    string `json:"baseRefName"`
					HeadRefName    string `json:"headRefName"`
					BaseRefOid     string `json:"baseRefOid"`
					HeadRefOid     string `json:"headRefOid"`
					ReviewDecision string `json:"reviewDecision"`
					Author         *struct {
						Login string `json:"login"`
					} `json:"author"`
					Commits struct {
						Nodes []struct {
							Commit struct {
								Oid               string `json:"oid"`
								MessageHeadline   string `json:"messageHeadline"`
								AuthoredDate      string `json:"authoredDate"`
								Author            struct {
									Name string `json:"name"`
									User *struct {
										Login string `json:"login"`
									} `json:"user"`
								} `json:"author"`
								StatusCheckRollup *struct {
									State string `json:"state"`
								} `json:"statusCheckRollup"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
					Reviews struct {
						Nodes []struct {
							Author *struct {
								Login string `json:"login"`
							} `json:"author"`
							SubmittedAt string `json:"submittedAt"`
							Commit      *struct {
								Oid string `json:"oid"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"reviews"`
					ReviewThreads struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []gqlThreadNode `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}

		err := c.DoGraphQL(branchCtx, repo.Host, loadPRQuery, map[string]any{
			"owner":  repo.Owner,
			"name":   repo.Name,
			"number": number,
		}, &resp)
		if err != nil {
			fail(err)
			return
		}
		pr := resp.Repository.PullRequest
		if pr == nil {
			fail(fmt.Errorf("pull request #%d not found in %s", number, repo.FullName()))
			return
		}

		r := &Review{
			Repo:           repo,
			Number:         pr.Number,
			Title:          pr.Title,
			URL:            pr.URL,
			State:          pr.State,
			IsDraft:        pr.IsDraft,
			BaseRefName:    pr.BaseRefName,
			HeadRefName:    pr.HeadRefName,
			BaseSHA:        pr.BaseRefOid,
			HeadSHA:        pr.HeadRefOid,
			ReviewDecision: ReviewDecision(pr.ReviewDecision),
		}
		if pr.Author != nil {
			r.Author = pr.Author.Login
		}

		for _, cn := range pr.Commits.Nodes {
			cm := cn.Commit
			if cm.Oid == "" {
				continue
			}
			author := cm.Author.Name
			if cm.Author.User != nil && cm.Author.User.Login != "" {
				author = cm.Author.User.Login
			}
			r.Commits = append(r.Commits, PRCommit{
				SHA:     cm.Oid,
				Subject: strings.TrimSpace(cm.MessageHeadline),
				Author:  author,
				Date:    cm.AuthoredDate,
			})
			if cm.StatusCheckRollup != nil && cm.StatusCheckRollup.State != "" {
				r.CheckState = CheckRollupState(cm.StatusCheckRollup.State)
			}
		}

		viewer := strings.TrimSpace(resp.Viewer.Login)
		latestSubmitted := ""
		for _, rv := range pr.Reviews.Nodes {
			if rv.Author == nil || rv.Commit == nil || rv.SubmittedAt == "" || rv.Commit.Oid == "" {
				continue
			}
			if viewer != "" && strings.EqualFold(rv.Author.Login, viewer) && rv.SubmittedAt >= latestSubmitted {
				latestSubmitted = rv.SubmittedAt
				r.PreviousSHA = rv.Commit.Oid
			}
		}

		appendThreads := func(nodes []gqlThreadNode) {
			for _, n := range nodes {
				t := n.Thread
				t.Comments = n.Comments.Nodes
				r.Threads = append(r.Threads, t)
			}
		}
		appendThreads(pr.ReviewThreads.Nodes)

		hasNext := pr.ReviewThreads.PageInfo.HasNextPage
		cursor := pr.ReviewThreads.PageInfo.EndCursor
		for hasNext && cursor != "" {
			var pageResp struct {
				Repository struct {
					PullRequest struct {
						HeadRefOid    string `json:"headRefOid"`
						ReviewThreads struct {
							PageInfo struct {
								HasNextPage bool   `json:"hasNextPage"`
								EndCursor   string `json:"endCursor"`
							} `json:"pageInfo"`
							Nodes []gqlThreadNode `json:"nodes"`
						} `json:"reviewThreads"`
					} `json:"pullRequest"`
				} `json:"repository"`
			}
			if err := c.DoGraphQL(branchCtx, repo.Host, loadPRThreadsPageQuery, map[string]any{
				"owner":        repo.Owner,
				"name":         repo.Name,
				"number":       number,
				"threadCursor": cursor,
			}, &pageResp); err != nil {
				fail(err)
				return
			}
			if pageResp.Repository.PullRequest.HeadRefOid != r.HeadSHA {
				fail(fmt.Errorf("pull request changed while loading discussions; reload to review the latest head"))
				return
			}
			appendThreads(pageResp.Repository.PullRequest.ReviewThreads.Nodes)
			hasNext = pageResp.Repository.PullRequest.ReviewThreads.PageInfo.HasNextPage
			cursor = pageResp.Repository.PullRequest.ReviewThreads.PageInfo.EndCursor
		}

		// Conditional interval diff since viewer's previous review commit.
		if r.PreviousSHA != "" && r.PreviousSHA != r.HeadSHA {
			if branchCtx.Err() != nil {
				return
			}
			var cmp struct {
				Status string `json:"status"`
			}
			cmpPath := fmt.Sprintf("/repos/%s/compare/%s...%s?per_page=1", repo.FullName(), r.PreviousSHA, r.HeadSHA)
			_, cmpErr := c.DoREST(branchCtx, repo.Host, http.MethodGet, cmpPath, "", nil, &cmp)
			if cmpErr != nil && branchCtx.Err() != nil {
				fail(branchCtx.Err())
				return
			}
			if cmpErr != nil || strings.TrimSpace(cmp.Status) != "ahead" {
				r.IntervalError = "Previous review commit is unavailable or no longer an ancestor"
			} else {
				diffPath := fmt.Sprintf("/repos/%s/compare/%s...%s", repo.FullName(), r.PreviousSHA, r.HeadSHA)
				raw, diffErr := c.DoREST(branchCtx, repo.Host, http.MethodGet, diffPath, "application/vnd.github.diff", nil, nil)
				if diffErr != nil && branchCtx.Err() != nil {
					fail(branchCtx.Err())
					return
				}
				if diffErr != nil {
					r.IntervalError = diffErr.Error()
				} else {
					r.IntervalDiff = string(raw)
				}
			}
		}

		review = r
	})

	// Branch B: parallel ETag-cached raw PR diff fetch.
	wg.Add(1)
	safego.Go("github/loadPR/diff", func() {
		defer wg.Done()
		diffPath := fmt.Sprintf("/repos/%s/pulls/%d", repo.FullName(), number)
		raw, err := c.DoREST(branchCtx, repo.Host, http.MethodGet, diffPath, "application/vnd.github.diff", nil, nil)
		if err != nil {
			fail(err)
			return
		}
		fullDiff = string(raw)
	})

	wg.Wait()
	if firstEr != nil {
		return nil, firstEr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	review.Diff = fullDiff
	return review, nil
}

// LoadCommitDiff fetches the unified diff for a single commit in repo (ETag cached).
func (c *Client) LoadCommitDiff(ctx context.Context, repo RepoRef, sha string) (string, error) {
	if !repo.Valid() || strings.TrimSpace(sha) == "" {
		return "", fmt.Errorf("missing repository or commit sha")
	}
	path := fmt.Sprintf("/repos/%s/commits/%s", repo.FullName(), strings.TrimSpace(sha))
	raw, err := c.DoREST(ctx, repo.Host, http.MethodGet, path, "application/vnd.github.diff", nil, nil)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// LoadStackOverview builds a Combined Stack Preview for an ordered root-to-tip path:
// 1 batch aliased GraphQL query for per-PR files, latest SHAs, and unresolved threads,
// 1 ETag-cached net combined diff compare(root.BaseSHA...tip.HeadSHA), and
// concurrent stale ancestry checks whenever child.BaseSHA != parent.HeadSHA.
func (c *Client) LoadStackOverview(ctx context.Context, repo RepoRef, path []PullRequestSummary) (*StackOverview, error) {
	if !repo.Valid() {
		return nil, fmt.Errorf("invalid repository reference %+v", repo)
	}
	if len(path) < 2 {
		return nil, fmt.Errorf("stack overview requires at least 2 pull requests")
	}

	// Build a single aliased GraphQL query for all PRs in the stack path.
	var qb strings.Builder
	qb.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
	for i, pr := range path {
		fmt.Fprintf(&qb,
			"p%d:pullRequest(number:%d){number title url state isDraft baseRefName headRefName baseRefOid headRefOid reviewDecision author{login} files(first:100){nodes{path}} reviewThreads(first:100){nodes{id path line originalLine diffSide isResolved isOutdated comments(first:100){nodes{author{login} body diffHunk}}}}}",
			i, pr.Number,
		)
	}
	qb.WriteString("}}")

	type batchPRNode struct {
		Number         int    `json:"number"`
		Title          string `json:"title"`
		URL            string `json:"url"`
		State          string `json:"state"`
		IsDraft        bool   `json:"isDraft"`
		BaseRefName    string `json:"baseRefName"`
		HeadRefName    string `json:"headRefName"`
		BaseRefOid     string `json:"baseRefOid"`
		HeadRefOid     string `json:"headRefOid"`
		ReviewDecision string `json:"reviewDecision"`
		Author         *struct {
			Login string `json:"login"`
		} `json:"author"`
		Files struct {
			Nodes []struct {
				Path string `json:"path"`
			} `json:"nodes"`
		} `json:"files"`
		ReviewThreads struct {
			Nodes []gqlThreadNode `json:"nodes"`
		} `json:"reviewThreads"`
	}

	var batchResp struct {
		Repository map[string]*batchPRNode `json:"repository"`
	}
	if err := c.DoGraphQL(ctx, repo.Host, qb.String(), map[string]any{
		"owner": repo.Owner,
		"name":  repo.Name,
	}, &batchResp); err != nil {
		return nil, err
	}

	refreshed := make([]PullRequestSummary, len(path))
	filePRs := make(map[string][]int)
	var unresolved []StackThread

	for i, orig := range path {
		key := "p" + strconv.Itoa(i)
		node := batchResp.Repository[key]
		if node == nil {
			return nil, fmt.Errorf("pull request #%d not found while loading stack overview", orig.Number)
		}
		cur := orig
		cur.Number = node.Number
		cur.Title = node.Title
		cur.URL = node.URL
		cur.State = node.State
		cur.IsDraft = node.IsDraft
		cur.BaseRefName = node.BaseRefName
		cur.HeadRefName = node.HeadRefName
		cur.BaseSHA = node.BaseRefOid
		cur.HeadSHA = node.HeadRefOid
		cur.ReviewDecision = ReviewDecision(node.ReviewDecision)
		if node.Author != nil {
			cur.Author = node.Author.Login
		}
		refreshed[i] = cur

		for _, f := range node.Files.Nodes {
			if f.Path == "" {
				continue
			}
			if !slices.Contains(filePRs[f.Path], node.Number) {
				filePRs[f.Path] = append(filePRs[f.Path], node.Number)
			}
		}
		for _, tn := range node.ReviewThreads.Nodes {
			if tn.IsResolved {
				continue
			}
			t := tn.Thread
			t.Comments = tn.Comments.Nodes
			unresolved = append(unresolved, StackThread{PRNumber: node.Number, Thread: t})
		}
	}

	rootBase := refreshed[0].BaseSHA
	tipHead := refreshed[len(refreshed)-1].HeadSHA
	if rootBase == "" || tipHead == "" {
		return nil, fmt.Errorf("missing base or head commit SHA for stack compare")
	}

	branchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		netDiff string
		diffErr error
		stales  []StaleLink
	)

	// Fetch net combined diff compare(rootBase...tipHead).
	wg.Add(1)
	safego.Go("github/stackOverview/diff", func() {
		defer wg.Done()
		cmpPath := fmt.Sprintf("/repos/%s/compare/%s...%s", repo.FullName(), rootBase, tipHead)
		raw, err := c.DoREST(branchCtx, repo.Host, http.MethodGet, cmpPath, "application/vnd.github.diff", nil, nil)
		if err != nil {
			diffErr = err
			cancel()
			return
		}
		netDiff = string(raw)
	})

	// Verify parent -> child ancestry for every adjacent pair whose base SHA != parent head SHA.
	for i := 0; i < len(refreshed)-1; i++ {
		parent := refreshed[i]
		child := refreshed[i+1]
		if parent.HeadSHA == "" || child.HeadSHA == "" || child.BaseSHA == parent.HeadSHA {
			continue
		}
		wg.Add(1)
		safego.Go("github/stackOverview/staleCheck", func() {
			defer wg.Done()
			var cmp struct {
				Status string `json:"status"`
			}
			cmpPath := fmt.Sprintf("/repos/%s/compare/%s...%s?per_page=1", repo.FullName(), parent.HeadSHA, child.HeadSHA)
			_, err := c.DoREST(branchCtx, repo.Host, http.MethodGet, cmpPath, "", nil, &cmp)
			if err != nil && branchCtx.Err() != nil {
				return
			}
			status := strings.TrimSpace(cmp.Status)
			if err != nil || (status != "ahead" && status != "identical") {
				reason := fmt.Sprintf("#%d is behind #%d (needs rebase)", child.Number, parent.Number)
				if status != "" {
					reason = fmt.Sprintf("#%d is %s relative to #%d (needs rebase)", child.Number, status, parent.Number)
				}
				mu.Lock()
				stales = append(stales, StaleLink{
					ParentNumber: parent.Number,
					ChildNumber:  child.Number,
					Reason:       reason,
				})
				mu.Unlock()
			}
		})
	}

	wg.Wait()
	if diffErr != nil {
		return nil, diffErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Deterministic ordering for stale links matching stack order.
	slices.SortFunc(stales, func(a, b StaleLink) int {
		if a.ParentNumber != b.ParentNumber {
			return a.ParentNumber - b.ParentNumber
		}
		return a.ChildNumber - b.ChildNumber
	})

	return &StackOverview{
		Repo:       repo,
		Path:       refreshed,
		Diff:       netDiff,
		FilePRs:    filePRs,
		Threads:    unresolved,
		StaleLinks: stales,
	}, nil
}

// SubmitReview validates inline comment coordinates, checks that the remote head
// still matches r.HeadSHA, and publishes a GitHub pull request review.
func (c *Client) SubmitReview(ctx context.Context, r *Review, event, body string, comments []Draft) error {
	if r == nil || !r.Repo.Valid() || r.Number < 1 {
		return fmt.Errorf("missing pull request review context")
	}
	switch event {
	case "COMMENT", "APPROVE", "REQUEST_CHANGES":
	default:
		return fmt.Errorf("unknown review event %q", event)
	}
	var lines []map[string]any
	for _, d := range comments {
		if d.Path == "" || d.Line < 1 || (d.StartLine != 0 && (d.StartLine < 1 || d.StartLine > d.Line)) || (d.Side != "LEFT" && d.Side != "RIGHT") || strings.TrimSpace(d.Body) == "" {
			return fmt.Errorf("inline comment needs a path, positive line, LEFT or RIGHT side, and text")
		}
		entry := map[string]any{"path": d.Path, "side": d.Side, "line": d.Line, "body": d.Body}
		if d.StartLine > 0 && d.StartLine < d.Line {
			entry["start_line"] = d.StartLine
			entry["start_side"] = d.Side
		}
		lines = append(lines, entry)
	}

	prEndpoint := fmt.Sprintf("/repos/%s/pulls/%d", r.Repo.FullName(), r.Number)
	var remotePR struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	// Bypass ETag cache? Even if cached, GitHub validates ETag server-side and returns 200 on head change.
	if _, err := c.DoREST(ctx, r.Repo.Host, http.MethodGet, prEndpoint, "", nil, &remotePR); err != nil {
		return err
	}
	if strings.TrimSpace(remotePR.Head.SHA) != r.HeadSHA {
		return fmt.Errorf("pull request head changed; reload before submitting")
	}

	payload := map[string]any{"commit_id": r.HeadSHA, "event": event, "body": body}
	if len(lines) > 0 {
		payload["comments"] = lines
	}
	if _, err := c.DoREST(ctx, r.Repo.Host, http.MethodPost, prEndpoint+"/reviews", "", payload, nil); err != nil {
		return err
	}
	c.InvalidateRepo(r.Repo)
	return nil
}

// SetThreadResolved resolves or unresolves a review discussion thread on GitHub.
func (c *Client) SetThreadResolved(ctx context.Context, r *Review, id string, resolved bool) error {
	if r == nil || !r.Repo.Valid() {
		return fmt.Errorf("missing pull request review context")
	}
	found := false
	for _, t := range r.Threads {
		if t.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("thread not found in this pull request")
	}
	op := "unresolveReviewThread"
	if resolved {
		op = "resolveReviewThread"
	}
	mutation := fmt.Sprintf("mutation($id:ID!){%s(input:{threadId:$id}){thread{id}}}", op)
	if err := c.DoGraphQL(ctx, r.Repo.Host, mutation, map[string]any{"id": id}, nil); err != nil {
		return err
	}
	c.InvalidateRepo(r.Repo)
	return nil
}

const replyThreadMutation = `mutation($id:ID!,$body:String!){addPullRequestReviewThreadReply(input:{pullRequestReviewThreadId:$id,body:$body}){comment{body author{login}}}}`

// ReplyThread posts a reply to an existing review discussion thread on GitHub.
func (c *Client) ReplyThread(ctx context.Context, r *Review, id, body string) (Comment, error) {
	if r == nil || !r.Repo.Valid() {
		return Comment{}, fmt.Errorf("missing pull request review context")
	}
	if strings.TrimSpace(body) == "" {
		return Comment{}, fmt.Errorf("reply body cannot be empty")
	}
	found := false
	for _, t := range r.Threads {
		if t.ID == id {
			found = true
			break
		}
	}
	if !found {
		return Comment{}, fmt.Errorf("thread not found in this pull request")
	}
	var data struct {
		AddPullRequestReviewThreadReply struct {
			Comment Comment `json:"comment"`
		} `json:"addPullRequestReviewThreadReply"`
	}
	err := c.DoGraphQL(ctx, r.Repo.Host, replyThreadMutation, map[string]any{
		"id":   id,
		"body": body,
	}, &data)
	if err != nil {
		return Comment{}, err
	}
	if data.AddPullRequestReviewThreadReply.Comment.Body == "" {
		return Comment{}, fmt.Errorf("GitHub did not return the created reply")
	}
	c.InvalidateRepo(r.Repo)
	return data.AddPullRequestReviewThreadReply.Comment, nil
}

// ApproveStack approves each target PR in order after verifying its remote head SHA.
// Failures on individual PRs are reported per item and never masked as full success.
func (c *Client) ApproveStack(ctx context.Context, repo RepoRef, targets []StackApproveTarget) []StackApproveResult {
	results := make([]StackApproveResult, len(targets))
	if !repo.Valid() {
		for i, t := range targets {
			results[i] = StackApproveResult{Number: t.Number, Err: fmt.Errorf("invalid repository reference")}
		}
		return results
	}
	for i, target := range targets {
		if target.Number < 1 || strings.TrimSpace(target.HeadSHA) == "" {
			results[i] = StackApproveResult{Number: target.Number, Skipped: true, Err: fmt.Errorf("missing PR number or head SHA")}
			continue
		}
		if ctx.Err() != nil {
			results[i] = StackApproveResult{Number: target.Number, Err: ctx.Err()}
			continue
		}
		r := &Review{Repo: repo, Number: target.Number, HeadSHA: target.HeadSHA}
		err := c.SubmitReview(ctx, r, "APPROVE", target.Body, nil)
		if err != nil {
			results[i] = StackApproveResult{Number: target.Number, Err: err}
		} else {
			results[i] = StackApproveResult{Number: target.Number, Approved: true}
		}
	}
	c.InvalidateRepo(repo)
	return results
}
