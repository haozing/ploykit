import type { TransitionPreset } from '../contract/transition.js';

/**
 * Video-level preset registry. It is deliberately separate from the Node
 * Compiler's five algorithm registries: transitions never enter Node Intents.
 */
export class TransitionPresetRegistry {
  readonly #presets = new Map<string, TransitionPreset>();
  readonly #latest = new Map<string, string>();
  #sealed = false;

  seal(): void {
    this.#sealed = true;
  }

  isSealed(): boolean {
    return this.#sealed;
  }

  register(preset: TransitionPreset): void {
    if (this.#sealed) {
      throw new Error('TRANSITIONS_FROZEN: transition presets are sealed.');
    }
    if (preset.name.trim().length === 0 || preset.version.trim().length === 0) {
      throw new Error('INVALID_TRANSITION_PRESET: name and version must be non-empty.');
    }
    const key = `${preset.name}@${preset.version}`;
    if (this.#presets.has(key)) {
      throw new Error(`DUPLICATE_TRANSITION_PRESET: ${key} is already registered.`);
    }
    this.#presets.set(key, preset);
    this.#latest.set(preset.name, preset.version);
  }

  get(name: string, version?: string): TransitionPreset {
    const resolvedVersion = version ?? this.#latest.get(name);
    if (resolvedVersion === undefined) {
      throw new Error(`TRANSITION_NOT_FOUND: transition preset "${name}" is not registered.`);
    }
    const preset = this.#presets.get(`${name}@${resolvedVersion}`);
    if (preset === undefined) {
      throw new Error(`TRANSITION_NOT_FOUND: transition preset "${name}@${resolvedVersion}" is not registered.`);
    }
    return preset;
  }

  entries(): TransitionPreset[] {
    return [...this.#presets.entries()]
      .sort(([left], [right]) => (left < right ? -1 : left > right ? 1 : 0))
      .map(([, preset]) => preset);
  }
}
