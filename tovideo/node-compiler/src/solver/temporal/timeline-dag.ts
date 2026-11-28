import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import { rationalEquals, secondsToFrames, RationalError } from '../../contract/rational.js';
import type {
  InstantIntent,
  ResolvedTemporalPlan,
  TemporalExtent,
  TemporalRef,
  TemporalSpec,
  TemporalWindow,
  WindowDuration,
  WindowIntent,
} from '../../contract/temporal.js';
import type { TemporalResolver, TemporalSolveInput } from '../../registry/contracts.js';

class TemporalError extends Error {
  readonly code: string;
  readonly path: string;

  constructor(code: string, path: string, message: string) {
    super(message);
    this.code = code;
    this.path = path;
  }
}

function fail(code: string, path: string, message: string): Outcome<ResolvedTemporalPlan> {
  const error: Diagnostic = { code, phase: 'temporal', severity: 'error', path, message };
  return { ok: false, errors: [error], diagnostics: [error] };
}

/**
 * `timeline-dag@v1`: a restricted dependency graph over named windows and
 * instants, resolved in one topological pass with exact integer frames.
 */
export function createTimelineDagResolver(): TemporalResolver {
  return (input: TemporalSolveInput): Outcome<ResolvedTemporalPlan> => {
    const { spec, frameRate, extents, motions } = input;
    const windows = new Map<string, TemporalWindow>();
    const instants = new Map<string, number>();
    const windowSpecs = new Map<string, WindowIntent>();
    const instantSpecs = new Map<string, InstantIntent>();
    const resolving = new Set<string>();

    for (const window of spec.windows) {
      if (windowSpecs.has(window.id)) {
        return fail('DUPLICATE_TEMPORAL_ID', `$.timeline.windows.${window.id}`, `Duplicate window "${window.id}".`);
      }
      windowSpecs.set(window.id, window);
    }
    for (const instant of spec.instants) {
      if (instantSpecs.has(instant.id)) {
        return fail('DUPLICATE_TEMPORAL_ID', `$.timeline.instants.${instant.id}`, `Duplicate instant "${instant.id}".`);
      }
      instantSpecs.set(instant.id, instant);
    }

    const guard = (key: string, path: string): void => {
      if (resolving.has(key)) throw new TemporalError('TEMPORAL_CYCLE', path, `Temporal dependency cycle at ${key}.`);
      resolving.add(key);
    };
    const release = (key: string): void => {
      resolving.delete(key);
    };

    const durationToFrames = (duration: WindowDuration, path: string): number => {
      if ('frames' in duration) {
        if (!Number.isSafeInteger(duration.frames) || duration.frames < 0) {
          throw new TemporalError('INVALID_EXTENT', path, 'Frame duration must be a non-negative integer.');
        }
        return duration.frames;
      }
      if ('seconds' in duration) {
        try {
          return secondsToFrames(duration.seconds, frameRate, spec.quantize);
        } catch (error) {
          if (error instanceof RationalError) throw new TemporalError(error.code, path, error.message);
          throw error;
        }
      }
      if ('extent' in duration) {
        const extent = extents[duration.extent];
        if (!extent) throw new TemporalError('EXTENT_UNKNOWN', path, `Unknown extent "${duration.extent}".`);
        return extent.frames;
      }
      const motion = motions[duration.motion];
      if (!motion) throw new TemporalError('EXTENT_UNKNOWN', path, `Unknown motion "${duration.motion}".`);
      return motion.desiredFrames;
    };

    const resolveWindow = (id: string, path = `$.timeline.windows.${id}`): TemporalWindow => {
      const existing = windows.get(id);
      if (existing) return existing;
      const window = windowSpecs.get(id);
      if (!window) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown window "${id}".`);
      const key = `window:${id}`;
      guard(key, path);
      try {
        const present = (['from', 'until', 'for'] as const).filter((field) => window[field] !== undefined);
        if (present.length !== 2) {
          throw new TemporalError('TEMPORAL_WINDOW_ARITY', path, `Window "${id}" must specify exactly two of from/until/for.`);
        }
        const duration = window.for === undefined ? undefined : durationToFrames(window.for, `${path}.for`);
        const start = window.from === undefined
          ? referenceToFrame(window.until as TemporalRef, `${path}.until`) - (duration as number)
          : referenceToFrame(window.from, `${path}.from`);
        const end = window.until === undefined ? start + (duration as number) : referenceToFrame(window.until, `${path}.until`);
        if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end)) {
          throw new TemporalError('INVALID_INSTANT', path, 'Window boundaries must be integer frames.');
        }
        if (start < 0) throw new TemporalError('INSTANT_OUT_OF_RANGE', path, `Window "${id}" starts before frame 0.`);
        if (end <= start) throw new TemporalError('EMPTY_WINDOW', path, `Window "${id}" is empty or reversed.`);
        const resolved: TemporalWindow = { start, end };
        windows.set(id, resolved);
        return resolved;
      } finally {
        release(key);
      }
    };

    const resolveInstant = (id: string, path = `$.timeline.instants.${id}`): number => {
      const existing = instants.get(id);
      if (existing !== undefined) return existing;
      const instant = instantSpecs.get(id);
      if (!instant) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown instant "${id}".`);
      const key = `instant:${id}`;
      guard(key, path);
      try {
        const value = referenceToFrame(instant.at, `${path}.at`);
        if (!Number.isSafeInteger(value) || value < 0) {
          throw new TemporalError('INSTANT_OUT_OF_RANGE', path, `Instant "${id}" is outside the timeline.`);
        }
        instants.set(id, value);
        return value;
      } finally {
        release(key);
      }
    };

    const referenceToFrame = (ref: TemporalRef, path: string): number => {
      if (typeof ref === 'number') {
        if (!Number.isSafeInteger(ref) || ref < 0) throw new TemporalError('INVALID_INSTANT', path, 'Instant must be a non-negative integer frame.');
        return ref;
      }
      if (typeof ref === 'string') {
        if (ref === 'start') return 0;
        if (windowSpecs.has(ref)) return resolveWindow(ref).start;
        if (instantSpecs.has(ref)) return resolveInstant(ref);
        for (const suffix of ['.start', '.end'] as const) {
          if (!ref.endsWith(suffix)) continue;
          const base = ref.slice(0, -suffix.length);
          if (windowSpecs.has(base)) {
            const window = resolveWindow(base);
            return suffix === '.start' ? window.start : window.end;
          }
          if (instantSpecs.has(base)) return resolveInstant(base);
        }
        throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
      }
      if ('op' in ref) {
        if (ref.refs.length === 0) throw new TemporalError('INVALID_INSTANT', path, `${ref.op} requires at least one reference.`);
        const values = ref.refs.map((item, index) => referenceToFrame(item, `${path}.refs[${index}]`));
        return ref.op === 'latest' ? Math.max(...values) : Math.min(...values);
      }
      const offset = ref.offsetFrames ?? 0;
      if (!Number.isSafeInteger(offset)) throw new TemporalError('INVALID_INSTANT', path, 'Frame offset must be an integer.');
      const value = referenceToFrame(ref.base, `${path}.base`) + offset;
      if (value < 0) throw new TemporalError('INSTANT_OUT_OF_RANGE', path, 'Instant is before the timeline.');
      return value;
    };

    try {
      for (const id of windowSpecs.keys()) resolveWindow(id);
      for (const id of instantSpecs.keys()) resolveInstant(id);

      let frameCount: number;
      if (spec.end === undefined) {
        const ends = [...windows.values()].map((window) => window.end);
        const values = [...instants.values()];
        frameCount = Math.max(1, ...ends, ...values);
      } else if (typeof spec.end === 'number') {
        frameCount = spec.end;
        if (!Number.isSafeInteger(frameCount) || frameCount < 1) {
          throw new TemporalError('INVALID_TIMELINE_END', '$.timeline.end', 'Timeline end must be a positive integer frame.');
        }
      } else {
        if (spec.end.refs.length === 0) {
          throw new TemporalError('INVALID_TIMELINE_END', '$.timeline.end', 'Timeline end requires at least one reference.');
        }
        const values = spec.end.refs.map((ref, index) => referenceToFrame(ref, `$.timeline.end.refs[${index}]`));
        frameCount = spec.end.op === 'latest' ? Math.max(...values) : Math.min(...values);
        if (!Number.isSafeInteger(frameCount) || frameCount <= 0) {
          throw new TemporalError('INVALID_TIMELINE_END', '$.timeline.end', 'Timeline end must resolve to a positive frame.');
        }
      }

      for (const [id, window] of windows) {
        if (window.end > frameCount) {
          throw new TemporalError('INSTANT_OUT_OF_RANGE', `$.timeline.windows.${id}`, `Window "${id}" ends after the timeline (${window.end} > ${frameCount}).`);
        }
      }
      for (const [id, instant] of instants) {
        if (instant > frameCount) {
          throw new TemporalError('INSTANT_OUT_OF_RANGE', `$.timeline.instants.${id}`, `Instant "${id}" is after the timeline (${instant} > ${frameCount}).`);
        }
      }

      const resolvedWindows: Record<string, TemporalWindow> = {};
      for (const [id, window] of windows) resolvedWindows[id] = { start: window.start, end: window.end };
      const resolvedInstants: Record<string, number> = {};
      for (const [id, instant] of instants) resolvedInstants[id] = instant;

      return {
        ok: true,
        value: { frameRate: { ...frameRate }, frameCount, windows: resolvedWindows, instants: resolvedInstants },
        diagnostics: [],
      };
    } catch (error) {
      if (error instanceof TemporalError) {
        return {
          ok: false,
          errors: [{
            code: error.code,
            phase: 'temporal',
            severity: 'error',
            path: error.path,
            message: error.message,
          }],
          diagnostics: [],
        };
      }
      throw error;
    }
  };
}

export function resolveMediaExtents(
  spec: TemporalSpec,
  frameRate: { numerator: number; denominator: number },
  diagnostics: Diagnostic[],
): Record<string, TemporalExtent> {
  const extents: Record<string, TemporalExtent> = {};
  for (const extent of spec.extents) {
    if (!rationalEquals(extent.frameRate, frameRate)) {
      diagnostics.push(diagnostic({
        code: 'TEMPORAL_FRAME_RATE_MISMATCH',
        phase: 'temporal',
        path: `$.timeline.extents.${extent.id}`,
        message: `Extent "${extent.id}" uses a different frame rate than the node.`,
        ref: extent.id,
      }));
      continue;
    }
    extents[extent.id] = { frames: extent.frameCount };
  }
  return extents;
}
