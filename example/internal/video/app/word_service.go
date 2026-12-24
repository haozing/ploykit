package videoapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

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
	if utf8.RuneCountInString(script) > MaxScriptChars {
		return 0, nil, "", irInvalid(ve("script", fmt.Sprintf("script exceeds %d characters", MaxScriptChars)))
	}

	// Phase 1: external calls with NO row lock held.
	pre, src, derr := w.deriveWordsUnlocked(ctx, pr.IR, script, p.WorkspaceID)
	if derr != nil {
		return 0, nil, "", derr
	}

	// Phase 2: short transaction; apply the pre-derived words.
	source := src
	adoptedTTS := false
	var resolutions []AnchorResolution
	newVersion, resolutions, err := w.svc.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		ir.Script = script
		if pre.staleAgainst(ir) {
			// Voice track changed between the phases: aligner words are
			// pinned to the old audio — drop to estimate (always safe).
			w.svc.log.Info("setscript: voice changed during derivation; falling back to estimate", "project_id", projectID)
			ir.Words = estimateWordsForAudio(script, ir.Audio)
			source = WordSourceEstimated
			return nil
		}
		ir.Words = pre.words
		ir.Audio = pre.audio
		adoptedTTS = pre.ttsAsset != nil && ir.Audio != nil && ir.Audio.Voice != nil &&
			ir.Audio.Voice.Key == pre.ttsAsset.key
		return nil
	})
	if err != nil {
		// The TTS scratch object was persisted outside the transaction; the
		// IR never referenced it, so remove it rather than leaking an orphan.
		if pre.ttsAsset != nil && w.svc.ports.Store != nil {
			if derr := w.svc.ports.Store.Delete(ctx, pre.ttsAsset.key); derr != nil {
				w.svc.log.Warn("setscript: orphan tts object cleanup failed", "key", pre.ttsAsset.key, "err", derr)
			}
		}
		return 0, nil, "", err
	}
	// Fresh TTS voice key adopted into the IR: the storage object exists, so
	// its video_asset row must too (F-AUTH-01) — otherwise the preview/render
	// download of the voice key fails CanAccessKey. Only register when the
	// committed IR actually references the key; a stale-fallback or unused
	// scratch object is deleted instead of leaving an orphan registry row.
	if pre.ttsAsset != nil {
		if !adoptedTTS {
			if w.svc.ports.Store != nil {
				if derr := w.svc.ports.Store.Delete(ctx, pre.ttsAsset.key); derr != nil {
					w.svc.log.Warn("setscript: unused tts object cleanup failed", "key", pre.ttsAsset.key, "err", derr)
				}
			}
		} else if rerr := w.svc.assetsOf().registerAsset(ctx, nil, p.WorkspaceID, projectID,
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
	// guardVoice is true only when the words came from the aligner path
	// (pinned to the observed voice key). TTS words carry their own fresh
	// audio and never go stale against a concurrent voice edit.
	guardVoice bool
	ttsAsset   *ttsAssetMeta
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
	if !d.guardVoice {
		return false
	}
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
func (w *WordService) deriveWordsUnlocked(ctx context.Context, ir *IR, script string, workspaceID ...string) (*derivedWords, string, error) {
	work := &derivedWords{observedVoiceKey: ""}
	s := w.svc
	// Work on a detached copy so no phase-1 mutation can leak into the
	// locked phase's IR (the closure applies pre.audio explicitly).
	scratch := *ir
	if ir.Audio != nil && ir.Audio.Voice != nil {
		vc := *ir.Audio.Voice
		scratch.Audio = &Audio{Voice: &vc, BGM: ir.Audio.BGM}
	}
	wsID := ""
	if len(workspaceID) > 0 {
		wsID = workspaceID[0]
	}
	if wsID == "" {
		if p := webx.PrincipalFrom(ctx); p != nil {
			wsID = p.WorkspaceID
		}
	}
	if s.ports.Synth != nil {
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		vr, serr := s.ports.Synth.Synthesize(tctx, script, scratch.voiceName(), 1.0)
		if serr == nil && len(vr.Words) > 0 && !validDerivedWords(vr.Words) {
			// Malformed vendor word timings must degrade to the next tier,
			// not fail the whole write in Validate later.
			s.log.Warn("tts returned invalid word timings; falling back to audio-only estimate")
			vr.Words = nil
		}
		if serr != nil {
			s.log.Warn("tts synthesize failed; falling back", "err", serr)
		} else {
			// Persist inline audio before adopting the TTS result. A storage
			// failure must degrade to aligner/estimate instead of silently
			// keeping the OLD voice track while pinning the NEW TTS word
			// timestamps onto it (delivery audit 53-09).
			var persistErr error
			if len(vr.AudioData) > 0 {
				if s.ports.Store == nil {
					persistErr = errors.New("storage not wired")
				} else {
					key := fmt.Sprintf("%s/assets/voice/tts-%s.mp3", voiceKeyPrefix(wsID), ids.NewV7())
					obj, perr := s.ports.Store.Put(tctx, key, "audio/mpeg", bytesReader(vr.AudioData))
					if perr != nil {
						persistErr = perr
					} else {
						vr.AudioKey = obj.Key
						// Registry facts for the locked phase: the TTS scratch
						// object needs its video_asset row (F-AUTH-01 —
						// otherwise the fresh voice key fails CanAccessKey and
						// the preview/render download breaks).
						work.ttsAsset = &ttsAssetMeta{
							key:         obj.Key,
							size:        obj.Size,
							sha:         sha256Hex(vr.AudioData),
							contentType: "audio/mpeg",
						}
					}
				}
			}
			if persistErr != nil {
				s.log.Warn("tts audio persist failed; falling back to aligner/estimate", "err", persistErr)
			} else {
				words := vr.Words
				src := WordSourceTTS
				if len(words) == 0 {
					// TTS produced no word timings: estimate from the script's
					// own length — the audio's duration when the synth reported
					// one, else chars/4.5s. The estimated words carry
					// source=estimated, so report that honestly instead of
					// claiming tts.
					words = EstimateWords(script, vr.durationOr(EstimateDurationSec(script)))
					src = WordSourceEstimated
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
				return work, src, nil
			}
		}
	}
	if s.ports.Aligner != nil && scratch.Audio != nil && scratch.Audio.Voice != nil && scratch.Audio.Voice.Key != "" {
		// Record the observed voice key only for the aligner path (the only
		// derivation whose words are pinned to the pre-existing audio).
		work.observedVoiceKey = scratch.Audio.Voice.Key
		work.guardVoice = true
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		words, aerr := s.ports.Aligner.Align(tctx, scratch.Audio.Voice.Key, script)
		if aerr == nil && len(words) > 0 && !validDerivedWords(words) {
			aerr = errors.New("aligner returned invalid word timings")
		}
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
	work.words = estimateWordsForAudio(script, scratch.Audio)
	work.audio = scratch.Audio // keep any pre-existing voice/bgm as observed
	return work, WordSourceEstimated, nil
}

// estimateWordsForAudio estimates the word table for the script, using an
// existing voice track's duration when present so the last estimated word
// does not run past the audio and fail Validate's voice-coverage rule (the
// "word derivation never fails" contract).
func estimateWordsForAudio(script string, audio *Audio) []Word {
	dur := EstimateDurationSec(script)
	if audio != nil && audio.Voice != nil && audio.Voice.DurationSec > 0 {
		dur = audio.Voice.DurationSec
	}
	return EstimateWords(script, dur)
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

// validDerivedWords applies the same sanity rules Validate enforces on
// Word tables, so a malformed TTS/Aligner response degrades to the next
// tier instead of turning the whole SetScript/Compose into a 400.
func validDerivedWords(words []Word) bool {
	if len(words) == 0 || len(words) > MaxWords {
		return false
	}
	for i := range words {
		w := words[i]
		if strings.TrimSpace(w.Text) == "" || !isFinite(w.Start) || !isFinite(w.End) ||
			w.Start < 0 || w.End <= w.Start {
			return false
		}
		if i > 0 {
			prev := words[i-1]
			if w.Start < prev.Start || (w.Start < prev.End && w.End > prev.Start) {
				return false
			}
		}
	}
	return true
}

// SetWords replaces the word table wholesale (manual/agent-refined path).
func (w *WordService) SetWords(ctx context.Context, p *webxPrincipal, projectID string, words []Word, expectedVersion *int) (int, []AnchorResolution, error) {
	if len(words) > MaxWords {
		return 0, nil, irInvalid(ve("words", fmt.Sprintf("words exceeds %d entries", MaxWords)))
	}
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

// voiceKeyPrefix derives the tenant key prefix for TTS voice scratch objects.
func voiceKeyPrefix(workspaceID string) string {
	if workspaceID != "" {
		return "video/" + workspaceID
	}
	return "video/unknown"
}

func (vr VoiceResult) durationOr(def float64) float64 {
	if vr.DurationSec > 0 {
		return vr.DurationSec
	}
	return def
}
