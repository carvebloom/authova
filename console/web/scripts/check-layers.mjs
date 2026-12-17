import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join, normalize } from 'node:path'
import ts from 'typescript'

// Keep type-only dependencies in the graph. Moving an import to a lazy
// boundary does not grant permission to reach into another feature.
const sharedFeatures = new Set([
  'session/useSession',
  'audit/auditLabels',
  'operations/UserDirectory',
  'operations/JobCenter',
  'operations/useOperationAccess',
  'operations/UserTools',
  'users/userLookup',
])
const files = new Map()
for (const path of readdirSync('src', { recursive: true })) {
  if (path.endsWith('.css')) {
    const css = readFileSync(join('src', path), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').trim()
    if (!css) throw Error(path + ' is an empty stylesheet')
    if (css.split('\n').length > 600) throw Error(path + ' exceeds the stylesheet line budget')
    continue
  }
  if (!/\.tsx?$/.test(path) || /(^test\/|\.test\.|\.d\.ts$)/.test(path)) continue
  const source = readFileSync(join('src', path), 'utf8')
  const id = path.replace(/\.tsx?$/, '')
  if (path.endsWith('.tsx') && source.trimEnd().split('\n').length > 350)
    throw Error(path + ' exceeds 350 lines')
  files.set(id, source)
}

const edges = new Map()
for (const [id, source] of files) {
  const deps = []
  for (const { fileName } of ts.preProcessFile(source, true, true).importedFiles) {
    if (!fileName.startsWith('.') || fileName.endsWith('.css')) continue
    let dep = normalize(join(dirname(id), fileName)).replace(/\.[jt]sx?$/, '')
    if (!files.has(dep)) dep += '/index'
    if (!files.has(dep)) throw Error(id + ' unresolved dependency ' + fileName)
    if (
      (id.startsWith('api/') && !dep.startsWith('api/')) ||
      (id.startsWith('shared/') && dep.startsWith('features/')) ||
      (id.startsWith('features/') &&
        dep.startsWith('features/') &&
        id.split('/')[1] !== dep.split('/')[1] &&
        !sharedFeatures.has(dep.slice('features/'.length)))
    ) {
      throw Error(id + ' forbidden dependency ' + dep)
    }
    deps.push(dep)
  }
  if (!id.startsWith('api/')) {
    const file = ts.createSourceFile(id + '.tsx', source, ts.ScriptTarget.Latest)
    function check(node) {
      if (
        (ts.isIdentifier(node) && node.text === 'apiFetch') ||
        (ts.isCallExpression(node) && node.expression.getText(file) === 'fetch')
      )
        throw Error(id + ' must use an API module')
      ts.forEachChild(node, check)
    }
    check(file)
  }
  edges.set(id, deps)
}
const visited = new Set(),
  stack = new Set()
function visit(id) {
  if (stack.has(id)) throw Error('Dependency cycle ' + [...stack, id].join(' -> '))
  if (visited.has(id)) return
  stack.add(id)
  for (const dep of edges.get(id)) visit(dep)
  stack.delete(id)
  visited.add(id)
}
for (const id of files.keys()) visit(id)
console.log('Checked ' + files.size + ' frontend modules')
