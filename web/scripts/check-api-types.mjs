// Guard both SFC scripts and ordinary TypeScript, including untracked source files during development.
import { readFileSync, readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { join, relative } from 'node:path'
import ts from 'typescript'
import { parse } from '@vue/compiler-sfc'

const base = fileURLToPath(new URL('../', import.meta.url))
const legacyLimits = JSON.parse(readFileSync(new URL('./legacy-api-usage.json', import.meta.url), 'utf8'))
const failures = []
function visitDirectory(directory) {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const path = join(directory, entry.name)
    if (entry.isDirectory()) visitDirectory(path)
    else if (/\.(vue|tsx?)$/.test(entry.name)) check(path)
  }
}
function check(path) {
  const name = relative(base, path).split('\\').join('/')
  const source = readFileSync(path, 'utf8')
  const isVue = name.endsWith('.vue')
  const blocks = isVue ? parse(source, { filename: name }).descriptor : null
  const scripts = blocks ? [blocks.script?.content, blocks.scriptSetup?.content].filter(Boolean) : [source]
  let uses = 0
  for (const script of scripts) {
    const ast = ts.createSourceFile(name, script, ts.ScriptTarget.Latest, true, name.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
    function inspect(node) {
      if (node.kind === ts.SyntaxKind.AnyKeyword) {
        // This one alias is the bounded migration path for pre-contract map responses.
        const decl = node.parent?.parent
        const boundary = name === 'src/api/legacy.ts' && ts.isTypeAliasDeclaration(decl) && decl.name.text === 'LegacyFields'
        if (!boundary) failures.push(name+' contains an explicit any')
      }
      if (ts.isIdentifier(node) && node.text === 'LegacyFields') uses++
      ts.forEachChild(node, inspect)
    }
    inspect(ast)
  }
  if (blocks?.template) {
    uses += (blocks.template.content.match(/@vue-generic\s*\{[^}]*\bLegacyFields\b/g) ?? []).length
    if (/\bas\s+any\b|@vue-generic\s*\{\s*any\s*\}/.test(blocks.template.content)) {
      failures.push(name+' uses any in its template')
    }
  }
  if (name !== 'src/api/legacy.ts' && uses > (legacyLimits[name] ?? 0)) {
    failures.push(name+' adds legacy field access; use a named endpoint or input type')
  }
}
visitDirectory(join(base, 'src'))
visitDirectory(join(base, 'tests'))
if (failures.length) {
  process.stderr.write([...new Set(failures)].join('\n')+'\n')
  process.exitCode = 1
}
