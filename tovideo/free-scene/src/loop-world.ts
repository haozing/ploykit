import type { AlgorithmRegistrySet, MotionPreset, NodeDefinitionRegistry, SemanticDeclaration } from 'semantic-node-compiler/algorithms';

/**
 * Makes the four loop presets compilable for ONE request, and returns the
 * Algorithm Set version to compile under.
 *
 * A loop preset is not a built-in, and the compiler lets a motion preset
 * through three gates. Each was confirmed by compiling, not assumed:
 *
 *   registry      the preset must be registered. `pulse@v1` is already there —
 *                 a one-shot built-in — so the loop is `free-scene-pulse`.
 *   the Set       the compiler publishes, for an Algorithm Set, only the
 *                 presets that set SELECTS, and validates preset names against
 *                 that published list. A set's selections are frozen and a
 *                 version cannot be redefined, so the only way to select a new
 *                 preset is a new set: the base set's selections plus the
 *                 loops, under `loopSetVersion`.
 *   the definition  the root node definition lists the presets it accepts, and
 *                 `freeform`'s list is the built-ins. So a definition of our
 *                 own, `definitionName`, accepts exactly the four loops.
 *
 * The definition is derived from `freeform`, so a loop scene is the same KIND
 * of node as any other — same elements, relations, instances and groups — and
 * differs in one thing: which motions it accepts.
 *
 * Both registries are mutated. They must be this request's own and unsealed:
 * the compiler seals them when it is created.
 */
export function addLoopWorld(
  algorithms: AlgorithmRegistrySet,
  definitions: NodeDefinitionRegistry,
  options: {
    /** The preset of each loop, already built for this request's frames-per-beat. */
    presets: readonly MotionPreset[];
    /** The Algorithm Set whose selections are kept exactly as they are. */
    baseSetVersion: string;
    /** The set that is defined: `baseSetVersion` plus the loop presets. */
    loopSetVersion: string;
    definitionName: string;
    declaration: (preset: string, summary: string) => SemanticDeclaration;
  },
): string {
  const { presets, baseSetVersion, loopSetVersion, definitionName, declaration } = options;
  for (const preset of presets) {
    algorithms.motion.register(preset.name, preset.version, preset, {
      semantics: [declaration(preset.name, `Beat-locked loop preset ${preset.name}.`)],
    });
  }

  const freeform = definitions.get('freeform');
  definitions.register({
    ...freeform,
    name: definitionName,
    description: 'A frozen scene with a beat-locked loop: what freeform accepts, plus the loop presets.',
    // `MotionPresetName` is the built-in union; a loop's name is not in it.
    accepts: { ...freeform.accepts, motions: [...presets.map((preset) => preset.name)] as typeof freeform.accepts.motions },
  });

  // Every selection of the base set, kept as it is; the loops are ADDED.
  const base = algorithms.getSet(baseSetVersion).selections;
  algorithms.defineSet({
    version: loopSetVersion,
    selections: {
      layout: { ...base.layout },
      relation: { ...base.relation },
      temporal: { ...base.temporal },
      motion: { ...base.motion, ...Object.fromEntries(presets.map((preset) => [preset.name, preset.version])) },
      style: { ...base.style },
    },
  });
  return loopSetVersion;
}
