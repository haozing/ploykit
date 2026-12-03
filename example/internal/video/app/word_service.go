package videoapp

import (
	"context"
	"fmt"
	"time"

	"github.com/haozing/ploykit/platform/ids"

	"github.com/haozing/ploykit/platform/webx"
)

// WordService owns the word-table surface (remediation plan Task 17): script
// → words derivation with the degrade chain (TTS → Aligner → estimated,
// §4.10.2), the two-phase SetScript write (external calls outside the row
// lock, audit P6), the manual SetWords replacement, and the word-source
// stamping helpers. It shares ProjectService's state; reached directly or
// through the compat façade.
type WordService struct {
	svc *ProjectService
}

// NewWordService binds the word surface to the parent service's state.
func NewWordService(parent *ProjectService) *WordService {
	return &WordService{svc: parent}
}

// wordsOf resolves the word surface for a possibly zero-value facade
// (struct-literal construction in tests skips NewProjectService).
func (s *ProjectService) wordsOf() *WordService {
	if s.words == nil {
		return &WordService{svc: s}
	}
	return s.words
}

// SetScript updates the script and re-derives words: TTS direct when wired,
// Aligner for an existing voice track, otherwise the char-proportional
// estimate (§4.3 SetScript internal). Never blocks the caller on a missing
// capability.
//
// Two-phase (v2.0 §6.3; delivery audit P6): the external TTS/Aligner/storage
// calls run OUTSIDE the row lock — holding SELECT FOR UPDATE across a 60s
// vendor call pinned the row, queued every concurrent Mutate, and held a
// pool connection. Phase 1 reads the IR WITHOUT the lock to gather the
// derivation inputs; phase 2 takes the short lock, re-validates the
// optimistic version, and applies. If the voice track changed between the
// phases (concurrent edit), aligner words would be pinned to stale audio —
// the closure detects the drift and falls back to estimate, which is always
// safe.
func (w *WordService) SetScript(ctx context.Context, p *webxPrincipal, projectID, script string, expectedVersion *int) (int, []AnchorResolution, string, error) {
	// Phase 0: cheap gate + unlocked read for the derivation inputs
	// (best-effort snapshot; the locked phase re-validates the version).
	pr, err := w.svc.Get(ctx, p, projectID)
	if err != nil {
		return 0, nil, "", err
	}
	if expectedVersion != nil && *expectedVersion != pr.Version {
		return 0, nil, "", conflict(pr.Version)
	}

	// Phase 1: external calls with NO row lock held.
	pre, src, derr := w.deriveWordsUnlocked(ctx, pr.IR, script)
	if derr != nil {
		return 0, nil, "", derr
	}

	// Phase 2: short transaction; apply the pre-derived words.
	source := src
	newVersion, resolutions, err := w.svc.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		ir.Script = script
		if pre.staleAgainst(ir) {
			// Voice track changed between the phases: aligner words are
			// pinned to the old audio — drop to estimate (always safe).
			w.svc.log.Info("setscript: voice changed during derivation; falling back to estimate", "project_id", projectID)
			ir.Words = EstimateWords(script, EstimateDurationSec(script))
			source = WordSourceEstimated
			return nil
		}
		ir.Words = pre.words
		ir.Audio = pre.audio
		return nil
	})
	if err != nil {
		return 0, nil, "", err
	}
	// Fresh TTS voice key adopted into the IR: the storage object exists, so
	// its video_asset row must too (F-AUTH-01) — otherwise the preview/render
	// download of the voice key fails CanAccessKey. Written after the mutate
	// committed; the scratch object outlives a failed registration (the row
	// is re-attempted on the next SetScript, which re-derives the voice).
	if pre.ttsAsset != nil {
		if rerr := w.svc.assets.registerAsset(ctx, nil, p.WorkspaceID, projectID,
			pre.ttsAsset.key, AssetKindAudio, pre.ttsAsset.size, pre.ttsAsset.sha,
			pre.ttsAsset.contentType); rerr != nil {
			w.svc.log.Warn("setscript: tts voice asset registration failed", "project_id", projectID, "err", rerr)
		}
	}
	return newVersion, resolutions, source, nil
}

// derivedWords is the phase-1 payload: the words/audio computed outside the
// lock, plus the observation they were based on (staleAgainst detects
// concurrent voice-track edits). ttsAsset carries the storage facts of a
// freshly persisted TTS voice so the locked phase can write its video_asset
// registry row in the same transaction that adopts the key into the IR.
type derivedWords struct {
	words            []Word
	audio            *Audio
	observedVoiceKey string
	ttsAsset         *ttsAssetMeta
}

// ttsAssetMeta is the video_asset registration payload for one fresh TTS
// voice object (migration 1011).
type ttsAssetMeta struct {
	key         string
	size        int64
	sha         string
	contentType string
}

// staleAgainst reports whether the locked-phase IR drifted from the state
// the phase-1 derivation assumed: a different voice key invalidates aligner
// words (TTS words carry their own fresh audio, so only the aligner path
// with a pre-existing key can go stale).
func (d *derivedWords) staleAgainst(ir *IR) bool {
	cur := ""
	if ir.Audio != nil && ir.Audio.Voice != nil {
		cur = ir.Audio.Voice.Key
	}
	return d.observedVoiceKey != cur
}

// deriveWordsUnlocked runs the degrade matrix (§4.10.2): Synth → Aligner
// (existing voice) → EstimateWords. Returns the chosen word source.
//
// Runs OUTSIDE any row lock (two-phase SetScript, audit P6): it mutates a
// THROWAWAY copy of the IR (the caller's phase-0 snapshot), never the
// locked row. TTS results (fresh audio + words) are self-consistent; the
// aligner path reads the observed voice key into the payload so phase 2 can
// detect drift and fall back.
func (w *WordService) deriveWordsUnlocked(ctx context.Context, ir *IR, script string) (*derivedWords, string, error) {
	work := &derivedWords{observedVoiceKey: ""}
	s := w.svc
	// Work on a detached copy so no phase-1 mutation can leak into the
	// locked phase's IR (the closure applies pre.audio explicitly).
	scratch := *ir
	if ir.Audio != nil && ir.Audio.Voice != nil {
		work.observedVoiceKey = ir.Audio.Voice.Key
		vc := *ir.Audio.Voice
		scratch.Audio = &Audio{Voice: &vc, BGM: ir.Audio.BGM}
	}
	if s.ports.Synth != nil {
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		vr, serr := s.ports.Synth.Synthesize(tctx, script, scratch.voiceName(), 1.0)
		if serr != nil {
			s.log.Warn("tts synthesize failed; falling back", "err", serr)
		} else {
			if len(vr.AudioData) > 0 && s.ports.Store != nil {
				key := fmt.Sprintf("%s/assets/voice/tts-%s.mp3", scratch.voiceKeyPrefix(ctx), ids.NewV7())
				obj, perr := s.ports.Store.Put(tctx, key, "audio/mpeg", bytesReader(vr.AudioData))
				if perr == nil {
					vr.AudioKey = obj.Key
					// Registry facts for the SetScript locked phase (F-AUTH-01).
					work.ttsAsset = &ttsAssetMeta{
						key:         obj.Key,
						size:        obj.Size,
						sha:         sha256Hex(vr.AudioData),
						contentType: "audio/mpeg",
					}
				}
			}
			words := vr.Words
			if len(words) == 0 {
				// TTS produced no word timings: estimate from the script's own
				// length — the audio's duration when the synth reported one,
				// else chars/4.5s. The old fallback fed Meta.DurationSec (the
				// 10s Create() default) back in, pinning every no-audio
				// project at 10s (freefilm P1-2).
				words = EstimateWords(script, vr.durationOr(EstimateDurationSec(script)))
			} else {
				words = renumberStamped(words, WordSourceTTS)
			}
			// Fresh TTS audio rides with the words (phase 2 applies both).
			// Volume is left unset on purpose: ResolveAudioVolumes treats a
			// zero/absent volume as the 1.0 default (the field is omitempty,
			// so 0 cannot mean "muted" in v1 — see AudioTrack).
			if vr.AudioKey != "" {
				if scratch.Audio == nil {
					scratch.Audio = &Audio{}
				}
				scratch.Audio.Voice = &AudioTrack{Key: vr.AudioKey, DurationSec: vr.DurationSec}
			}
			work.words = words
			work.audio = scratch.Audio
			return work, WordSourceTTS, nil
		}
	}
	if s.ports.Aligner != nil && scratch.Audio != nil && scratch.Audio.Voice != nil && scratch.Audio.Voice.Key != "" {
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		words, aerr := s.ports.Aligner.Align(tctx, scratch.Audio.Voice.Key, script)
		if aerr == nil && len(words) > 0 {
			words = renumberStamped(words, WordSourceAligner)
			work.words = words
			work.audio = scratch.Audio // unchanged voice; audio carried for parity
			return work, WordSourceAligner, nil
		}
		if aerr != nil {
			s.log.Warn("aligner failed; falling back", "err", aerr)
		}
	}
	// Final fallback (no synth, no aligner): estimate from the script length,
	// NOT Meta.DurationSec — the self-referential variant kept every
	// project at the 10s default no matter the script (freefilm P1-2).
	work.words = EstimateWords(script, EstimateDurationSec(script))
	work.audio = scratch.Audio // keep any pre-existing voice/bgm as observed
	return work, WordSourceEstimated, nil
}

// renumber assigns sequential indexes and stamps unset sources as manual
// (SetWords' wholesale-replacement path).
func renumber(words []Word) {
	for i := range words {
		words[i].Index = i
		if words[i].Source == "" {
			words[i].Source = WordSourceManual
		}
	}
}

// renumberStamped indexes vendor-provided words and fills only the blanks
// with the given source (kept distinct from renumber so vendor stamps
// survive).
func renumberStamped(words []Word, src string) []Word {
	for i := range words {
		words[i].Index = i
		if words[i].Source == "" {
			words[i].Source = src
		}
	}
	return words
}

// SetWords replaces the word table wholesale (manual/agent-refined path).
func (w *WordService) SetWords(ctx context.Context, p *webxPrincipal, projectID string, words []Word, expectedVersion *int) (int, []AnchorResolution, error) {
	newVersion, resolutions, err := w.svc.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		renumber(words)
		ir.Words = words
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return newVersion, resolutions, nil
}

// voiceName picks the IR-configured voice (audio.voice.key carries it for v1;
// a dedicated field is deferred).
func (ir *IR) voiceName() string { return "" }

func (ir *IR) voiceKeyPrefix(ctx context.Context) string {
	ws := webx.PrincipalFrom(ctx)
	if ws != nil && ws.WorkspaceID != "" {
		return "video/" + ws.WorkspaceID
	}
	return "video/unknown"
}

func (vr VoiceResult) durationOr(def float64) float64 {
	if vr.DurationSec > 0 {
		return vr.DurationSec
	}
	return def
}
