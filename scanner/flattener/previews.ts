// RaidPilot's own, in place of Flattener's: no pictures of the steps are made.
import type { Grid, Pixels, WorkerReply } from './types';

export function createSteps(_report: (reply: WorkerReply) => void) {
  return {
    async page(_image: Pixels, _probability: Float32Array, _width: number, _height: number) {},
    async mesh(_image: Pixels, _grid: Grid, _pass: number) {},
    async image(_image: Pixels, _id: string, _title: string, _detail: string) {},
  };
}
