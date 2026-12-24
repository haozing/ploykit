import { Resvg } from '@resvg/resvg-js';

/**
 * SVG -> PNG through resvg-js. The caller owns sizing; the sheet SVG carries
 * its own width/height, so no extra fit-to scaling is applied.
 */
export function svgToPng(svg: string): Buffer {
  const renderer = new Resvg(svg, {
    font: { loadSystemFonts: true },
    textRendering: 1,
    shapeRendering: 2,
  });
  return renderer.render().asPng();
}
