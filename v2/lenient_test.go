package acp

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBadItemOfLenientListIsDropped(t *testing.T) {
	t.Parallel()
	const good = `{"type":"boolean","configId":"b","name":"B","currentValue":true}`
	var resp NewSessionResponse
	require.NoError(t, json.Unmarshal([]byte(`{"sessionId":"s","configOptions":[{"type":"nope"},`+good+`,{"type":"boolean","configId":"c"},null]}`), &resp))
	require.Len(t, resp.ConfigOptions, 1)
	encoded, err := json.Marshal(&resp, wireOptions)
	require.NoError(t, err)
	require.JSONEq(t, `{"sessionId":"s","configOptions":[`+good+`]}`, string(encoded))
}

func TestEmptyListIsKeptApartFromAbsent(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		`{"sessionId":"s"}`,
		`{"sessionId":"s","configOptions":[]}`,
	} {
		var resp NewSessionResponse
		require.NoError(t, json.Unmarshal([]byte(line), &resp))
		encoded, err := json.Marshal(&resp, wireOptions)
		require.NoError(t, err)
		require.JSONEq(t, line, string(encoded))
	}
	encoded, err := json.Marshal(SessionUpdate{ToolCallUpdate: &SessionToolCallUpdate{ToolCallId: "t", Content: PatchSet([]ToolCallContent{})}}, wireOptions)
	require.NoError(t, err)
	require.JSONEq(t, `{"sessionUpdate":"tool_call_update","toolCallId":"t","content":[]}`, string(encoded))
}
