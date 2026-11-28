// Make the flash of act IV: the one bright frame on the film's last hit.
//
//   node make-flash.mjs
//
// A whole-canvas drawing, white, with a soft vignette so that the corners
// do not go hard. How bright it is on the stage is the host's business (the
// element fades out over the frames after the hit); this is only the picture.
import { writeFileSync } from 'node:fs';

import { DRAWINGS } from './paths.mjs';

const SVG = DRAWINGS;
const out = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1080 1920" width="1080" height="1920">
  <defs>
    <radialGradient id="flash" cx="0.5" cy="0.45" r="0.75">
      <stop offset="0" stop-color="#fff8e8" stop-opacity="1"/>
      <stop offset="0.55" stop-color="#fff3d6" stop-opacity="0.92"/>
      <stop offset="1" stop-color="#ffd98a" stop-opacity="0.55"/>
    </radialGradient>
  </defs>
  <rect x="0" y="0" width="1080" height="1920" fill="url(#flash)"/>
</svg>
`;
writeFileSync(`${SVG}/flash.svg`, out);
console.log('ok flash.svg: 1080x1920, a soft white flash');
