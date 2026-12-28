package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sharedReadAgentRepo resolves an agent only under its owning tenant and records
// every tenant lookup so tests can verify the fallback sequence.
type sharedReadAgentRepo struct {
	interfaces.CustomAgentRepository
	agent   *types.CustomAgent
	lookups []uint64
}

func (r *sharedReadAgentRepo) GetAgentByID(
	_ context.Context, id string, tenantID uint64,
) (*types.CustomAgent, error) {
	r.lookups = append(r.lookups, tenantID)
	if r.agent != nil && r.agent.ID == id && r.agent.TenantID == tenantID {
		return r.agent, nil
	}
	return nil, repository.ErrCustomAgentNotFound
}

type sharedReadShareRepo struct {
	interfaces.AgentShareRepository
	share *types.AgentShare
	calls int
}

func (r *sharedReadShareRepo) GetShareByAgentIDForTenant(
	_ context.Context, tenantID uint64, _ string, excludeTenantID uint64,
) (*types.AgentShare, error) {
	r.calls++
	if r.share == nil || r.share.SourceTenantID == 0 ||
		r.share.SourceTenantID == tenantID || r.share.SourceTenantID == excludeTenantID {
		return nil, repository.ErrAgentShareNotFound
	}
	return r.share, nil
}

type sharedReadKBService struct {
	interfaces.KnowledgeBaseService
	listTenants []uint64
	byIDCalls   int
}

func (s *sharedReadKBService) ListKnowledgeBases(ctx context.Context) ([]*types.KnowledgeBase, error) {
	tenantID, _ := types.TenantIDFromContext(ctx)
	s.listTenants = append(s.listTenants, tenantID)
	return nil, nil
}

func (s *sharedReadKBService) GetKnowledgeBasesByIDsOnly(
	_ context.Context, _ []string,
) ([]*types.KnowledgeBase, error) {
	s.byIDCalls++
	return nil, nil
}

func sharedReadAgent(sourceTenantID uint64) *types.CustomAgent {
	return &types.CustomAgent{
		ID:       "agent-shared",
		TenantID: sourceTenantID,
		Config: types.CustomAgentConfig{
			KBSelectionMode: "all",
			QuestionSuggestions: &types.QuestionSuggestionConfig{
				Starters: types.StarterSuggestionConfig{
					Enabled: true,
					Mode:    types.SuggestionModeKnowledge,
					Count:   3,
				},
			},
		},
	}
}

func TestGetSuggestedQuestionsSharedAgentUsesSourceTenantScope(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	repo := &sharedReadAgentRepo{agent: sharedReadAgent(2)}
	shareRepo := &sharedReadShareRepo{share: &types.AgentShare{
		AgentID:        "agent-shared",
		SourceTenantID: 2,
	}}
	kbSvc := &sharedReadKBService{}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: shareRepo,
		kbService:      kbSvc,
	}

	got, err := svc.GetSuggestedQuestions(ctx, "agent-shared", nil, nil, nil, 3)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, []uint64{1, 2}, repo.lookups, "own lookup must be attempted before the shared fallback")
	assert.Equal(t, 1, shareRepo.calls)
	assert.Equal(t, []uint64{2}, kbSvc.listTenants,
		"KB resolution for a shared agent must run under the source tenant")
}

func TestGetSuggestedQuestionsSharedAgentIgnoresCallerScopeOverrides(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agent := sharedReadAgent(2)
	agent.Config.KBSelectionMode = "none"
	repo := &sharedReadAgentRepo{agent: agent}
	shareRepo := &sharedReadShareRepo{share: &types.AgentShare{
		AgentID:        "agent-shared",
		SourceTenantID: 2,
	}}
	kbSvc := &sharedReadKBService{}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: shareRepo,
		kbService:      kbSvc,
	}

	got, err := svc.GetSuggestedQuestions(ctx, "agent-shared", []string{"caller-kb"}, nil, nil, 3)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, kbSvc.byIDCalls,
		"caller-supplied KB overrides must not drive a shared agent's suggestion scope")
	assert.Equal(t, []uint64{1, 2}, repo.lookups)
}

func TestGetSuggestedQuestionsSharedAgentReturnsCuratedStarters(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agent := sharedReadAgent(2)
	agent.Config.QuestionSuggestions.Starters.Mode = types.SuggestionModeCurated
	agent.Config.QuestionSuggestions.Starters.Items = []string{"What is shared?", "How do I use it?"}
	repo := &sharedReadAgentRepo{agent: agent}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: &sharedReadShareRepo{share: &types.AgentShare{SourceTenantID: 2}},
	}

	got, err := svc.GetSuggestedQuestions(ctx, "agent-shared", nil, nil, nil, 3)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "What is shared?", got[0].Question)
	assert.Equal(t, "agent_config", got[0].Source)
	assert.Equal(t, []uint64{1, 2}, repo.lookups)
}

func TestGetSuggestedQuestionsUnsharedAgentStaysNotFound(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	repo := &sharedReadAgentRepo{agent: sharedReadAgent(2)}
	shareRepo := &sharedReadShareRepo{}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: shareRepo,
	}

	got, err := svc.GetSuggestedQuestions(ctx, "agent-shared", nil, nil, nil, 3)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, got)
	assert.Equal(t, []uint64{1}, repo.lookups, "no source-tenant lookup without a share")
	assert.Equal(t, 1, shareRepo.calls)
}

func TestGetKnowledgeSuggestedQuestionsDoesNotFallbackForSharedAgent(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	repo := &sharedReadAgentRepo{agent: sharedReadAgent(2)}
	shareRepo := &sharedReadShareRepo{share: &types.AgentShare{SourceTenantID: 2}}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: shareRepo,
	}

	done, err := svc.GetKnowledgeSuggestedQuestions(ctx, "agent-shared", nil, nil, nil, 3)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, done)
	assert.Equal(t, []uint64{1}, repo.lookups)
	assert.Zero(t, shareRepo.calls, "knowledge-only suggestions keep ownership checks")
}

func TestGetSuggestedQuestionsSharedAgentRejectsBuiltinFlag(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agent := sharedReadAgent(2)
	agent.IsBuiltin = true
	repo := &sharedReadAgentRepo{agent: agent}
	shareRepo := &sharedReadShareRepo{share: &types.AgentShare{SourceTenantID: 2}}
	svc := &customAgentService{
		repo:           repo,
		agentShareRepo: shareRepo,
	}

	got, err := svc.GetSuggestedQuestions(ctx, "agent-shared", nil, nil, nil, 3)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, got)
	assert.Equal(t, []uint64{1, 2}, repo.lookups)
	assert.Equal(t, 1, shareRepo.calls)
}
