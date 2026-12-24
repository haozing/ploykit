// Paths for the film-01 example, derived from THIS file's location, so that
// every script here runs from any checkout at any depth. (They used to be
// absolute D:/code/... constants — twenty-nine of them across fourteen files —
// and every repository move broke each one.)
//
//   HERE          this example's directory    .../tovideo/examples/film-01
//   REPO          the tovideo root            .../tovideo
//   DRAWINGS      the example's own drawings  .../examples/film-01/parts/svg
//   HOST_FILM01   the ploykit engine's copy of the film-01 material — its Go
//                 testdata, the same repository, three levels up and over
//   HOST_PARTS    where frozen packages go by default (the host reads them there)
//   HOST_PICTURE  the host's rendered film-01.mp4 (mux's default input)
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

export const HERE = dirname(fileURLToPath(import.meta.url));
export const REPO = resolve(HERE, '..', '..');
export const DRAWINGS = resolve(HERE, 'parts', 'svg');
export const HOST_FILM01 = resolve(HERE, '..', '..', '..', 'example', 'internal', 'video', 'testdata', 'film-01');
export const HOST_PARTS = resolve(HOST_FILM01, 'parts');
export const HOST_PICTURE = resolve(HOST_FILM01, 'film-01.mp4');
