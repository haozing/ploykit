/**
 * Protocol and spec versions. These strings are part of the public contract:
 * bumping them is a breaking change for Agents and backend integrators.
 *
 * v2 introduced the semantic layout language (flow/overlay/free), closed paint
 * and typography tokens, and a strict artifact schema.
 * v3 (intent) adds semantic size scales (`small/medium/large`), the
 * `flash-in` preset and versioned layout resolvers. Intent v2 is rejected.
 * v4 (intent) adds nested `group` containers, `place.between` and relation
 * labels. Intent v3 is rejected: the language is a closed, versioned surface.
 * v3 (artifact) adds explicit MotionTrack easing and the scene background.
 * v4 (artifact) records the MeasurementProvider identity and font
 * fingerprint in provenance.
 * v5 (artifact) records the selected LayoutResolver in provenance.
 * v6 (artifact) adds the optional relation `label` annotation.
 * v8 (artifact) records the controlled relation render policy
 * (`strokePattern`/`markerEnd`/`crossing`) as required fields. A v7 artifact is
 * rejected so adapters must recompile instead of silently inventing defaults.
 * v9 (artifact) records the line-boil algorithm id, closing G4. A v8 artifact is
 * rejected so a backend cannot guess a different wobble algorithm.
 *
 * v6 (intent, additive rollout) adds recursive structured Props (closed
 * objects / nested arrays). v5 remains accepted while definitions migrate; a
 * v5 intent naming a definition with structured inputs is rejected with
 * `DEFINITION_INPUT_VERSION` rather than silently extending the v5 language.
 */
export const INTENT_SPEC_VERSION = '5';
export const NODE_SPEC_VERSION = '5';
export const ARTIFACT_PROTOCOL_VERSION = '9';
/** Intent versions this compiler understands. The language is still closed. */
export const SUPPORTED_INTENT_SPEC_VERSIONS = ['5', '6'] as const;

/** Semantic style name visible to Agents. */
export const DEFAULT_STYLE_NAME = 'default';
/** Registry-side style version. */
export const DEFAULT_STYLE_VERSION = '1';
/** Versioned composition of all five algorithm families. */
export const DEFAULT_ALGORITHM_SET_VERSION = 'studio-default@4';
/** Built-in open-ended node definition used when the intent names none. */
export const DEFAULT_DEFINITION_NAME = 'freeform';
export const DEFAULT_DEFINITION_VERSION = '1';
