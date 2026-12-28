package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// resolveAgentForSharedRead resolves an agent through an organization share for
// read-only endpoints (suggested questions and embed channel listing). Callers
// must only invoke it after their own-tenant lookup missed.
//
// Any miss — no share, dangling share, or agent gone from the source tenant —
// collapses to ErrAgentNotFound so callers preserve the original own-tenant
// result. Mutating endpoints keep using their ownership checks.
func resolveAgentForSharedRead(
	ctx context.Context,
	shareRepo interfaces.AgentShareRepository,
	fetchAgent func(ctx context.Context, agentID string, tenantID uint64) (*types.CustomAgent, error),
	callerTenantID uint64,
	agentID string,
) (*types.CustomAgent, error) {
	if shareRepo == nil || fetchAgent == nil || callerTenantID == 0 || agentID == "" ||
		types.IsBuiltinAgentID(agentID) {
		return nil, ErrAgentNotFound
	}
	share, err := shareRepo.GetShareByAgentIDForTenant(ctx, callerTenantID, agentID, callerTenantID)
	if err != nil {
		if !errors.Is(err, repository.ErrAgentShareNotFound) {
			logger.Warnf(ctx, "[shared-agent-read] share lookup failed for agent %s: %v", agentID, err)
		}
		return nil, ErrAgentNotFound
	}
	if share == nil || share.SourceTenantID == 0 || share.SourceTenantID == callerTenantID {
		return nil, ErrAgentNotFound
	}
	agent, err := fetchAgent(ctx, agentID, share.SourceTenantID)
	if err != nil || agent == nil || agent.TenantID != share.SourceTenantID || isBuiltinAgent(agent) {
		return nil, ErrAgentNotFound
	}
	agent.EnsureDefaults()
	return agent, nil
}
