package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dedupWikiRepo is an in-memory WikiPageRepository double for the issue
// duplicate-reuse path. It implements only the methods CreateIssue calls.
type dedupWikiRepo struct {
	interfaces.WikiPageRepository
	issues  []*types.WikiPageIssue
	updates int
}

func (r *dedupWikiRepo) CreateIssue(_ context.Context, issue *types.WikiPageIssue) error {
	r.issues = append(r.issues, issue)
	return nil
}

func (r *dedupWikiRepo) ListIssues(
	_ context.Context, kbID string, slug string, status string,
) ([]*types.WikiPageIssue, error) {
	var out []*types.WikiPageIssue
	for _, issue := range r.issues {
		if issue.KnowledgeBaseID == kbID &&
			(slug == "" || issue.Slug == slug) &&
			(status == "" || issue.Status == status) {
			out = append(out, issue)
		}
	}
	return out, nil
}

func (r *dedupWikiRepo) UpdateIssue(_ context.Context, issue *types.WikiPageIssue) error {
	for _, existing := range r.issues {
		if existing.ID == issue.ID && existing.KnowledgeBaseID == issue.KnowledgeBaseID {
			existing.Description = issue.Description
			existing.SuspectedKnowledgeIDs = issue.SuspectedKnowledgeIDs
			existing.ReportedBy = issue.ReportedBy
			r.updates++
			return nil
		}
	}
	return repository.ErrWikiIssueNotFound
}

func TestCreateIssueReusesPendingDuplicate(t *testing.T) {
	repo := &dedupWikiRepo{issues: []*types.WikiPageIssue{{
		ID: "issue-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Slug: "concept/a", IssueType: "out_of_date",
		Description: "first report", Status: "pending",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1", "doc-2"},
		ReportedBy:            "wiki-researcher-agent",
	}}}
	svc := &wikiPageService{repo: repo}

	second, err := svc.CreateIssue(context.Background(), &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: "kb-1",
		Slug: "concept/a", IssueType: "out_of_date",
		Description: "second report from another session", Status: "pending",
		SuspectedKnowledgeIDs: types.StringArray{"doc-2", "doc-1"},
		ReportedBy:            "wiki-researcher-agent",
	})
	require.NoError(t, err)
	assert.Equal(t, "issue-1", second.ID)
	require.Len(t, repo.issues, 1, "duplicate report must not insert a new row")
	assert.Equal(t, "second report from another session", second.Description)
	assert.Equal(t, "wiki-researcher-agent", second.ReportedBy)
	assert.Equal(t, 1, repo.updates)
}

func TestCreateIssueKeepsDistinctPendingIssuesSeparate(t *testing.T) {
	base := &types.WikiPageIssue{
		ID: "issue-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Slug: "concept/a", IssueType: "out_of_date",
		Description: "stale number", Status: "pending",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
		ReportedBy:            "wiki-researcher-agent",
	}
	repo := &dedupWikiRepo{issues: []*types.WikiPageIssue{base}}
	svc := &wikiPageService{repo: repo}

	cases := []struct {
		name  string
		issue *types.WikiPageIssue
	}{
		{
			name: "different issue type on same page",
			issue: &types.WikiPageIssue{
				TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
				IssueType: "mixed_entities", Description: "two products merged",
				SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
			},
		},
		{
			name: "same type on different page",
			issue: &types.WikiPageIssue{
				TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/b",
				IssueType: "out_of_date", Description: "other page",
				SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
			},
		},
		{
			name: "same page and type but different suspected sources",
			issue: &types.WikiPageIssue{
				TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
				IssueType: "out_of_date", Description: "another fact",
				SuspectedKnowledgeIDs: types.StringArray{"doc-2"},
			},
		},
		{
			name: "same page and type but no suspected sources",
			issue: &types.WikiPageIssue{
				TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
				IssueType: "out_of_date", Description: "unattributed finding",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			created, err := svc.CreateIssue(context.Background(), tc.issue)
			require.NoError(t, err)
			assert.NotEqual(t, base.ID, created.ID)
			assert.Equal(t, "pending", created.Status)
		})
	}
	assert.Len(t, repo.issues, 1+len(cases))
	assert.Zero(t, repo.updates)
}

func TestCreateIssueCreatesNewRowWhenPriorIssueResolved(t *testing.T) {
	repo := &dedupWikiRepo{issues: []*types.WikiPageIssue{{
		ID: "issue-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Slug: "concept/a", IssueType: "out_of_date",
		Description: "fixed", Status: "resolved",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
	}}}
	svc := &wikiPageService{repo: repo}

	created, err := svc.CreateIssue(context.Background(), &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
		IssueType: "out_of_date", Description: "new finding after fix",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
	})
	require.NoError(t, err)
	assert.NotEqual(t, "issue-1", created.ID)
	assert.Len(t, repo.issues, 2)
}

func TestCreateIssueFallsBackWhenDuplicateDisappears(t *testing.T) {
	repo := &dedupWikiRepo{issues: []*types.WikiPageIssue{{
		ID: "issue-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Slug: "concept/a", IssueType: "out_of_date",
		Description: "stale", Status: "pending",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
	}}}
	svc := &wikiPageService{repo: &missingUpdateRepo{dedupWikiRepo: repo}}

	created, err := svc.CreateIssue(context.Background(), &types.WikiPageIssue{
		TenantID: 1, KnowledgeBaseID: "kb-1", Slug: "concept/a",
		IssueType: "out_of_date", Description: "retry", Status: "pending",
		SuspectedKnowledgeIDs: types.StringArray{"doc-1"},
	})
	require.NoError(t, err)
	assert.NotEqual(t, "issue-1", created.ID)
	assert.Len(t, repo.issues, 2)
}

type missingUpdateRepo struct {
	*dedupWikiRepo
}

func (r *missingUpdateRepo) UpdateIssue(_ context.Context, _ *types.WikiPageIssue) error {
	return repository.ErrWikiIssueNotFound
}
