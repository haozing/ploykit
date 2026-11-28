// Join the film's picture and its score: out/film-01.mp4.
//
//   node src/mux.mjs [picture.mp4] [score.wav] [out.mp4]
// The picture is the host's render (the Go test TestFilm01_TheFilm writes it
// to ploykit/example/internal/video/testdata/film-01/film-01.mp4); the score is
// what score.mjs wrote. The video stream is COPIED, never re-encoded: the
// picture that was verified frame by frame is the picture in the film.
//
// -movflags +faststart is what keeps sound and picture together: it makes
// ffmpeg write the file in one pass with the index at the front, and the
// stream then carries its edit list (the 1024 samples an encoder reads before
// the first sound, and the frames a video encoder holds back, are trimmed
// off the timeline). A file written in fragments drops that list and the
// sound lands about 45 ms late.
import { spawnSync } from 'node:child_process';
import { copyFileSync, mkdtempSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { HOST_PICTURE } from '../paths.mjs';

const here = (f) => new URL(`../${f}`, import.meta.url).pathname.replace(/^\/([A-Za-z]:)/u, '$1');
const [pictureArg, scoreArg, outArg] = process.argv.slice(2);
const picture = pictureArg ?? HOST_PICTURE;
const score = scoreArg ?? here('audio/score.wav');
const out = outArg ?? here('out/film-01.mp4');

const run = (args) => {
  const r = spawnSync('ffmpeg', ['-v', 'error', '-y', ...args], { encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`ffmpeg ${args.join(' ')}\n${r.stderr}`);
};

// The film is built beside the delivered one and moved over it when it is
// done: a mux that fails half way must not leave a broken film in place.
const staging = mkdtempSync(join(tmpdir(), 'film01-mux-'));
try {
  const part = join(staging, 'film.mp4');
  run(['-i', picture, '-i', score, '-filter_complex', '[1:a]volume=1.0[a]', '-map', '0:v', '-map', '[a]',
    '-c:v', 'copy', '-c:a', 'aac', '-b:a', '192k', '-shortest', '-movflags', '+faststart', part]);
  // read back: two streams, both starting at 0, the picture as long as the score
  const probe = spawnSync('ffprobe', ['-v', 'error', '-show_entries', 'stream=codec_type,start_time,duration,nb_frames',
    '-of', 'json', part], { encoding: 'utf8' });
  if (probe.status !== 0) throw new Error(`ffprobe\n${probe.stderr}`);
  const streams = JSON.parse(probe.stdout).streams;
  const video = streams.find((s) => s.codec_type === 'video');
  const audio = streams.find((s) => s.codec_type === 'audio');
  if (!video || !audio) throw new Error(`the film must have a picture and a sound track: ${JSON.stringify(streams)}`);
  for (const s of [video, audio]) {
    if (Math.abs(Number(s.start_time)) > 0.001) throw new Error(`${s.codec_type} does not start at 0: ${s.start_time}`);
  }
  if (Math.abs(Number(video.duration) - Number(audio.duration)) > 0.02) throw new Error(`picture ${video.duration}s and sound ${audio.duration}s differ`);
  copyFileSync(part, out);
} finally {
  rmSync(staging, { recursive: true, force: true });
}
console.log(`film: ${out} — ${statSync(out).size} bytes, video ${videoLines(out)}`);
function videoLines(path) {
  const p = spawnSync('ffprobe', ['-v', 'error', '-show_entries', 'stream=codec_type,codec_name,width,height,r_frame_rate,start_time,duration',
    '-of', 'csv=p=0', path], { encoding: 'utf8' });
  return p.stdout.trim().split('\n').join(' | ');
}
