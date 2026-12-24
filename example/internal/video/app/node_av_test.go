package videoapp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Node embedding must coexist with the host's narration/audio/subtitle layers:
// node elements own only their segment, while words and audio remain host data.
func TestNodeEmbed_CoexistsWithWordsAndAudio(t *testing.T) {
	ir := nodeTestIR()
	ir.Words = []Word{
		{Index: 0, Text: "先看", Start: 0.2, End: 0.8, Source: "manual"},
		{Index: 1, Text: "节点", Start: 0.8, End: 1.4, Source: "manual"},
	}
	ir.Audio = &Audio{
		Voice: &AudioTrack{Key: "video/ws-demo/audio/voice.mp3", DurationSec: 3.6},
		BGM:   &AudioTrack{Key: "video/ws-demo/audio/bgm.mp3", DurationSec: 3.6},
	}
	ir.Elements = []Element{validNodeElement(0)}
	require.NoError(t, Validate(ir))

	srt := SRT(ir.Words)
	assert.Contains(t, srt, "先看")
	assert.Contains(t, srt, "-->")
	assert.NotContains(t, strings.ToLower(srt), "error")

	voice, bgm := ResolveAudioVolumes(ir)
	assert.Equal(t, 1.0, voice)
	assert.Equal(t, 1.0, bgm)

	// The node window is independent of the word windows.
	window, err := resolveNodeWindow(ir, ir.Elements[0])
	require.NoError(t, err)
	assert.Equal(t, 0, window.StartFrame)
	assert.Equal(t, 60, window.EndFrameExclusive)
}
