import { expect } from 'vitest'
import { axe } from 'vitest-axe'
// The package's main entry exports `axe` but not the matcher function (that
// lives in the `matchers` subpath), and its `extend-expect` entry augments the
// pre-Vitest-3 `Vi.Assertion` namespace, which Vitest 3 no longer reads. So the
// matcher is registered here and typed against the interface Vitest 3 uses —
// otherwise `expect(results).toHaveNoViolations()` would not compile, and
// `tsc` runs over src/ as part of `npm run build`.
import { toHaveNoViolations, type AxeMatchers } from 'vitest-axe/dist/matchers'

declare module 'vitest' {
  // An augmentation is empty by definition; `T` has to keep its name because
  // declaration merging requires identical type parameters.
  // eslint-disable-next-line @typescript-eslint/no-empty-object-type, @typescript-eslint/no-unused-vars
  interface Assertion<T = any> extends AxeMatchers {}
}

// Object form on purpose: Vitest 3 silently ignores the bare-function form
// `expect.extend(toHaveNoViolations)`, which is what the package's own
// extend-expect entry does.
expect.extend({ toHaveNoViolations })

export { axe }
