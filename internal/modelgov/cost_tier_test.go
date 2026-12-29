package modelgov

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDescribePreservesCatalogPromptTier(t *testing.T) {
	m := &types.Model{
		ID: "haiku", Name: "claude-haiku-5-5", TenantID: 1,
		Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
		Status:     types.ModelStatusActive,
		Parameters: types.ModelParameters{Provider: "anthropic"},
	}
	tgt := describe(1, m, "chat")
	require.Equal(t, "USD", tgt.rate.Currency)
	require.Equal(t, 0.1, tgt.rate.Input)
	require.Equal(t, 0.5, tgt.rate.Output)
	require.Equal(t, 0.01, tgt.rate.CacheRead)
	require.Equal(t, 0.125, tgt.rate.CacheWrite)
	require.NotNil(t, tgt.over)
	require.Equal(t, int64(100000), tgt.over.promptTokens)
	require.Equal(t, "USD", tgt.over.rate.Currency)
	require.Equal(t, 0.5, tgt.over.rate.Input)
	require.Equal(t, 2.5, tgt.over.rate.Output)
	require.Equal(t, 0.05, tgt.over.rate.CacheRead)
	require.Equal(t, 0.625, tgt.over.rate.CacheWrite)
}

func TestPromptLengthTierReserveAndSettle(t *testing.T) {
	s := testStore(t, false)
	ctx := testContext(t)
	_, err := s.Save(ctx, Policy{TenantID: 1})
	require.NoError(t, err)

	model := target{
		id: "first", tenant: 1, kind: "chat",
		rate: Price{Currency: "USD", Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125},
		over: &costTier{
			promptTokens: 100000,
			rate:         Price{Currency: "USD", Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625},
		},
	}

	atThreshold, err := s.begin(ctx, model, estimate(100000, 1000), sequence{})
	require.NoError(t, err)
	require.Equal(t, int64(13000), atThreshold.event.ReservedMicros)
	require.NoError(t, atThreshold.settle(ctx, reported(types.TokenUsage{
		PromptTokens: 100000, CompletionTokens: 1000, CacheReadTokens: 50000,
	}), nil))
	var settled Event
	require.NoError(t, s.db.First(&settled, "id = ?", atThreshold.event.ID).Error)
	require.Equal(t, int64(6000), settled.CostMicros)

	over, err := s.begin(ctx, model, estimate(100001, 1000), sequence{})
	require.NoError(t, err)
	require.Equal(t, int64(65001), over.event.ReservedMicros)
	require.NoError(t, over.settle(ctx, reported(types.TokenUsage{
		PromptTokens: 100001, CompletionTokens: 1000, CacheReadTokens: 50000,
	}), nil))
	var overSettled Event
	require.NoError(t, s.db.First(&overSettled, "id = ?", over.event.ID).Error)
	require.Equal(t, int64(30001), overSettled.CostMicros)
}

func TestWorkspacePriceOverrideWinsOverPromptTier(t *testing.T) {
	s := testStore(t, false)
	ctx := testContext(t)
	_, err := s.Save(ctx, Policy{
		TenantID: 1,
		Prices:   map[string]Price{"first": {Currency: "USD", Input: 1, Output: 1}},
	})
	require.NoError(t, err)

	model := target{
		id: "first", tenant: 1, kind: "chat",
		rate: Price{Currency: "USD", Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125},
		over: &costTier{
			promptTokens: 100000,
			rate:         Price{Currency: "USD", Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625},
		},
	}
	ticket, err := s.begin(ctx, model, estimate(100001, 1000), sequence{})
	require.NoError(t, err)
	require.Equal(t, int64(101001), ticket.event.ReservedMicros)
	require.NoError(t, ticket.settle(ctx, reported(types.TokenUsage{
		PromptTokens: 100001, CompletionTokens: 1000, CacheReadTokens: 50000,
	}), nil))
	var settled Event
	require.NoError(t, s.db.First(&settled, "id = ?", ticket.event.ID).Error)
	require.Equal(t, int64(101001), settled.CostMicros)
}
