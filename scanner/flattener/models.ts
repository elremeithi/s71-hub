// RaidPilot's own, in place of Flattener's: what scanner.ts needs of the models. ../worker.ts loads them.
import type { Manifest } from './types';

export type Models = {
  manifest: Manifest;
  run(role: keyof Manifest['models'], inputs: Record<string, Float32Array>): Promise<Record<string, Float32Array>>;
};
