/** Message and type primitives. Kept free of runtime state so dictionaries can import it. */

export interface PluralForms {
  zero?: string
  one?: string
  two?: string
  few?: string
  many?: string
  other: string
}

export interface PluralMessage<F extends PluralForms = PluralForms> {
  readonly plural: F
}

/** Marks a message that varies with `count`, following Intl.PluralRules. */
export function plural<const F extends PluralForms>(forms: F): PluralMessage<F> {
  return { plural: forms }
}

/** The shape another language's dictionary must have: same keys, any wording. */
export type Translation<T> = {
  [K in keyof T]: T[K] extends string ? string : T[K] extends PluralMessage ? PluralMessage : Translation<T[K]>
}

export type MessageKeys<T> = {
  [K in keyof T & string]: T[K] extends string | PluralMessage ? K : `${K}.${MessageKeys<T[K]>}`
}[keyof T & string]

export type MessageAt<T, K extends string> = K extends `${infer Head}.${infer Rest}`
  ? Head extends keyof T
    ? MessageAt<T[Head], Rest>
    : never
  : K extends keyof T
    ? T[K]
    : never

type Placeholders<S> = S extends `${string}{${infer Name}}${infer Rest}` ? Name | Placeholders<Rest> : never

export type ParamNames<M> =
  M extends PluralMessage<infer F> ? 'count' | Placeholders<F[keyof F]> : Placeholders<M>

type ParamsFor<N extends string> = { [P in N]: P extends 'count' ? number : string | number }

/** Variadic so that a message without placeholders takes no second argument. */
export type MessageArgs<M> = [ParamNames<M>] extends [never] ? [] : [params: ParamsFor<ParamNames<M>>]
