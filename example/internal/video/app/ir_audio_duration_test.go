package videoapp

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateAudio_DurationBounds closes the meta-cap bypass: audio tracks
// can extend the timeline through DurationFrames, so voice.durationSec must
// obey the same finite/non-negative/MaxRenderDurationSec contract as
// meta.durationSec (delivery audit P2).
func TestValidateAudio_DurationBounds(t *testing.T) {
	cases := []struct {
		name  string
		track *AudioTrack
		field string
		ok    bool
	}{
		{"voice at cap ok", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: MaxRenderDurationSec}, "", true},
		{"voice zero ok (unspecified)", &AudioTrack{Key: "video/ws/v.mp3"}, "", true},
		{"voice above cap", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: MaxRenderDurationSec + 1}, "audio.voice.durationSec", false},
		{"voice one hour", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: 3600}, "audio.voice.durationSec", false},
		{"voice negative", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: -5}, "audio.voice.durationSec", false},
		{"voice NaN", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: math.NaN()}, "audio.voice.durationSec", false},
		{"voice Inf", &AudioTrack{Key: "video/ws/v.mp3", DurationSec: math.Inf(1)}, "audio.voice.durationSec", false},
		{"bgm above cap", &AudioTrack{Key: "video/ws/b.mp3", DurationSec: MaxRenderDurationSec + 10}, "audio.bgm.durationSec", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ir := validIR()
			if c.name == "voice NaN" || c.name == "voice Inf" || c.name == "voice negative" || c.name == "voice one hour" || c.name == "voice above cap" || c.name == "voice at cap ok" || c.name == "voice zero ok (unspecified)" {
				ir.Audio = &Audio{Voice: c.track}
			} else {
				ir.Audio = &Audio{BGM: c.track}
			}
			err := Validate(ir)
			if c.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			var ve *ValidationError
			require.ErrorAs(t, err, &ve)
			assert.Equal(t, c.field, ve.Field)
		})
	}
}

// TestValidateEffectiveRenderDuration pins the SubmitRender hard cap on the
// effective timeline (historical snapshots that bypassed write-time checks).
func TestValidateEffectiveRenderDuration(t *testing.T) {
	ir := validIR()
	ir.Audio = &Audio{Voice: &AudioTrack{Key: "video/ws/v.mp3", DurationSec: 3600}}
	err := validateEffectiveRenderDuration(ir, 30)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "audio.voice.durationSec")

	ir2 := validIR()
	ir2.Meta.DurationSec = 601
	err = validateEffectiveRenderDuration(ir2, 30)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "meta.durationSec")

	ok := validIR()
	ok.Meta.DurationSec = MaxRenderDurationSec
	require.NoError(t, validateEffectiveRenderDuration(ok, 60))
}
