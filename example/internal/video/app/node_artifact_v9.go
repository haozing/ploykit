package videoapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Closed Artifact v9 envelope DTOs for the Go consumer.
//
// The envelope is strict: unknown keys are rejected. Nested visual payloads
// that the host does not interpret (elements, relations, obstacles, style,
// provenance) stay RawMessage; the consumer reads only the protocol fields it
// must reconstruct. The browser consumer owns the deeper element schema.

type nodeWindowV9 struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type nodeFrameRateV9 struct {
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

type nodeFrameV9 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"width"`
	H float64 `json:"height"`
}

type nodeAssetRefV9 struct {
	AssetID       string          `json:"assetId"`
	MimeType      string          `json:"mimeType"`
	Hash          string          `json:"hash"`
	IntrinsicSize *nodeFrameV9    `json:"intrinsicSize,omitempty"`
	Media         json.RawMessage `json:"media,omitempty"`
}

type nodeSceneInstanceV9 struct {
	ID         string `json:"id"`
	Definition struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"definition"`
	Frame        nodeFrameV9     `json:"frame"`
	FrameOffset  int             `json:"frameOffset"`
	Boundary     json.RawMessage `json:"boundary"`
	BoundaryHash string          `json:"boundaryHash"`
}

type nodeSceneV9 struct {
	Viewport struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"viewport"`
	Bounds         json.RawMessage       `json:"bounds"`
	Elements       []json.RawMessage     `json:"elements"`
	Relations      []json.RawMessage     `json:"relations"`
	Instances      []nodeSceneInstanceV9 `json:"instances"`
	Obstacles      []json.RawMessage     `json:"obstacles"`
	MotionEnvelope json.RawMessage       `json:"motionEnvelope"`
	Style          nodeSceneStyleV9      `json:"style"`
}

// nodeSceneStyleV9 keeps the style envelope strict (unknown keys rejected,
// as before) while naming the one field the host reads: the line-boil
// declaration the compiler writes next to a `line-boil` capability. The
// visual tokens (background, stroke, texture, seed ...) stay raw.
type nodeSceneStyleV9 struct {
	Background    json.RawMessage `json:"background"`
	LineBoil      *nodeLineBoilV9 `json:"lineBoil,omitempty"`
	MotionTexture json.RawMessage `json:"motionTexture"`
	RoughPath     json.RawMessage `json:"roughPath,omitempty"`
	Seed          json.RawMessage `json:"seed"`
	Stroke        json.RawMessage `json:"stroke"`
	Texture       json.RawMessage `json:"texture"`
}

// nodeLineBoilV9 is the closed line-boil declaration (see the compiler's
// LINE_BOIL_ALGORITHMS). The host implements no boil algorithm; it only reads
// the id to recognise the compiler's static-fallback contract.
type nodeLineBoilV9 struct {
	Algorithm string  `json:"algorithm"`
	Amplitude float64 `json:"amplitude"`
	Cadence   int     `json:"cadence"`
}

type nodeTemporalV9 struct {
	FrameRate  nodeFrameRateV9         `json:"frameRate"`
	FrameCount int                     `json:"frameCount"`
	Windows    map[string]nodeWindowV9 `json:"windows"`
	Instants   map[string]int          `json:"instants"`
}

type nodeMotionKeyV9 struct {
	Frame int     `json:"frame"`
	Value float64 `json:"value"`
}

type nodeMotionTrackV9 struct {
	Target string            `json:"target"`
	Keys   []nodeMotionKeyV9 `json:"keys"`
	Before string            `json:"before"`
	After  string            `json:"after"`
	Easing string            `json:"easing"`
}

type nodeMotionV9 struct {
	FrameCount int                 `json:"frameCount"`
	Tracks     []nodeMotionTrackV9 `json:"tracks"`
}

// nodeCapabilitiesV9 is the artifact's closed capability declaration. It
// used to be a json.RawMessage nobody read (the host only compared
// requirements with the manifest); the loader now walks `required` and
// rejects what it cannot render.
type nodeCapabilitiesV9 struct {
	Required []string `json:"required"`
	Optional []string `json:"optional"`
}

type nodeBoundaryV9 struct {
	Bounds      json.RawMessage `json:"bounds"`
	FrameDomain struct {
		FrameRate  nodeFrameRateV9 `json:"frameRate"`
		FrameCount int             `json:"frameCount"`
	} `json:"frameDomain"`
	Anchors      map[string]json.RawMessage `json:"anchors"`
	Events       map[string]nodeWindowV9    `json:"events"`
	Capabilities nodeCapabilitiesV9         `json:"capabilities"`
}

type nodeArtifactV9 struct {
	ProtocolVersion string            `json:"protocolVersion"`
	NodeID          string            `json:"nodeId"`
	Scene           nodeSceneV9       `json:"scene"`
	Temporal        nodeTemporalV9    `json:"temporal"`
	Motion          nodeMotionV9      `json:"motion"`
	Boundary        nodeBoundaryV9    `json:"boundary"`
	Assets          []nodeAssetRefV9  `json:"assets"`
	Requirements    []string          `json:"requirements"`
	Diagnostics     []json.RawMessage `json:"diagnostics"`
	Provenance      json.RawMessage   `json:"provenance"`
}

type nodeBundleV9 struct {
	Artifact nodeArtifactV9 `json:"artifact"`
	Children []nodeBundleV9 `json:"children"`
}

// Node background declarations (manifest.background). The value is an
// explicit statement by the exporter; the host never infers it.
const (
	NodeBackgroundPage        = "page"
	NodeBackgroundTransparent = "transparent"
)

// validNodeBackground reports whether value is one of the two declarations.
func validNodeBackground(value string) bool {
	return value == NodeBackgroundPage || value == NodeBackgroundTransparent
}

type nodePackageManifestV9 struct {
	ManifestVersion   string `json:"manifestVersion"`
	ConsumerProfile   string `json:"consumerProfile"`
	ArtifactProtocol  string `json:"artifactProtocol"`
	ManifestKey       string `json:"manifestKey"`
	BundleKey         string `json:"bundleKey"`
	BundleHash        string `json:"bundleHash"`
	BundleBytesSHA256 string `json:"bundleBytesSha256"`
	NodeID            string `json:"nodeId"`
	// Background is REQUIRED (no default): an empty string decodes but then
	// fails validation, so a manifest that omits it is rejected instead of
	// silently getting a guessed owner for the page background.
	Background string `json:"background"`
	Viewport   struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"viewport"`
	FrameRate    nodeFrameRateV9 `json:"frameRate"`
	FrameCount   int             `json:"frameCount"`
	Requirements []string        `json:"requirements"`
	Assets       []struct {
		AssetID  string `json:"assetId"`
		MimeType string `json:"mimeType"`
		Hash     string `json:"hash"`
	} `json:"assets"`
	FontFamilies []string                `json:"fontFamilies"`
	Anchors      []string                `json:"anchors"`
	Events       map[string]nodeWindowV9 `json:"events"`
	// BeatLocked is the artifact-boundary declaration that this node is a
	// beat-locked loop (delivery audit R-05): the Definition declared it and
	// the compiler carried it here. Only such an artifact must be embedded at
	// its compiled tempo; an ordinary component (a title, a chart) is
	// reusable under any tempo segment. Optional — manifests compiled before
	// the declaration existed omit it and read as ordinary.
	BeatLocked bool `json:"beatLocked,omitempty"`
}

func strictDecodeJSON(data []byte, target any, what string) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != nil && err != io.EOF {
		return fmt.Errorf("%s: trailing data", what)
	} else if err == nil {
		return fmt.Errorf("%s: trailing JSON value", what)
	}
	return nil
}
