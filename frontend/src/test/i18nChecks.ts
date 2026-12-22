/**
 * The translation checks as pure functions returning one line per problem, so
 * each can be shown to fail. src/i18n/completeness.test.ts runs them.
 */
import ts from 'typescript'

type Forms = Record<string, string>
type Entry = string | { plural: Forms }

/** A dictionary as `namespace.path` to entry. The namespace is also the file name. */
export function flatten(node: object, prefix = ''): Map<string, Entry> {
  const entries = new Map<string, Entry>()
  for (const [name, value] of Object.entries(node)) {
    const key = prefix ? `${prefix}.${name}` : name
    if (typeof value === 'string' || (typeof value === 'object' && value !== null && 'plural' in value)) {
      entries.set(key, value as Entry)
    } else {
      for (const [inner, entry] of flatten(value as object, key)) entries.set(inner, entry)
    }
  }
  return entries
}

const fileOf = (id: string, key: string) => `locales/${id}/${key.split('.')[0]}.ts`

const placeholders = (text: string) => [...new Set(text.match(/\{\w+\}/g) ?? [])].sort().join(' ')

/** Missing and extra keys, plural/plain mismatches, and placeholders differing from the Turkish entry. */
export function compareDictionaries(id: string, source: object, translation: object): string[] {
  const expected = flatten(source)
  const actual = flatten(translation)
  const problems: string[] = []
  for (const [key, entry] of expected) {
    const other = actual.get(key)
    const at = `${fileOf(id, key)}: ${key}`
    if (other === undefined) {
      problems.push(`${at} is missing`)
      continue
    }
    if (typeof entry !== typeof other) {
      problems.push(`${at} must be ${typeof entry === 'string' ? 'a plain string' : 'a plural'}, as in Turkish`)
      continue
    }
    const wanted = placeholders(typeof entry === 'string' ? entry : Object.values(entry.plural).join(' '))
    const forms: [string, string][] =
      typeof other === 'string' ? [['', other]] : Object.entries(other.plural).map(([form, text]) => [`.${form}`, text])
    for (const [form, text] of forms) {
      const found = placeholders(text)
      if (found !== wanted) problems.push(`${at}${form} has placeholders [${found}], Turkish has [${wanted}]`)
    }
  }
  for (const key of actual.keys()) {
    if (!expected.has(key)) problems.push(`${fileOf(id, key)}: ${key} is extra (not in Turkish)`)
  }
  return problems
}

/** Plural entries lacking a form that Intl.PluralRules picks for the locale. */
export function missingPluralForms(id: string, locale: string, dictionary: object): string[] {
  const categories = new Intl.PluralRules(locale).resolvedOptions().pluralCategories
  const problems: string[] = []
  for (const [key, entry] of flatten(dictionary)) {
    if (typeof entry === 'string') continue
    for (const category of categories) {
      if (!entry.plural[category]) problems.push(`${fileOf(id, key)}: ${key} lacks the plural form "${category}"`)
    }
  }
  return problems
}

/** Both directions between `locales/<id>/` folders and BUILT_IN_LOADERS. */
export function loaderProblems(folders: string[], loaders: string[], known: readonly string[]): string[] {
  return [
    ...folders
      .filter((id) => !known.includes(id))
      .map((id) => `locales/${id}/ is not an id listed in i18n/languages.ts`),
    ...folders
      .filter((id) => !loaders.includes(id))
      .map((id) => `locales/${id}/ has no loader in BUILT_IN_LOADERS (i18n/core.ts)`),
    ...loaders.filter((id) => !folders.includes(id)).map((id) => `loader "${id}" has no locales/${id}/index.ts`),
  ]
}

/** Codes declared in codes.go without an `errors.<code>` entry. */
export function untranslatedCodes(goSource: string, errors: object): string[] {
  const codes = [...goSource.matchAll(/^\s*Code\w+\s*=\s*"([^"]+)"/gm)].map((match) => match[1])
  if (codes.length === 0) return ['no codes found in backend/internal/httputil/codes.go']
  return codes
    .filter((code) => !Object.prototype.hasOwnProperty.call(errors, code))
    .map((code) => `locales/tr/errors.ts: errors.${code} is missing (backend/internal/httputil/codes.go)`)
}

/** JSX attributes and component props whose value the viewer reads or hears. */
const VISIBLE_ATTRIBUTES = new Set([
  'aria-label',
  'aria-description',
  'aria-roledescription',
  'aria-valuetext',
  'title',
  'alt',
  'placeholder',
  'label',
  'description',
  'detail',
  'hint',
  'term',
])

const TURKISH = /[çğıöşüÇĞİÖŞÜ]/
const LETTER = /\p{L}/u

export interface Allowed {
  /** Path under src/, or '*' for every file. */
  file: string
  /** The flagged text, trimmed, with whitespace collapsed. */
  text: string
  reason: string
}

export interface Finding {
  file: string
  line: number
  text: string
}

type TextNode = ts.StringLiteralLike | ts.TemplateHead | ts.TemplateMiddle | ts.TemplateTail | ts.JsxText

/** The literals an expression can evaluate to. Calls are not followed: `t('key')` is not text. */
function shownLiterals(node: ts.Expression): TextNode[] {
  if (ts.isStringLiteralLike(node)) return [node]
  if (ts.isTemplateExpression(node)) {
    return [node.head, ...node.templateSpans.flatMap((span) => [...shownLiterals(span.expression), span.literal])]
  }
  if (ts.isParenthesizedExpression(node)) return shownLiterals(node.expression)
  if (ts.isConditionalExpression(node)) return [...shownLiterals(node.whenTrue), ...shownLiterals(node.whenFalse)]
  if (ts.isBinaryExpression(node)) {
    const operator = node.operatorToken.kind
    // The left of && is a condition, never shown.
    if (operator === ts.SyntaxKind.AmpersandAmpersandToken) return shownLiterals(node.right)
    if (
      operator === ts.SyntaxKind.BarBarToken ||
      operator === ts.SyntaxKind.QuestionQuestionToken ||
      operator === ts.SyntaxKind.PlusToken
    ) {
      return [...shownLiterals(node.left), ...shownLiterals(node.right)]
    }
  }
  return []
}

const isConsoleCall = (node: ts.Node) =>
  ts.isCallExpression(node) &&
  ts.isPropertyAccessExpression(node.expression) &&
  node.expression.expression.getText() === 'console'

/** Text written in the code instead of the dictionary. `file` is relative to src/. */
export function hardcodedText(file: string, source: string): Finding[] {
  const tree = ts.createSourceFile(
    file,
    source,
    ts.ScriptTarget.Latest,
    true,
    file.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
  )
  const found = new Map<number, Finding>()
  const flag = (node: ts.Node, text: string) => {
    found.set(node.getStart(tree), {
      file,
      line: tree.getLineAndCharacterOfPosition(node.getStart(tree)).line + 1,
      text: text.trim().replace(/\s+/g, ' '),
    })
  }
  const flagShown = (expression: ts.Expression) => {
    for (const literal of shownLiterals(expression)) if (LETTER.test(literal.text)) flag(literal, literal.text)
  }

  const visit = (node: ts.Node) => {
    if (isConsoleCall(node)) return
    if (ts.isJsxText(node)) {
      if (LETTER.test(node.text.replace(/&\w+;/g, ''))) flag(node, node.text)
    } else if (ts.isJsxAttribute(node) && VISIBLE_ATTRIBUTES.has(node.name.getText(tree))) {
      const value = node.initializer
      if (value && ts.isStringLiteral(value) && LETTER.test(value.text)) flag(value, value.text)
      else if (value && ts.isJsxExpression(value) && value.expression) flagShown(value.expression)
    } else if (ts.isJsxExpression(node) && !ts.isJsxAttribute(node.parent) && node.expression) {
      flagShown(node.expression)
    } else if (
      (ts.isStringLiteralLike(node) ||
        ts.isTemplateHead(node) ||
        ts.isTemplateMiddle(node) ||
        ts.isTemplateTail(node) ||
        ts.isRegularExpressionLiteral(node)) &&
      TURKISH.test(node.text)
    ) {
      flag(node, node.text)
    }
    ts.forEachChild(node, visit)
  }
  visit(tree)
  return [...found.values()]
}

/** Findings not on the allow list, and allow-list lines that no longer match anything. */
export function hardcodedTextProblems(sources: Record<string, string>, allowed: readonly Allowed[]): string[] {
  const used = new Set<Allowed>()
  const problems: string[] = []
  for (const [file, source] of Object.entries(sources)) {
    for (const finding of hardcodedText(file, source)) {
      const entry = allowed.find((a) => (a.file === '*' || a.file === file) && a.text === finding.text)
      if (entry) used.add(entry)
      else {
        problems.push(
          `src/${file}:${finding.line}: hardcoded text "${finding.text}" (move it to src/i18n/locales/tr/)`,
        )
      }
    }
  }
  for (const entry of allowed) {
    if (!used.has(entry)) problems.push(`allow list: "${entry.text}" (${entry.file}) no longer matches; remove it`)
  }
  return problems
}
