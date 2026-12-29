package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListPullRequestsAliasedQueryAndStackMerge(t *testing.T) {
	var gqlCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		gqlCalls++
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": { "login": "wibus" },
				"repository": {
					"defaultBranchRef": { "name": "main" },
					"openPRs": {
						"pageInfo": { "hasNextPage": true, "endCursor": "c1" },
						"nodes": [
							{
								"number": 101, "title": "Base types", "url": "https://github.com/o/r/pull/101",
								"state": "OPEN", "isDraft": false, "updatedAt": "2026-12-29T10:00:00Z",
								"baseRefName": "main", "headRefName": "feat/types",
								"baseRefOid": "base0", "headRefOid": "sha101",
								"additions": 20, "deletions": 2, "changedFiles": 1,
								"reviewDecision": "APPROVED",
								"author": { "login": "wibus", "avatarUrl": "https://avatars.example/w" },
								"headRepository": { "nameWithOwner": "o/r" },
								"labels": { "nodes": [{ "name": "core" }] },
								"commits": { "nodes": [{ "commit": { "statusCheckRollup": { "state": "SUCCESS" } } }] },
								"reviewThreads": { "nodes": [{ "isResolved": false }, { "isResolved": true }] }
							}
						]
					},
					"branchPR": {
						"nodes": [
							{
								"number": 102, "title": "Client on top", "url": "https://github.com/o/r/pull/102",
								"state": "OPEN", "isDraft": false, "updatedAt": "2026-12-29T11:00:00Z",
								"baseRefName": "feat/types", "headRefName": "feat/client",
								"baseRefOid": "sha101", "headRefOid": "sha102",
								"additions": 45, "deletions": 5, "changedFiles": 2,
								"reviewDecision": "REVIEW_REQUIRED",
								"author": { "login": "alice" },
								"headRepository": { "nameWithOwner": "o/r" },
								"labels": { "nodes": [] },
								"commits": { "nodes": [{ "commit": { "statusCheckRollup": { "state": "PENDING" } } }] },
								"reviewThreads": { "nodes": [] }
							}
						]
					}
				},
				"reviewRequested": {
					"issueCount": 3,
					"nodes": [
						{
							"number": 102, "title": "Client on top", "url": "https://github.com/o/r/pull/102",
							"state": "OPEN", "isDraft": false, "updatedAt": "2026-12-29T11:00:00Z",
							"baseRefName": "feat/types", "headRefName": "feat/client",
							"baseRefOid": "sha101", "headRefOid": "sha102",
							"author": { "login": "alice" },
							"headRepository": { "nameWithOwner": "o/r" },
							"labels": { "nodes": [] },
							"commits": { "nodes": [] },
							"reviewThreads": { "nodes": [] }
						}
					]
				},
				"authored": { "nodes": [] }
			}
		}`))
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(), WithTokenProvider(&stubTokens{tokens: []string{"tok"}}), WithHostBaseURL("github.com", srv.URL))
	list, err := c.ListPullRequests(context.Background(), RepoRef{Host: "github.com", Owner: "o", Name: "r"}, ListOptions{CurrentBranch: "feat/client"})
	if err != nil {
		t.Fatalf("ListPullRequests failed: %v", err)
	}
	if gqlCalls != 1 {
		t.Fatalf("expected 1 aliased GraphQL round-trip, got %d", gqlCalls)
	}
	if list.ViewerLogin != "wibus" || list.DefaultBranch != "main" || list.ReviewRequestedCount != 3 || !list.HasNextOpen {
		t.Fatalf("unexpected list metadata: %+v", list)
	}
	if list.BranchPR == nil || list.BranchPR.Number != 102 || !list.BranchPR.ReviewRequested {
		t.Fatalf("expected merged branch PR #102 with ReviewRequested=true, got %+v", list.BranchPR)
	}
	if len(list.Forest.Stacks) != 1 || len(list.Forest.Stacks[0].Nodes) != 2 {
		t.Fatalf("expected merged 2-PR stack across openPRs+branchPR, got %+v", list.Forest.Stacks)
	}
	if list.Forest.Stacks[0].Nodes[0].PR.UnresolvedThreads != 1 || list.Forest.Stacks[0].Nodes[0].PR.CheckState != CheckStateSuccess {
		t.Fatalf("unexpected root PR metrics: %+v", list.Forest.Stacks[0].Nodes[0].PR)
	}
}

func TestLoadPullRequestParallelAndIntervalDiff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/graphql":
			_, _ = w.Write([]byte(`{
				"data": {
					"viewer": { "login": "reviewer" },
					"repository": {
						"pullRequest": {
							"number": 42, "title": "Add github client", "url": "https://github.com/o/r/pull/42",
							"state": "OPEN", "isDraft": false,
							"baseRefName": "main", "headRefName": "feat/gh",
							"baseRefOid": "base0", "headRefOid": "head2",
							"reviewDecision": "REVIEW_REQUIRED",
							"author": { "login": "author1" },
							"commits": { "nodes": [
								{ "commit": { "oid": "head1", "messageHeadline": "first", "authoredDate": "2026-12-28T00:00:00Z", "author": { "name": "A", "user": { "login": "author1" } }, "statusCheckRollup": { "state": "SUCCESS" } } },
								{ "commit": { "oid": "head2", "messageHeadline": "second", "authoredDate": "2026-12-29T00:00:00Z", "author": { "name": "A", "user": { "login": "author1" } }, "statusCheckRollup": { "state": "SUCCESS" } } }
							]},
							"reviews": { "nodes": [
								{ "author": { "login": "reviewer" }, "submittedAt": "2026-12-28T12:00:00Z", "commit": { "oid": "head1" } }
							]},
							"reviewThreads": {
								"pageInfo": { "hasNextPage": false, "endCursor": "" },
								"nodes": [{
									"id": "th1", "path": "a.go", "line": 3, "originalLine": 3,
									"diffSide": "RIGHT", "isResolved": false, "isOutdated": false,
									"comments": { "nodes": [{ "author": { "login": "reviewer" }, "body": "nit", "diffHunk": "@@ -1 +1 @@" }] }
								}]
							}
						}
					}
				}
			}`))
		case r.URL.Path == "/repos/o/r/pulls/42" && r.Header.Get("Accept") == "application/vnd.github.diff":
			_, _ = w.Write([]byte("diff --git a/a.go b/a.go\n"))
		case r.URL.Path == "/repos/o/r/compare/head1...head2" && r.URL.RawQuery == "per_page=1":
			_, _ = w.Write([]byte(`{"status":"ahead"}`))
		case r.URL.Path == "/repos/o/r/compare/head1...head2" && r.Header.Get("Accept") == "application/vnd.github.diff":
			_, _ = w.Write([]byte("diff --git a/b.go b/b.go\n"))
		default:
			t.Fatalf("unexpected request: %s %s?%s Accept=%s", r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Accept"))
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(), WithTokenProvider(&stubTokens{tokens: []string{"tok"}}), WithHostBaseURL("github.com", srv.URL))
	r, err := c.LoadPullRequest(context.Background(), RepoRef{Host: "github.com", Owner: "o", Name: "r"}, 42)
	if err != nil {
		t.Fatalf("LoadPullRequest failed: %v", err)
	}
	if r.Number != 42 || r.PreviousSHA != "head1" || !strings.Contains(r.Diff, "a.go") || !strings.Contains(r.IntervalDiff, "b.go") {
		t.Fatalf("unexpected review: %+v", r)
	}
	if len(r.Threads) != 1 || len(r.Commits) != 2 || r.CheckState != CheckStateSuccess {
		t.Fatalf("unexpected threads/commits/check: %d %d %s", len(r.Threads), len(r.Commits), r.CheckState)
	}
}

func TestLoadStackOverviewAttributionAndStaleDetection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/graphql":
			_, _ = w.Write([]byte(`{
				"data": {
					"repository": {
						"p0": {
							"number": 10, "title": "Layer 1", "url": "https://github.com/o/r/pull/10",
							"state": "OPEN", "baseRefName": "main", "headRefName": "s1",
							"baseRefOid": "main0", "headRefOid": "sha10-new",
							"author": { "login": "dev" },
							"files": { "nodes": [{ "path": "shared.go" }, { "path": "a.go" }] },
							"reviewThreads": { "nodes": [{ "id": "t10", "path": "a.go", "line": 2, "diffSide": "RIGHT", "isResolved": false, "comments": { "nodes": [{ "body": "fix a", "author": { "login": "rev" } }] } }] }
						},
						"p1": {
							"number": 11, "title": "Layer 2", "url": "https://github.com/o/r/pull/11",
							"state": "OPEN", "baseRefName": "s1", "headRefName": "s2",
							"baseRefOid": "sha10-old", "headRefOid": "sha11",
							"author": { "login": "dev" },
							"files": { "nodes": [{ "path": "shared.go" }, { "path": "b.go" }] },
							"reviewThreads": { "nodes": [{ "id": "t11", "path": "b.go", "line": 4, "diffSide": "RIGHT", "isResolved": true, "comments": { "nodes": [] } }] }
						}
					}
				}
			}`))
		case r.URL.Path == "/repos/o/r/compare/main0...sha11" && r.Header.Get("Accept") == "application/vnd.github.diff":
			_, _ = w.Write([]byte("diff --git a/shared.go b/shared.go\n"))
		case r.URL.Path == "/repos/o/r/compare/sha10-new...sha11" && r.URL.RawQuery == "per_page=1":
			_, _ = w.Write([]byte(`{"status":"diverged"}`))
		default:
			t.Fatalf("unexpected request: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(), WithTokenProvider(&stubTokens{tokens: []string{"tok"}}), WithHostBaseURL("github.com", srv.URL))
	ov, err := c.LoadStackOverview(context.Background(), RepoRef{Host: "github.com", Owner: "o", Name: "r"}, []PullRequestSummary{
		{Number: 10}, {Number: 11},
	})
	if err != nil {
		t.Fatalf("LoadStackOverview failed: %v", err)
	}
	if !strings.Contains(ov.Diff, "shared.go") {
		t.Fatalf("unexpected net diff: %q", ov.Diff)
	}
	if got := ov.FilePRs["shared.go"]; len(got) != 2 || got[0] != 10 || got[1] != 11 {
		t.Fatalf("shared.go attribution = %v, want [10 11]", got)
	}
	if len(ov.Threads) != 1 || ov.Threads[0].PRNumber != 10 || ov.Threads[0].Thread.ID != "t10" {
		t.Fatalf("unexpected unresolved stack threads: %+v", ov.Threads)
	}
	if len(ov.StaleLinks) != 1 || ov.StaleLinks[0].ParentNumber != 10 || ov.StaleLinks[0].ChildNumber != 11 {
		t.Fatalf("expected stale link 10->11, got %+v", ov.StaleLinks)
	}
}

func TestApproveStackReportsPartialFailureHonestly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/1":
			_, _ = w.Write([]byte(`{"head":{"sha":"sha1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls/1/reviews":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["event"] != "APPROVE" || body["commit_id"] != "sha1" {
				t.Fatalf("unexpected review payload: %+v", body)
			}
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/2":
			_, _ = w.Write([]byte(`{"head":{"sha":"sha2-moved"}}`))
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(), WithTokenProvider(&stubTokens{tokens: []string{"tok"}}), WithHostBaseURL("github.com", srv.URL))
	results := c.ApproveStack(context.Background(), RepoRef{Host: "github.com", Owner: "o", Name: "r"}, []StackApproveTarget{
		{Number: 1, HeadSHA: "sha1"},
		{Number: 2, HeadSHA: "sha2-stale"},
	})
	if len(results) != 2 {
		t.Fatalf("got %d results", len(results))
	}
	if !results[0].Approved || results[0].Err != nil {
		t.Fatalf("PR #1 should succeed: %+v", results[0])
	}
	if results[1].Approved || results[1].Err == nil || !strings.Contains(results[1].Err.Error(), "head changed") {
		t.Fatalf("PR #2 should report head changed error: %+v", results[1])
	}
}

func TestReplyAndResolveThread(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "addPullRequestReviewThreadReply") {
			_, _ = w.Write([]byte(`{"data":{"addPullRequestReviewThreadReply":{"comment":{"body":"Done!","author":{"login":"me"}}}}}`))
			return
		}
		if strings.Contains(string(body), "resolveReviewThread") {
			_, _ = w.Write([]byte(`{"data":{"resolveReviewThread":{"thread":{"id":"t1"}}}}`))
			return
		}
		t.Fatalf("unexpected GraphQL body: %s", body)
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(), WithTokenProvider(&stubTokens{tokens: []string{"tok"}}), WithHostBaseURL("github.com", srv.URL))
	r := &Review{
		Repo:    RepoRef{Host: "github.com", Owner: "o", Name: "r"},
		Number:  5,
		HeadSHA: "abc",
		Threads: []Thread{{ID: "t1"}},
	}
	cm, err := c.ReplyThread(context.Background(), r, "t1", "Done!")
	if err != nil || cm.Body != "Done!" || cm.Author.Login != "me" {
		t.Fatalf("ReplyThread = %+v, %v", cm, err)
	}
	if err := c.SetThreadResolved(context.Background(), r, "t1", true); err != nil {
		t.Fatalf("SetThreadResolved failed: %v", err)
	}
}
