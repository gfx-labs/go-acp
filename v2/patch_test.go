package acp

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPatchFieldKeepsNullApartFromAbsent(t *testing.T) {
	t.Parallel()
	// session_info_update: title "Set to null to clear", updatedAt absent.
	const line = `{"sessionId":"s","update":{"sessionUpdate":"session_info_update","title":null}}`
	var n UpdateSessionNotification
	require.NoError(t, json.Unmarshal([]byte(line), &n))
	info := n.Update.SessionInfoUpdate
	require.True(t, info.Title.IsNull())
	require.True(t, info.UpdatedAt.IsUnset())

	encoded, err := json.Marshal(&n, wireOptions)
	require.NoError(t, err)
	require.JSONEq(t, line, string(encoded))

	info.Title = PatchSet("t")
	encoded, err = json.Marshal(&n, wireOptions)
	require.NoError(t, err)
	require.JSONEq(t, `{"sessionId":"s","update":{"sessionUpdate":"session_info_update","title":"t"}}`, string(encoded))
}
