package acp

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMeta(t *testing.T) {
	t.Parallel()
	var req NewSessionRequest
	require.NoError(t, json.Unmarshal([]byte(`{"cwd":"/a","mcpServers":[],"_meta":{"n":9007199254740993}}`), &req))
	var n int64
	require.NoError(t, req.Meta.Get("n", &n))
	require.EqualValues(t, 9007199254740993, n)
	require.ErrorIs(t, req.Meta.Get("other", &n), ErrMetaKeyNotFound)
	require.Error(t, req.Meta.Get("n", new(string)))

	var m Meta
	require.NoError(t, m.Set("k", map[string]any{"b": 1, "a": []string{"<"}}))
	require.Equal(t, `{"a":["<"],"b":1}`, string(m["k"]))
	require.Error(t, m.Set("k", make(chan int)))

	// The schema has a reader take a _meta it cannot read as none.
	require.NoError(t, json.Unmarshal([]byte(`{"cwd":"/a","mcpServers":[],"_meta":5}`), &req))
	require.Nil(t, req.Meta)
}
