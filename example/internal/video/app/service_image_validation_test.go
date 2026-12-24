package videoapp

import (
	"bytes"
	"context"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageDecodable(t *testing.T) {
	assert.True(t, imageDecodable("image/png", pngFixture), "real 1x1 PNG")
	assert.False(t, imageDecodable("image/png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0}, 1024)...)),
		"forged PNG magic + garbage must not decode")
	assert.False(t, imageDecodable("image/png", []byte{0x89, 'P', 'N', 'G'}), "short magic only")
	assert.False(t, imageDecodable("image/jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}), "truncated JPEG")
	assert.False(t, imageDecodable("image/gif", []byte("GIF89a....")), "truncated GIF")
	// Minimal structurally-valid WebP container (VP8 chunk inside RIFF).
	webp := []byte("RIFF\x16\x00\x00\x00WEBPVP8 \x0a\x00\x00\x00")
	webp = append(webp, make([]byte, 10)...)
	assert.True(t, imageDecodable("image/webp", webp))
	assert.False(t, imageDecodable("image/webp", append([]byte("RIFF\xff\xff\xff\xffWEBP"), make([]byte, 20)...)), "RIFF size past EOF")
	assert.False(t, imageDecodable("image/webp", []byte("RIFFxxxxWEBPjunkjunkjunkjunk")), "bad fourcc")
	assert.True(t, imageDecodable("image/svg+xml", []byte("<svg></svg>")), "svg covered by magic gate")
}

func TestUploadAsset_RejectsForgedImageHeader(t *testing.T) {
	svc := NewProjectService(nil, Ports{Membership: fakeMembership{allow: true}}, testLogger())
	forged := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{'x'}, 4096)...)
	_, err := svc.UploadAsset(context.Background(), principal(),
		"00000000-0000-0000-0000-000000000000", "fake.png", "image/png", forged, UploadLimit)
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, "E_VIDEO_ASSET_UNSUPPORTED", we.Code)
	assert.Contains(t, we.Message, "decodable")
}
