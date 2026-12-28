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

type sharedEmbedAgentService struct {
	interfaces.CustomAgentService
	ownAgent    *types.CustomAgent
	sharedAgent *types.CustomAgent
	ownCalls    int
	sharedCalls int
}

func (s *sharedEmbedAgentService) GetAgentByID(
	_ context.Context, _ string,
) (*types.CustomAgent, error) {
	s.ownCalls++
	if s.ownAgent == nil {
		return nil, ErrAgentNotFound
	}
	return s.ownAgent, nil
}

func (s *sharedEmbedAgentService) GetAgentByIDAndTenant(
	_ context.Context, _ string, tenantID uint64,
) (*types.CustomAgent, error) {
	s.sharedCalls++
	if s.sharedAgent == nil || s.sharedAgent.TenantID != tenantID {
		return nil, ErrAgentNotFound
	}
	return s.sharedAgent, nil
}

type sharedEmbedShareRepo struct {
	interfaces.AgentShareRepository
	share *types.AgentShare
	calls int
}

func (r *sharedEmbedShareRepo) GetShareByAgentIDForTenant(
	_ context.Context, tenantID uint64, _ string, excludeTenantID uint64,
) (*types.AgentShare, error) {
	r.calls++
	if r.share == nil || r.share.SourceTenantID == 0 ||
		r.share.SourceTenantID == tenantID || r.share.SourceTenantID == excludeTenantID {
		return nil, repository.ErrAgentShareNotFound
	}
	return r.share, nil
}

type sharedEmbedChannelRepo struct {
	interfaces.EmbedChannelRepository
	rows         []*types.EmbedChannel
	listedTenant uint64
	listCalls    int
	createCalls  int
}

func (r *sharedEmbedChannelRepo) ListByAgent(
	_ context.Context, tenantID uint64, _ string,
) ([]*types.EmbedChannel, error) {
	r.listCalls++
	r.listedTenant = tenantID
	return r.rows, nil
}

func (r *sharedEmbedChannelRepo) Create(_ context.Context, _ *types.EmbedChannel) error {
	r.createCalls++
	return nil
}

func TestEmbedChannelListByAgentSharedAgentUsesSourceTenant(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agentSvc := &sharedEmbedAgentService{
		sharedAgent: &types.CustomAgent{ID: "agent-shared", TenantID: 2},
	}
	shareRepo := &sharedEmbedShareRepo{share: &types.AgentShare{SourceTenantID: 2}}
	repo := &sharedEmbedChannelRepo{rows: []*types.EmbedChannel{{
		ID:           "ch-source",
		TenantID:     2,
		AgentID:      "agent-shared",
		PublishToken: "em_secret",
	}}}
	svc := &embedChannelService{
		repo:           repo,
		agentService:   agentSvc,
		agentShareRepo: shareRepo,
	}

	rows, err := svc.ListByAgent(ctx, 1, "agent-shared")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 1, repo.listCalls)
	assert.Equal(t, uint64(2), repo.listedTenant,
		"shared-agent channel listing must query the source tenant")
	assert.Equal(t, 1, agentSvc.ownCalls)
	assert.Equal(t, 1, agentSvc.sharedCalls)
	assert.Equal(t, 1, shareRepo.calls)
}

func TestEmbedChannelListByAgentOwnedAgentDoesNotUseShare(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agentSvc := &sharedEmbedAgentService{
		ownAgent: &types.CustomAgent{ID: "agent-own", TenantID: 1},
	}
	shareRepo := &sharedEmbedShareRepo{share: &types.AgentShare{SourceTenantID: 2}}
	repo := &sharedEmbedChannelRepo{}
	svc := &embedChannelService{
		repo:           repo,
		agentService:   agentSvc,
		agentShareRepo: shareRepo,
	}

	_, err := svc.ListByAgent(ctx, 1, "agent-own")
	require.NoError(t, err)
	assert.Equal(t, uint64(1), repo.listedTenant)
	assert.Zero(t, shareRepo.calls)
	assert.Zero(t, agentSvc.sharedCalls)
}

func TestEmbedChannelListByAgentUnsharedAgentStaysNotFound(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agentSvc := &sharedEmbedAgentService{
		sharedAgent: &types.CustomAgent{ID: "agent-shared", TenantID: 2},
	}
	shareRepo := &sharedEmbedShareRepo{}
	repo := &sharedEmbedChannelRepo{}
	svc := &embedChannelService{
		repo:           repo,
		agentService:   agentSvc,
		agentShareRepo: shareRepo,
	}

	rows, err := svc.ListByAgent(ctx, 1, "agent-shared")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, rows)
	assert.Zero(t, repo.listCalls)
	assert.Equal(t, 1, shareRepo.calls)
}

func TestEmbedChannelListByAgentNilShareRepoIsSafe(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	svc := &embedChannelService{
		repo:         &sharedEmbedChannelRepo{},
		agentService: &sharedEmbedAgentService{},
	}

	rows, err := svc.ListByAgent(ctx, 1, "agent-shared")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, rows)
}

func TestEmbedChannelCreateDoesNotFallbackForSharedAgent(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	agentSvc := &sharedEmbedAgentService{
		sharedAgent: &types.CustomAgent{ID: "agent-shared", TenantID: 2},
	}
	repo := &sharedEmbedChannelRepo{}
	svc := &embedChannelService{
		repo:           repo,
		agentService:   agentSvc,
		agentShareRepo: &sharedEmbedShareRepo{share: &types.AgentShare{SourceTenantID: 2}},
	}

	ch, token, err := svc.Create(ctx, 1, "agent-shared", &types.EmbedChannel{Name: "shared"})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAgentNotFound))
	assert.Nil(t, ch)
	assert.Empty(t, token)
	assert.Zero(t, repo.createCalls)
	assert.Zero(t, agentSvc.sharedCalls, "mutating paths must not resolve shared agents")
}
