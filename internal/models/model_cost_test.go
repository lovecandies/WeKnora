package models

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModelCostForPromptTokens(t *testing.T) {
	base := ModelCost{
		Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125, Currency: "USD",
		Over: &ModelCostTier{
			PromptTokens: 100000, Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625,
		},
	}

	atThreshold := base.ForPromptTokens(100000)
	require.Equal(t, 0.1, atThreshold.Input)
	require.Equal(t, 0.5, atThreshold.Output)
	require.Equal(t, 0.01, atThreshold.CacheRead)
	require.Equal(t, 0.125, atThreshold.CacheWrite)
	require.Nil(t, atThreshold.Over)

	over := base.ForPromptTokens(100001)
	require.Equal(t, 0.5, over.Input)
	require.Equal(t, 2.5, over.Output)
	require.Equal(t, 0.05, over.CacheRead)
	require.Equal(t, 0.625, over.CacheWrite)
	require.Equal(t, "USD", over.Currency)
	require.Nil(t, over.Over)

	flat := ModelCost{Input: 1, Output: 2}
	require.Equal(t, flat, flat.ForPromptTokens(500000))
	zeroThreshold := base
	zeroThreshold.Over = &ModelCostTier{PromptTokens: 0, Input: 9}
	require.Equal(t, 0.1, zeroThreshold.ForPromptTokens(1).Input)
}

func TestModelCostPromptTierJSONRoundTrip(t *testing.T) {
	raw := []byte(`{"input":0.1,"output":0.5,"cache_read":0.01,"cache_write":0.125,` +
		`"currency":"USD","over":{"prompt_tokens":100000,"input":0.5,"output":2.5,` +
		`"cache_read":0.05,"cache_write":0.625}}`)
	var cost ModelCost
	require.NoError(t, json.Unmarshal(raw, &cost))
	require.NotNil(t, cost.Over)
	require.Equal(t, 100000, cost.Over.PromptTokens)
	require.Equal(t, 0.05, cost.Over.CacheRead)
	require.Equal(t, 0.625, cost.Over.CacheWrite)

	encoded, err := json.Marshal(cost)
	require.NoError(t, err)
	var roundTrip ModelCost
	require.NoError(t, json.Unmarshal(encoded, &roundTrip))
	require.Equal(t, cost, roundTrip)
}
