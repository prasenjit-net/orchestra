import { useId } from 'react'

/**
 * Returns a function that builds DOM ids unique to this component instance,
 * so form labels can point at their controls (`htmlFor` / `id`) even when the
 * same editor is rendered more than once.
 */
export function useFieldId() {
  const prefix = useId()
  return (name: string) => `${prefix}-${name}`
}
