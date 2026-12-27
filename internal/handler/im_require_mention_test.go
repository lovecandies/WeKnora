package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIMChannelRequireMentionDefaultsAndUpdates(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", testHandlerAESKey)

	const (
		tenantID = uint64(42)
		agentID  = "agent-im-require-mention"
	)
	router, _, _ := setupIMHandlerTestEnv(t, tenantID, agentID)

	createDefault := doIMJSONRequest(
		t, router, http.MethodPost, "/agents/"+agentID+"/im-channels",
		`{"platform":"feishu","name":"default","credentials":{}}`, tenantID,
	)
	require.Equal(t, http.StatusOK, createDefault.Code, createDefault.Body.String())
	var defaultResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createDefault.Body.Bytes(), &defaultResp))
	assert.True(t, defaultResp.Data.RequireMention)

	createDisabled := doIMJSONRequest(
		t, router, http.MethodPost, "/agents/"+agentID+"/im-channels",
		`{"platform":"feishu","name":"disabled","require_mention":false,"credentials":{}}`, tenantID,
	)
	require.Equal(t, http.StatusOK, createDisabled.Code, createDisabled.Body.String())
	var disabledResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createDisabled.Body.Bytes(), &disabledResp))
	assert.False(t, disabledResp.Data.RequireMention)

	list := doIMJSONRequest(t, router, http.MethodGet, "/im-channels", "", tenantID)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	var listResp struct {
		Data []im.ChannelWithAgent `json:"data"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &listResp))
	require.Len(t, listResp.Data, 2)
	byID := make(map[string]bool, len(listResp.Data))
	for _, channel := range listResp.Data {
		byID[channel.ID] = channel.RequireMention
	}
	assert.True(t, byID[defaultResp.Data.ID])
	assert.False(t, byID[disabledResp.Data.ID])

	update := doIMJSONRequest(
		t, router, http.MethodPut, "/im-channels/"+defaultResp.Data.ID,
		`{"require_mention":false}`, tenantID,
	)
	require.Equal(t, http.StatusOK, update.Code, update.Body.String())
	var updateResp struct {
		Data im.IMChannelSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(update.Body.Bytes(), &updateResp))
	assert.False(t, updateResp.Data.RequireMention)

	updateBack := doIMJSONRequest(
		t, router, http.MethodPut, "/im-channels/"+defaultResp.Data.ID,
		`{"require_mention":true}`, tenantID,
	)
	require.Equal(t, http.StatusOK, updateBack.Code, updateBack.Body.String())
	require.NoError(t, json.Unmarshal(updateBack.Body.Bytes(), &updateResp))
	assert.True(t, updateResp.Data.RequireMention)
}
