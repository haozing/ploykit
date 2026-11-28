/**
 * Argument validation against the tool's own `inputSchema`.
 *
 * The MCP SDK does not do this. It validates the shape of the request
 * envelope (method, name, arguments present) with zod and then hands
 * `arguments` to the handler untouched: `inputSchema` is documentation for
 * the client. A client that ignores it — or an agent that misremembers a
 * field name — gets no error. `freeze_scene` was called with `sneaky: true`,
 * the unknown key was ignored, and the answer was "ok" for a call that was
 * never made.
 *
 * So the server checks the CALL here — argument names, presence, types —
 * with a JSON Schema validator the SDK already depends on (ajv; nothing new
 * is added to the package). It does not check inside an argument that has
 * an authority of its own (see `opaquePayloads` below).
 */

import Ajv2020 from 'ajv/dist/2020.js';

const ajv = new Ajv2020({ allErrors: true, strict: false, verbose: true });

/** Compiled validators, keyed by the tool they belong to. */
const compiled = new Map();

/**
 * A tool may declare some of its arguments as `opaquePayloads`: values with
 * an authority of their own that validates them and reports with stable
 * codes. For those the check stops at "present, and of the declared type".
 *
 * The published schema stays complete — a client generating a form from it
 * gets every field. But the SERVER does not enforce the payload's structure,
 * because the authority does it better: `register_component` hands a
 * declaration to the compiler, which answers with
 * `DECLARATION_STYLE_KEY_FORBIDDEN` at an exact path. Validating the
 * declaration against the schema first turned that structured refusal into
 * a sentence of schema prose, and took the stable code away from the caller.
 */
function validationSchema(tool) {
  const payloadNames = tool.opaquePayloads ?? [];
  if (payloadNames.length === 0) return tool.inputSchema;
  const schema = structuredClone(tool.inputSchema);
  for (const name of payloadNames) {
    const declared = tool.inputSchema.properties?.[name];
    if (declared === undefined) continue;
    // Keep only what the payload IS, not what it contains.
    schema.properties[name] = Object.fromEntries(
      Object.entries(declared).filter(([key]) => ['type', 'description', 'oneOf', 'anyOf'].includes(key)),
    );
  }
  return schema;
}

function validatorFor(tool) {
  let validate = compiled.get(tool);
  if (validate === undefined) {
    validate = ajv.compile(validationSchema(tool));
    compiled.set(tool, validate);
  }
  return validate;
}

/** A value on one line, truncated, for an error message. */
function shown(value) {
  const text = typeof value === 'string' ? value : (JSON.stringify(value) ?? String(value));
  const line = text.replace(/\s+/gu, ' ').trim();
  return line.length > 60 ? `${line.slice(0, 57)}...` : line;
}

/**
 * Validates `args` against `tool.inputSchema`.
 * Returns null when valid; otherwise a message that names what is wrong and
 * what was sent, so the caller can correct the call in one step.
 */
export function argumentProblem(tool, args) {
  const validate = validatorFor(tool);
  if (validate(args)) return null;
  const errors = (validate.errors ?? []).map((error) => ({ ...error }));
  const problems = [];
  for (const error of errors) {
    // ajv's instancePath for an error IN an object is the path TO that
    // object: "" for the arguments themselves, "/viewport" for an error
    // inside `viewport`. The object is the top level exactly when the path
    // is empty.
    const inArguments = error.instancePath === '';
    const target = inArguments ? 'arguments' : error.instancePath.slice(1).replaceAll('/', '.');
    switch (error.keyword) {
      case 'additionalProperties': {
        const extra = error.params?.additionalProperty;
        // "This tool takes" is only true of the arguments themselves. Deeper
        // down it would be the accepted keys of some nested object, which is
        // not known here, and saying it was misleading.
        problems.push(inArguments
          ? `unknown argument "${extra}"; this tool takes: ${Object.keys(tool.inputSchema.properties ?? {}).join(', ')}`
          : `unknown property "${extra}" at ${target}`);
        break;
      }
      case 'required': {
        const missing = error.params?.missingProperty;
        problems.push(inArguments
          ? `missing required argument "${missing}"`
          : `missing required property "${missing}" at ${target}`);
        break;
      }
      case 'type':
        problems.push(`${target} must be of type ${error.params?.type}; received ${shown(error.data)}`);
        break;
      case 'enum':
        problems.push(`${target} must be one of ${JSON.stringify(error.params?.allowedValues)}; received ${shown(error.data)}`);
        break;
      case 'minimum':
      case 'exclusiveMinimum':
      case 'maximum':
      case 'exclusiveMaximum':
      case 'minLength':
      case 'maxLength':
        problems.push(`${target} ${error.message}; received ${shown(error.data)}`);
        break;
      default:
        problems.push(`${target} ${error.message}${error.data !== undefined ? `; received ${shown(error.data)}` : ''}`);
    }
  }
  return `Invalid arguments for ${tool.name}: ${[...new Set(problems)].join('; ')}.`;
}
