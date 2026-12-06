/**
 * Node input schema -> the catalog's JSON-Schema subset.
 *
 * The AUTHORITATIVE input contract of a node definition lives in the TS
 * registry (`NodeInputSchema`: per-property `required` flags, recursive
 * `items`/`properties`). The catalog's `inputSchema` is a JSON Schema subset
 * the Studio form reads (`required` as an array, `type` per property), so the
 * export converts one into the other WITHOUT losing depth: object properties,
 * array item schemas and bounds travel through.
 *
 * Delivery audit r3, T3-10: the Go mirror used to publish keys only, so the
 * production Studio form could not tell an array from a string and had no
 * object branch at all — native `card` (a declared object) was edited as a
 * string. One conversion, shared by the exporter and the matrix's drift
 * check, is what keeps the two sides equal.
 */

/** @typedef {{ type?: string, required?: boolean, properties?: Record<string, any>, items?: any, [k: string]: any }} InputProperty */

/**
 * @param {Record<string, InputProperty>} properties
 * @returns {Record<string, any>}
 */
function convertProperties(properties) {
  /** @type {Record<string, any>} */
  const out = {};
  for (const [key, raw] of Object.entries(properties ?? {})) {
    const { required: _required, ...prop } = raw ?? {};
    const converted = { ...prop };
    if (prop.type === 'object') {
      const nested = convertObject(prop);
      out[key] = nested;
      continue;
    }
    if (prop.type === 'array') {
      converted.items = convertItem(prop.items);
    }
    out[key] = converted;
  }
  return out;
}

/** @param {InputProperty} prop */
function convertObject(prop) {
  const required = [];
  for (const [key, child] of Object.entries(prop.properties ?? {})) {
    if (child?.required) required.push(key);
  }
  const out = { type: 'object', properties: convertProperties(prop.properties) };
  if (required.length > 0) out.required = required;
  out.additionalProperties = false;
  return out;
}

/** @param {InputProperty | undefined} items */
function convertItem(items) {
  if (!items) return undefined;
  const { required: _required, ...rest } = items;
  if (items.type === 'object') return convertObject(items);
  if (items.type === 'array') {
    return { ...rest, items: convertItem(items.items) };
  }
  return { ...rest };
}

/**
 * @param {{ properties?: Record<string, InputProperty>, additionalProperties?: boolean }} inputs
 * @returns {{ type: 'object', properties: Record<string, any>, required?: string[], additionalProperties: false, $comment: string }}
 */
export function nodeInputSchemaToJSONSchema(inputs) {
  const required = [];
  for (const [key, prop] of Object.entries(inputs?.properties ?? {})) {
    if (prop?.required) required.push(key);
  }
  const out = {
    $comment:
      'top-level input schema exported from the tovideo node-compiler definition registry (scripts/export-input-schemas.mts); the registry is authoritative — this file is its JSON-Schema projection',
    type: 'object',
    properties: convertProperties(inputs?.properties),
  };
  if (required.length > 0) out.required = required;
  out.additionalProperties = false;
  return out;
}
