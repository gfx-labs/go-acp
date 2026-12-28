package acp

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnionVariantKeepsIntegersAboveFloatPrecision(t *testing.T) {
	t.Parallel()
	// 2^53+1 has no float64, so an encoder that passes the variant through
	// untyped JSON numbers writes 2^53.
	size := int64(1<<53 + 1)
	encoded, err := json.Marshal(ContentBlock{ResourceLink: &ContentBlockResourceLink{Name: "n", Uri: "u", Size: &size}}, wireOptions)
	require.NoError(t, err)
	var decoded ContentBlock
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Equal(t, size, *decoded.ResourceLink.Size)
}

func TestUnionTriesNextVariantWhenOneFails(t *testing.T) {
	t.Parallel()
	// The members of both variants are there, and the first does not decode.
	var r EmbeddedResourceResource
	require.NoError(t, json.Unmarshal([]byte(`{"uri":"file:///a","text":5,"blob":"Zm9v"}`), &r))
	require.Nil(t, r.TextResourceContents)
	require.Equal(t, "Zm9v", r.BlobResourceContents.Blob)
}

func TestNullIsNoUnionVariant(t *testing.T) {
	t.Parallel()
	require.Error(t, json.Unmarshal([]byte(`null`), new(SessionUpdate)))
	require.Error(t, json.Unmarshal([]byte(`null`), new(ElicitationContentValue)))
}

func TestContentBlockKeepsMetaAndAnnotations(t *testing.T) {
	t.Parallel()
	const line = `{"type":"text","text":"t","_meta":{"n":9007199254740993},"annotations":{"priority":1}}`
	var block ContentBlock
	require.NoError(t, json.Unmarshal([]byte(line), &block))
	encoded, err := json.Marshal(block, wireOptions)
	require.NoError(t, err)
	// Compared by its digits: JSONEq would read them as a float.
	require.Contains(t, string(encoded), `"_meta":{"n":9007199254740993}`)
	require.JSONEq(t, line, string(encoded))
}
