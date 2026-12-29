// Package prreview reads and submits GitHub pull request reviews through gh.
package prreview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"see/internal/proc"
	"see/internal/safego"
	"strconv"
	"strings"
	"sync"
)

type PRCommit struct {
	SHA     string
	Subject string
	Author  string
	Date    string
}

type Review struct {
	Author, BaseRefName, HeadRefName, State, IntervalError        string
	Number                                                        int
	Title, URL, BaseSHA, HeadSHA, PreviousSHA, Diff, IntervalDiff string
	Threads                                                       []Thread
	Commits                                                       []PRCommit
	dir, repo, host                                               string
}
type Thread struct {
	ID, Path               string
	Line, OriginalLine     int
	DiffSide               string
	IsResolved, IsOutdated bool
	Comments               []Comment
}
type Comment struct {
	OriginalDiffHunk string `json:"diffHunk"`
	Body             string
	Author           struct{ Login string }
}
type Draft struct {
	Path, Side, Body string
	StartLine, Line  int
}

func resolveGH(dir string) (string, error) {
	path, err := exec.LookPath("gh")
	if err != nil {
		return "", err
	}
	if err = proc.ValidateExecutable(dir, path); err != nil {
		return "", err
	}
	return path, nil
}

func (r *Review) run(ctx context.Context, input any, args ...string) (string, error) {
	path, err := resolveGH(r.dir)
	if err != nil {
		return "", err
	}
	return r.runPath(ctx, path, input, args...)
}

func (r *Review) runPath(ctx context.Context, path string, input any, args ...string) (string, error) {
	c := proc.CommandContext(ctx, path, args...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	if input != nil {
		b, e := json.Marshal(input)
		if e != nil {
			return "", e
		}
		c.Stdin = bytes.NewReader(b)
	}
	stdout := bounded{limit: 32 << 20}
	stderr := proc.NewTail(8192, c.Env)
	c.Stdout = &stdout
	c.Stderr = stderr
	e := c.Run()
	if stdout.overflow {
		return "", fmt.Errorf("GitHub response exceeds 32 MiB")
	}
	b := stdout.buf
	if e != nil {
		return "", fmt.Errorf("gh %s: %w: %s", args[0], e, strings.TrimSpace(stderr.String()))
	}
	return string(b), nil
}

type bounded struct {
	buf      []byte
	limit    int
	overflow bool
}

func (b *bounded) Write(p []byte) (int, error) {
	n := len(p)
	if n > b.limit-len(b.buf) {
		p = p[:b.limit-len(b.buf)]
		b.overflow = true
	}
	b.buf = append(b.buf, p...)
	return n, nil
}
func (r *Review) api(ctx context.Context, input any, args ...string) (string, error) {
	path, err := resolveGH(r.dir)
	if err != nil {
		return "", err
	}
	return r.apiPath(ctx, path, input, args...)
}
func (r *Review) apiPath(ctx context.Context, path string, input any, args ...string) (string, error) {
	a := []string{"api", "--hostname", r.host}
	if input != nil {
		a = append(a, "--input", "-")
	}
	return r.runPath(ctx, path, input, append(a, args...)...)
}
func Load(ctx context.Context, dir string, number int) (*Review, error) {
	ghPath, e := resolveGH(dir)
	if e != nil {
		return nil, e
	}
	r := &Review{dir: dir}
	a := []string{"pr", "view"}
	if number != 0 {
		a = append(a, strconv.Itoa(number))
	}
	s, e := r.runPath(ctx, ghPath, nil, append(a, "--json", "number,title,url,baseRefOid,headRefOid,author,baseRefName,headRefName,state")...)
	if e != nil {
		return nil, e
	}
	var p struct {
		Author                             struct{ Login string }
		BaseRefName, HeadRefName, State    string
		Number                             int
		Title, URL, BaseRefOid, HeadRefOid string
	}
	if e = json.Unmarshal([]byte(s), &p); e != nil {
		return nil, e
	}
	u, e := url.Parse(p.URL)
	if e != nil {
		return nil, e
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" || u.Host == "" {
		return nil, fmt.Errorf("unexpected pull request URL %q", p.URL)
	}
	r.repo = strings.Join(parts[:2], "/")
	r.host = u.Host
	r.Number, r.Title, r.URL, r.BaseSHA, r.HeadSHA = p.Number, p.Title, p.URL, p.BaseRefOid, p.HeadRefOid
	r.Author, r.BaseRefName, r.HeadRefName, r.State = p.Author.Login, p.BaseRefName, p.HeadRefName, p.State

	branchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		errOnce       sync.Once
		firstErr      error
		wg            sync.WaitGroup
		fullDiff      string
		threads       []Thread
		commits       []PRCommit
		previousSHA   string
		intervalDiff  string
		intervalError string
	)
	fail := func(err error) {
		if err == nil {
			return
		}
		errOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}

	// Branch A: fetch full compare diff.
	wg.Add(1)
	safego.Go("prreview/diff", func() {
		defer wg.Done()
		diff, err := r.apiPath(branchCtx, ghPath, nil, "-H", "Accept: application/vnd.github.diff", "repos/"+r.repo+"/compare/"+r.BaseSHA+"..."+r.HeadSHA)
		if err != nil {
			fail(err)
			return
		}
		fullDiff = diff
	})

	// Branch B: fetch paginated GraphQL review threads and verify head SHA.
	wg.Add(1)
	safego.Go("prreview/threads", func() {
		defer wg.Done()
		raw, err := r.apiPath(branchCtx, ghPath, nil, "graphql", "--paginate", "--slurp", "-f", "query="+threadQuery, "-f", "owner="+parts[0], "-f", "repo="+parts[1], "-F", "number="+strconv.Itoa(r.Number))
		if err != nil {
			fail(err)
			return
		}
		var responses []struct {
			Data struct {
				Repository struct {
					PullRequest struct {
						HeadRefOid    string
						ReviewThreads struct {
							Nodes []struct {
								Thread
								Comments struct{ Nodes []Comment }
							}
						}
					}
				}
			}
		}
		if err = json.Unmarshal([]byte(raw), &responses); err != nil {
			fail(err)
			return
		}
		var loaded []Thread
		for _, res := range responses {
			if res.Data.Repository.PullRequest.HeadRefOid != r.HeadSHA {
				fail(fmt.Errorf("pull request changed while loading discussions; reload to review the latest head"))
				return
			}
			for _, n := range res.Data.Repository.PullRequest.ReviewThreads.Nodes {
				n.Thread.Comments = n.Comments.Nodes
				loaded = append(loaded, n.Thread)
			}
		}
		threads = loaded
	})

	// Branch C: fetch viewer login and reviews concurrently, then conditional interval compare.
	wg.Add(1)
	safego.Go("prreview/reviews", func() {
		defer wg.Done()
		var (
			login      string
			reviewsRaw string
			loginErr   error
			reviewsErr error
			cwg        sync.WaitGroup
		)
		cwg.Add(2)
		safego.Go("prreview/login", func() {
			defer cwg.Done()
			login, loginErr = r.apiPath(branchCtx, ghPath, nil, "user", "--jq", ".login")
			if loginErr != nil {
				fail(loginErr)
			}
		})
		safego.Go("prreview/review-list", func() {
			defer cwg.Done()
			reviewsRaw, reviewsErr = r.apiPath(branchCtx, ghPath, nil, "--paginate", "--slurp", r.endpoint()+"/reviews?per_page=100")
			if reviewsErr != nil {
				fail(reviewsErr)
			}
		})
		cwg.Wait()
		if loginErr != nil || reviewsErr != nil {
			return
		}
		var pages [][]struct {
			User      struct{ Login string }
			Commit    string `json:"commit_id"`
			Submitted string `json:"submitted_at"`
		}
		if err := json.Unmarshal([]byte(reviewsRaw), &pages); err != nil {
			fail(err)
			return
		}
		latest := ""
		for _, page := range pages {
			for _, v := range page {
				if strings.EqualFold(v.User.Login, strings.TrimSpace(login)) && v.Submitted != "" && v.Submitted >= latest && v.Commit != "" {
					latest = v.Submitted
					previousSHA = v.Commit
				}
			}
		}
		if previousSHA != "" && previousSHA != r.HeadSHA {
			if branchCtx.Err() != nil {
				return
			}
			status, err := r.apiPath(branchCtx, ghPath, nil, "repos/"+r.repo+"/compare/"+previousSHA+"..."+r.HeadSHA+"?per_page=1", "--jq", ".status")
			if err != nil && branchCtx.Err() != nil {
				fail(branchCtx.Err())
				return
			}
			if err != nil || strings.TrimSpace(status) != "ahead" {
				intervalError = "Previous review commit is unavailable or no longer an ancestor"
			} else {
				diff, err := r.apiPath(branchCtx, ghPath, nil, "-H", "Accept: application/vnd.github.diff", "repos/"+r.repo+"/compare/"+previousSHA+"..."+r.HeadSHA)
				if err != nil && branchCtx.Err() != nil {
					fail(branchCtx.Err())
					return
				}
				if err != nil {
					intervalError = err.Error()
				} else {
					intervalDiff = diff
				}
			}
		}
	})

	// Branch D: fetch PR commits metadata (paginated, best-effort so older mocks keep working).
	wg.Add(1)
	safego.Go("prreview/commits", func() {
		defer wg.Done()
		raw, err := r.apiPath(branchCtx, ghPath, nil, "--paginate", "--slurp", r.endpoint()+"/commits?per_page=100")
		if err != nil || strings.TrimSpace(raw) == "" {
			return
		}
		type commitItem struct {
			SHA    string `json:"sha"`
			Commit struct {
				Message string `json:"message"`
				Author  struct {
					Name string `json:"name"`
					Date string `json:"date"`
				} `json:"author"`
			} `json:"commit"`
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
		}
		var items []commitItem
		var pages [][]commitItem
		if err := json.Unmarshal([]byte(raw), &pages); err == nil {
			for _, page := range pages {
				items = append(items, page...)
			}
		} else if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return
		}
		loaded := make([]PRCommit, 0, len(items))
		for _, it := range items {
			if it.SHA == "" {
				continue
			}
			subj, _, _ := strings.Cut(it.Commit.Message, "\n")
			author := it.Author.Login
			if author == "" {
				author = it.Commit.Author.Name
			}
			loaded = append(loaded, PRCommit{
				SHA:     it.SHA,
				Subject: strings.TrimSpace(subj),
				Author:  author,
				Date:    it.Commit.Author.Date,
			})
		}
		commits = loaded
	})

	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Diff = fullDiff
	r.Threads = threads
	r.Commits = commits
	r.PreviousSHA = previousSHA
	r.IntervalDiff = intervalDiff
	r.IntervalError = intervalError
	return r, nil
}

const threadQuery = `query($owner:String!,$repo:String!,$number:Int!,$endCursor:String){repository(owner:$owner,name:$repo){pullRequest(number:$number){headRefOid reviewThreads(first:100,after:$endCursor){nodes{id path line originalLine diffSide isResolved isOutdated comments(first:100){nodes{author{login} body diffHunk}}} pageInfo{hasNextPage endCursor}}}}}`

func (r *Review) endpoint() string { return fmt.Sprintf("repos/%s/pulls/%d", r.repo, r.Number) }
func (r *Review) Submit(ctx context.Context, event, body string, comments []Draft) error {
	switch event {
	case "COMMENT", "APPROVE", "REQUEST_CHANGES":
	default:
		return fmt.Errorf("unknown review event %q", event)
	}
	var lines []map[string]any
	for _, c := range comments {
		if c.Path == "" || c.Line < 1 || (c.StartLine != 0 && (c.StartLine < 1 || c.StartLine > c.Line)) || (c.Side != "LEFT" && c.Side != "RIGHT") || strings.TrimSpace(c.Body) == "" {
			return fmt.Errorf("inline comment needs a path, positive line, LEFT or RIGHT side, and text")
		}
		entry := map[string]any{"path": c.Path, "side": c.Side, "line": c.Line, "body": c.Body}
		if c.StartLine > 0 && c.StartLine < c.Line {
			entry["start_line"] = c.StartLine
			entry["start_side"] = c.Side
		}
		lines = append(lines, entry)
	}
	p := map[string]any{"commit_id": r.HeadSHA, "event": event, "body": body}
	if len(lines) > 0 {
		p["comments"] = lines
	}
	head, e := r.api(ctx, nil, r.endpoint(), "--jq", ".head.sha")
	if e != nil {
		return e
	}
	if strings.TrimSpace(head) != r.HeadSHA {
		return fmt.Errorf("pull request head changed; reload before submitting")
	}
	_, e = r.api(ctx, p, r.endpoint()+"/reviews")
	return e
}
func (r *Review) SetResolved(ctx context.Context, id string, resolved bool) error {
	for _, t := range r.Threads {
		if t.ID == id {
			op := "unresolveReviewThread"
			if resolved {
				op = "resolveReviewThread"
			}
			_, e := r.api(ctx, nil, "graphql", "-f", "query=mutation($id:ID!){"+op+"(input:{threadId:$id}){thread{id}}}", "-f", "id="+id)
			return e
		}
	}
	return fmt.Errorf("thread not found in this pull request")
}

const replyThreadMutation = `mutation($id:ID!,$body:String!){addPullRequestReviewThreadReply(input:{pullRequestReviewThreadId:$id,body:$body}){comment{body author{login}}}}`

func (r *Review) ReplyThread(ctx context.Context, id, body string) (Comment, error) {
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
	payload := map[string]any{
		"query": replyThreadMutation,
		"variables": map[string]any{
			"id":   id,
			"body": body,
		},
	}
	raw, e := r.api(ctx, payload, "graphql")
	if e != nil {
		return Comment{}, e
	}
	var resp struct {
		Data struct {
			AddPullRequestReviewThreadReply struct {
				Comment Comment `json:"comment"`
			} `json:"addPullRequestReviewThreadReply"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return Comment{}, fmt.Errorf("decode reply response: %w", err)
	}
	if len(resp.Errors) > 0 {
		return Comment{}, fmt.Errorf("GitHub GraphQL error: %s", resp.Errors[0].Message)
	}
	if resp.Data.AddPullRequestReviewThreadReply.Comment.Body == "" {
		return Comment{}, fmt.Errorf("GitHub did not return the created reply")
	}
	return resp.Data.AddPullRequestReviewThreadReply.Comment, nil
}

// CommitDiff fetches the unified diff for a single commit in this pull request.
func (r *Review) CommitDiff(ctx context.Context, sha string) (string, error) {
	if strings.TrimSpace(sha) == "" {
		return "", fmt.Errorf("missing commit sha")
	}
	found := false
	for _, c := range r.Commits {
		if c.SHA == sha {
			found = true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("commit %q not found in pull request", sha)
	}
	return r.api(ctx, nil, "-H", "Accept: application/vnd.github.diff", "repos/"+r.repo+"/commits/"+sha)
}
