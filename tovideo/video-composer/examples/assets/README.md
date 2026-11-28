# Sample assets

Deterministic local fixtures used by `video-composer/examples/complex-explainer.ts`
and `hyperframes-adapter/examples/render-complex.ts`. No network/TTS service is
called by CI.

| File | Purpose |
| --- | --- |
| `screenshot.png` | synthetic product screenshot for the `problem` scene |
| `demo.mp4` | 9 s dark product-loop clip for the `demo` scene |
| `music.wav` | 44 s low-volume bed |
| `voice-*.wav` | synthetic narration placeholders (tones, not TTS) |

Regenerate with ffmpeg:

```bash
ffmpeg -y -f lavfi -i "color=c=0x1f2933:s=1280x720:d=1" -frames:v 1 screenshot.png
ffmpeg -y -f lavfi -i "color=c=0x0f1419:s=1280x720:d=9:r=30" -c:v libx264 -pix_fmt yuv420p demo.mp4
ffmpeg -y -f lavfi -i "sine=frequency=220:duration=44" -af volume=0.05 music.wav
```

The narration files intentionally contain tones so `hyperframes check` can
verify that audio clips are audible. Replace them with real narration and update
the fake provider cue frame counts together.
