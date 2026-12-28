package output

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderJSON(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, true, map[string]string{"k": "v"}, func() { buf.WriteString("TEXT") })
	require.NoError(t, err)
	require.Contains(t, buf.String(), `"k": "v"`)
	require.NotContains(t, buf.String(), "TEXT")
}

func TestRenderText(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, false, map[string]string{"k": "v"}, func() { buf.WriteString("TEXT") })
	require.NoError(t, err)
	require.Equal(t, "TEXT", buf.String())
}

func TestRenderJSONWritesEmptyListForNilSlice(t *testing.T) {
	var buffer bytes.Buffer
	require.NoError(t, Render(&buffer, true, []string(nil), nil))
	require.Equal(t, "[]\n", buffer.String())
}

func TestRenderJSONKeepsURLsReadable(t *testing.T) {
	var buffer bytes.Buffer
	require.NoError(t, Render(&buffer, true, map[string]string{"url": "https://example.com/?a=1&b=2"}, nil))
	require.Equal(t, "{\n  \"url\": \"https://example.com/?a=1&b=2\"\n}\n", buffer.String())
}

func TestRenderErrorSurvivesInvalidUTF8(t *testing.T) {
	var buffer bytes.Buffer
	require.NoError(t, RenderError(&buffer, errors.New("bad path \xff"), ExitInstall))
	require.Equal(t, "{\n  \"error\": \"bad path \uFFFD\",\n  \"code\": 5\n}\n", buffer.String())
}
