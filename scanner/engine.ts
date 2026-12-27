// What the scanner asks of Flattener: where a page is in a picture, a page made flat, and its paper made white.
import { guidance, pageOutline, smoothOutline } from './flattener/camera-outline';
import { cleanDocument, emptyMask } from './flattener/cleanup';
import { gateInput, gridPoint } from './flattener/geometry';
import type { Models } from './flattener/models';
import { scan } from './flattener/scanner';
import type { PageOutline, Pixels } from './flattener/types';

export type Flat = { image: Pixels; corners: [number, number][]; unsure: boolean; bent: boolean };

/** The page in one picture of the camera's film. Tell the last answer, so that the line doesn't jump. */
export async function see(models: Models, image: Pixels, last: PageOutline | null) {
  const [h, w] = models.manifest.models.gate.input_size;
  const { probability } = await models.run('gate', { image: gateInput(image, h, w) });
  const now = pageOutline(probability, w, h);
  return { outline: now && smoothOutline(last, now), hint: guidance(now, image.width / image.height) };
}

/** A photo of a page as a flat, upright page. straight: the photo is the page itself already, pulled straight. */
export async function flatten(models: Models, photo: Pixels, straight = false): Promise<Flat> {
  // One pass without the mirrored check: on 33 photos the text came out as well as with six, in a fifth of the time.
  const options = { quality: 'fast', orient: true, maxSide: 2400, sharpen: false, cleanColor: false } as const;
  const o = await scan(photo, models, options, () => {}, straight ? { box: [0, 0, photo.width, photo.height] } : {});
  const at = (u: number, v: number) => gridPoint(o.grid, u, v).map((n) => Math.min(1, Math.max(0, (n + 1) / 2))) as [number, number];
  return {
    image: o.result,
    corners: [at(0, 0), at(1, 0), at(1, 1), at(0, 1)],
    unsure: o.warnings.some((w) => w.includes('direction')),
    bent: o.warnings.some((w) => w.includes('bent')),
  };
}

export const clean = (page: Pixels) => cleanDocument(page, emptyMask(page.width, page.height), true);
