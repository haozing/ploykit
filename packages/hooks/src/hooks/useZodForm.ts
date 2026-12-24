
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm, type FieldValues, type UseFormProps, type UseFormReturn } from 'react-hook-form'

/**
 * Minimal structural contract for a zod schema -- **accepts both full `zod` and `zod/mini`**.
 *
 * @hookform/resolvers/zod checks `"_zod" in schema` at runtime, which both satisfy, and both
 * error objects are recognized too (mini errors also carry `_zod.traits = ["$ZodError"]`).
 * But the two schema sets are different classes, and classic `ZodSchema<T, T>` does not
 * accept mini's, so we fall back to the one method the resolver actually calls.
 *
 * Why not standardize on mini's own types: `useZodForm` is a public API exported by the
 * framework and products may pass either kind; pinning the type to one of them would force
 * products to change their import path.
 */
export interface ZodFormSchema<T> {
  parse: (...args: never[]) => T
}

export interface ZodFormOptions<T extends FieldValues> extends UseFormProps<T> {
  schema: ZodFormSchema<T>
}

export function useZodForm<T extends FieldValues>(opts: ZodFormOptions<T>): UseFormReturn<T> {
  const { schema, ...rest } = opts
  return useForm<T>({ ...rest, resolver: zodResolver(schema as never) })
}
