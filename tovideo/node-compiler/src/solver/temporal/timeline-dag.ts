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
        const extent = Object.hasOwn(extents, duration.extent) ? extents[duration.extent] : undefined;
        if (!extent) throw new TemporalError('EXTENT_UNKNOWN', path, `Unknown extent "${duration.extent}".`);
        return extent.frames;
      }
      const motion = Object.hasOwn(motions, duration.motion) ? motions[duration.motion] : undefined;
      if (!motion) throw new TemporalError('EXTENT_UNKNOWN', path, `Unknown motion "${duration.motion}".`);
      return motion.desiredFrames;
    };

    // Non-recursive reference evaluation: dependencies are topologically
    // ordered before any window/instant is computed, so a long chain cannot
    // overflow the call stack regardless of declaration order.
    const referenceToFrame = (ref: TemporalRef, path: string): number => {
      if (typeof ref === 'number') {
        if (!Number.isSafeInteger(ref) || ref < 0) throw new TemporalError('INVALID_INSTANT', path, 'Instant must be a non-negative integer frame.');
        return ref;
      }
      if (typeof ref === 'string') {
        if (ref === 'start') return 0;
        if (windowSpecs.has(ref)) {
          const resolved = windows.get(ref);
          if (resolved === undefined) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
          return resolved.start;
        }
        if (instantSpecs.has(ref)) {
          const resolved = instants.get(ref);
          if (resolved === undefined) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
          return resolved;
        }
        for (const suffix of ['.start', '.end'] as const) {
          if (!ref.endsWith(suffix)) continue;
          const base = ref.slice(0, -suffix.length);
          if (windowSpecs.has(base)) {
            const window = windows.get(base);
            if (window === undefined) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
            return suffix === '.start' ? window.start : window.end;
          }
          if (instantSpecs.has(base)) {
            const resolved = instants.get(base);
            if (resolved === undefined) throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
            return resolved;
          }
        }
        throw new TemporalError('UNKNOWN_REFERENCE', path, `Unknown temporal reference "${ref}".`);
      }
      if ('op' in ref) {
        if (ref.refs.length === 0) throw new TemporalError('INVALID_INSTANT', path, `${ref.op} requires at least one reference.`);
        let best: number | undefined;
        for (const [index, item] of ref.refs.entries()) {
          const value = referenceToFrame(item, `${path}.refs[${index}]`);
          best = best === undefined
            ? value
            : ref.op === 'latest'
              ? Math.max(best, value)
              : Math.min(best, value);
        }
        return best ?? 0;
      }
      const offset = ref.offsetFrames ?? 0;
      if (!Number.isSafeInteger(offset)) throw new TemporalError('INVALID_INSTANT', path, 'Frame offset must be an integer.');
      const value = referenceToFrame(ref.base, `${path}.base`) + offset;
      if (value < 0) throw new TemporalError('INSTANT_OUT_OF_RANGE', path, 'Instant is before the timeline.');
      return value;
    };

    const collectDependencies = (ref: TemporalRef, out: Set<string>): void => {
      if (typeof ref === 'string') {
        if (ref === 'start') return;
        if (windowSpecs.has(ref)) {
          out.add(`window:${ref}`);
          return;
        }
        if (instantSpecs.has(ref)) {
          out.add(`instant:${ref}`);
          return;
        }
        for (const suffix of ['.start', '.end'] as const) {
          if (!ref.endsWith(suffix)) continue;
          const base = ref.slice(0, -suffix.length);
          if (windowSpecs.has(base)) out.add(`window:${base}`);
          else if (instantSpecs.has(base)) out.add(`instant:${base}`);
          return;
        }
        return;
      }
      if (typeof ref === 'number') return;
      if ('op' in ref) {
        for (const item of ref.refs) collectDependencies(item, out);
        return;
      }
      collectDependencies(ref.base, out);
    };

    const nodeKey = (kind: 'window' | 'instant', id: string): string => `${kind}:${id}`;
    const dependencies = new Map<string, Set<string>>();
    const dependents = new Map<string, string[]>();
    for (const [id, window] of windowSpecs) {
      const deps = new Set<string>();
      if (window.from !== undefined) collectDependencies(window.from, deps);
      if (window.until !== undefined) collectDependencies(window.until, deps);
      deps.delete(nodeKey('window', id));
      dependencies.set(nodeKey('window', id), deps);
    }
    for (const [id, instant] of instantSpecs) {
      const deps = new Set<string>();
      collectDependencies(instant.at, deps);
      deps.delete(nodeKey('instant', id));
      dependencies.set(nodeKey('instant', id), deps);
    }
    for (const [node, deps] of dependencies) {
      for (const dep of deps) {
        if (!dependencies.has(dep)) continue;
        const list = dependents.get(dep) ?? [];
        list.push(node);
        dependents.set(dep, list);
      }
    }

    const computeWindow = (id: string): void => {
      const window = windowSpecs.get(id);
      if (window === undefined) return;
      const path = `$.timeline.windows.${id}`;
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
      windows.set(id, { start, end });
    };

    const computeInstant = (id: string): void => {
      const instant = instantSpecs.get(id);
      if (instant === undefined) return;
      const path = `$.timeline.instants.${id}`;
      const value = referenceToFrame(instant.at, `${path}.at`);
      if (!Number.isSafeInteger(value) || value < 0) {
        throw new TemporalError('INSTANT_OUT_OF_RANGE', path, `Instant "${id}" is outside the timeline.`);
      }
      instants.set(id, value);
    };

    try {
      // Kahn topological order over the dependency graph.
      const indegree = new Map<string, number>();
      for (const [node, deps] of dependencies) {
        let count = 0;
        for (const dep of deps) if (dependencies.has(dep)) count += 1;
        indegree.set(node, count);
      }
      const queue = [...dependencies.keys()].filter((node) => (indegree.get(node) ?? 0) === 0);
      const order: string[] = [];
      for (let head = 0; head < queue.length; head += 1) {
        const node = queue[head] as string;
        order.push(node);
        for (const dependent of dependents.get(node) ?? []) {
          const next = (indegree.get(dependent) ?? 0) - 1;
          indegree.set(dependent, next);
          if (next === 0) queue.push(dependent);
        }
      }
      if (order.length !== dependencies.size) {
        const remaining = [...dependencies.keys()].find((node) => (indegree.get(node) ?? 0) > 0)
          ?? [...dependencies.keys()][0] ?? 'temporal';
        const [kind, ...rest] = remaining.split(':');
        const id = rest.join(':');
        const path = kind === 'window'
          ? `$.timeline.windows.${id}`
          : `$.timeline.instants.${id}`;
        throw new TemporalError('TEMPORAL_CYCLE', path, `Temporal dependency cycle at ${remaining}.`);
      }
      for (const node of order) {
        const colon = node.indexOf(':');
        const kind = node.slice(0, colon);
        const id = node.slice(colon + 1);
        if (kind === 'window') computeWindow(id);
        else computeInstant(id);
      }

      let frameCount: number;
      if (spec.end === undefined) {
        frameCount = 1;
        for (const window of windows.values()) frameCount = Math.max(frameCount, window.end);
        for (const value of instants.values()) frameCount = Math.max(frameCount, value);
      } else if (typeof spec.end === 'number') {
        frameCount = spec.end;
        if (!Number.isSafeInteger(frameCount) || frameCount < 1) {
          throw new TemporalError('INVALID_TIMELINE_END', '$.timeline.end', 'Timeline end must be a positive integer frame.');
        }
      } else {
        if (spec.end.refs.length === 0) {
          throw new TemporalError('INVALID_TIMELINE_END', '$.timeline.end', 'Timeline end requires at least one reference.');
        }
        let best: number | undefined;
        for (const [index, ref] of spec.end.refs.entries()) {
          const value = referenceToFrame(ref, `$.timeline.end.refs[${index}]`);
          best = best === undefined
            ? value
            : spec.end.op === 'latest'
              ? Math.max(best, value)
              : Math.min(best, value);
        }
        frameCount = best ?? 0;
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
    if (Object.hasOwn(extents, extent.id)) {
      diagnostics.push(diagnostic({
        code: 'DUPLICATE_TEMPORAL_ID',
        phase: 'temporal',
        path: `$.timeline.extents.${extent.id}`,
        message: `Duplicate extent "${extent.id}".`,
        ref: extent.id,
      }));
      continue;
    }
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
