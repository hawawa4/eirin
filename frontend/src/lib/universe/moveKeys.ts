// ── The keys that move the camera ───────────────────────────────────────────
// Held keys, by their place on the keyboard (so WASD is the same cluster on
// every layout), turned into where the user is steering. Pure.

import type { Steer } from "./flight";

type Turn = { x: number; y: number };

const MOVE: Record<string, [keyof Omit<Steer, "boost">, number]> = {
  KeyW: ["z", 1],
  KeyS: ["z", -1],
  KeyD: ["x", 1],
  KeyA: ["x", -1],
  KeyR: ["y", 1],
  KeyF: ["y", -1],
};

const TURN: Record<string, [keyof Turn, number]> = {
  ArrowRight: ["x", 1],
  ArrowLeft: ["x", -1],
  ArrowUp: ["y", 1],
  ArrowDown: ["y", -1],
};

export class MoveKeys {
  private readonly held = new Set<string>();
  private boost = false;

  /** A key went down. True if it is one of ours. */
  press(code: string, shift: boolean): boolean {
    this.boost = shift;
    if (!(code in MOVE) && !(code in TURN)) return false;
    this.held.add(code);
    return true;
  }

  /** A key went up. True if that changes anything. */
  lift(code: string, shift: boolean): boolean {
    const was = this.boost;
    this.boost = shift;
    return this.held.delete(code) || was !== shift;
  }

  /** The window lost the keyboard: nothing is held any more. */
  clear() {
    this.held.clear();
    this.boost = false;
  }

  get steer(): Steer {
    const s: Steer = { x: 0, y: 0, z: 0, boost: this.boost };
    for (const c of this.held) if (MOVE[c]) s[MOVE[c][0]] += MOVE[c][1];
    return s;
  }

  get turn(): Turn {
    const t: Turn = { x: 0, y: 0 };
    for (const c of this.held) if (TURN[c]) t[TURN[c][0]] += TURN[c][1];
    return t;
  }
}
