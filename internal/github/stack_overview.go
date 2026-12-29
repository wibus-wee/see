package github

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"see/internal/safego"
)

const stackPRFilesPageQuery = `query($owner:String!,$name:String!,$number:Int!,$after:String!){
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      files(first:100,after:$after) {
        pageInfo { hasNextPage endCursor }
        nodes { path }
      }
    }
  }
}`

const stackPRThreadsPageQuery = `query($owner:String!,$name:String!,$number:Int!,$after:String!){
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      reviewThreads(first:100,after:$after) {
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

// LoadStackOverview builds a Combined Stack Preview for an ordered root-to-tip path:
// 1 batch aliased GraphQL query for per-PR files, latest SHAs, and unresolved threads
// (paginating files/threads if >100), 1 ETag-cached net combined diff
// compare(root.BaseSHA...tip.HeadSHA), and concurrent stale ancestry checks whenever
// child.BaseSHA != parent.HeadSHA.
func (c *Client) LoadStackOverview(ctx context.Context, repo RepoRef, path []PullRequestSummary) (*StackOverview, error) {
	if !repo.Valid() {
		return nil, fmt.Errorf("invalid repository reference %+v", repo)
	}
	if len(path) < 2 {
		return nil, fmt.Errorf("stack overview requires at least 2 pull requests")
	}
	for _, pr := range path {
		if pr.Number < 1 {
			return nil, fmt.Errorf("invalid pull request number %d in stack path", pr.Number)
		}
	}

	// Build a single aliased GraphQL query for all PRs in the stack path.
	var qb strings.Builder
	qb.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
	for i, pr := range path {
		fmt.Fprintf(&qb,
			"p%d:pullRequest(number:%d){number title url state isDraft baseRefName headRefName baseRefOid headRefOid reviewDecision author{login} files(first:100){pageInfo{hasNextPage endCursor} nodes{path}} reviewThreads(first:100){pageInfo{hasNextPage endCursor} nodes{id path line originalLine diffSide isResolved isOutdated comments(first:100){nodes{author{login} body diffHunk}}}}}",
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
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
			Nodes []struct {
				Path string `json:"path"`
			} `json:"nodes"`
		} `json:"files"`
		ReviewThreads struct {
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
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
	pathPos := make(map[int]int, len(path))

	addFile := func(p string, prNum int) {
		if p == "" {
			return
		}
		if !slices.Contains(filePRs[p], prNum) {
			filePRs[p] = append(filePRs[p], prNum)
		}
	}
	addThreads := func(prNum int, nodes []gqlThreadNode) {
		for _, tn := range nodes {
			if tn.IsResolved {
				continue
			}
			t := tn.Thread
			t.Comments = tn.Comments.Nodes
			unresolved = append(unresolved, StackThread{PRNumber: prNum, Thread: t})
		}
	}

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
		pathPos[cur.Number] = i

		for _, f := range node.Files.Nodes {
			addFile(f.Path, node.Number)
		}
		hasNextFiles := node.Files.PageInfo.HasNextPage
		fileCursor := node.Files.PageInfo.EndCursor
		for hasNextFiles && fileCursor != "" {
			var fResp struct {
				Repository struct {
					PullRequest struct {
						Files struct {
							PageInfo struct {
								HasNextPage bool   `json:"hasNextPage"`
								EndCursor   string `json:"endCursor"`
							} `json:"pageInfo"`
							Nodes []struct {
								Path string `json:"path"`
							} `json:"nodes"`
						} `json:"files"`
					} `json:"pullRequest"`
				} `json:"repository"`
			}
			if err := c.DoGraphQL(ctx, repo.Host, stackPRFilesPageQuery, map[string]any{
				"owner":  repo.Owner,
				"name":   repo.Name,
				"number": node.Number,
				"after":  fileCursor,
			}, &fResp); err != nil {
				return nil, err
			}
			for _, f := range fResp.Repository.PullRequest.Files.Nodes {
				addFile(f.Path, node.Number)
			}
			hasNextFiles = fResp.Repository.PullRequest.Files.PageInfo.HasNextPage
			fileCursor = fResp.Repository.PullRequest.Files.PageInfo.EndCursor
		}

		addThreads(node.Number, node.ReviewThreads.Nodes)
		hasNextThreads := node.ReviewThreads.PageInfo.HasNextPage
		threadCursor := node.ReviewThreads.PageInfo.EndCursor
		for hasNextThreads && threadCursor != "" {
			var tResp struct {
				Repository struct {
					PullRequest struct {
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
			if err := c.DoGraphQL(ctx, repo.Host, stackPRThreadsPageQuery, map[string]any{
				"owner":  repo.Owner,
				"name":   repo.Name,
				"number": node.Number,
				"after":  threadCursor,
			}, &tResp); err != nil {
				return nil, err
			}
			addThreads(node.Number, tResp.Repository.PullRequest.ReviewThreads.Nodes)
			hasNextThreads = tResp.Repository.PullRequest.ReviewThreads.PageInfo.HasNextPage
			threadCursor = tResp.Repository.PullRequest.ReviewThreads.PageInfo.EndCursor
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
			if err != nil || status == "" {
				mu.Lock()
				stales = append(stales, StaleLink{
					ParentNumber: parent.Number,
					ChildNumber:  child.Number,
					Reason:       fmt.Sprintf("Could not verify whether #%d includes #%d's latest commit", child.Number, parent.Number),
				})
				mu.Unlock()
				return
			}
			if status != "ahead" && status != "identical" {
				mu.Lock()
				stales = append(stales, StaleLink{
					ParentNumber: parent.Number,
					ChildNumber:  child.Number,
					Reason:       fmt.Sprintf("#%d is %s relative to #%d (needs rebase)", child.Number, status, parent.Number),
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

	// Deterministic ordering matching stack path order (root -> tip).
	slices.SortFunc(stales, func(a, b StaleLink) int {
		pa, pb := pathPos[a.ParentNumber], pathPos[b.ParentNumber]
		if pa != pb {
			return pa - pb
		}
		return pathPos[a.ChildNumber] - pathPos[b.ChildNumber]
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
