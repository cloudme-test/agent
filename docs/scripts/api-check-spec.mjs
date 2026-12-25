// The specification without the API check, for the reference while the tool is not open to everybody (.vitepress/api-check.mts). The specification itself
// has it all the time: it is the server's. Every entry must be where this file says, so that a field with another name or a sentence with other words stops
// the generator instead of coming up in the docs; and nothing else may speak of the tool (MENTION).

const VALUE = 'api'
/** The operations of the tool alone, its fields of objects others use, and those objects' lists of values that have it. */
const OPERATIONS = ['list-domains']
const FIELDS = { CreateTestRequest: ['api', 'repeat'], NodeResult: ['api'], TestSummary: ['api'], SiteInfo: ['api_check', 'api_check_writes'] }
const VALUES = [['CreateTestRequest', 'kind', VALUE], ['NodeResult', 'kind', VALUE], ['TestSummary', 'kind', VALUE], ['Error', 'code', 'settings_expired']]
/** What the descriptions of fields say about it, and what stands there without it. */
const TEXTS = [
  ['CreateTestRequest', 'selection', '. API checks (kind api) run on one node when count is left out, and on official nodes only', ''],
  ['NodeInfo', 'kinds', 'doq, tls, api. ', 'doq, tls. '],
  ['NodeInfo', 'kinds', 'every type, api on official nodes only', 'every type'],
  ['NodeResult', 'error_code', 'internal, node_offline or stale_task (API checks: the node refused a writing request that was not fresh; whether an earlier copy of it ran is not known);', 'internal or node_offline;'],
]
/** The paragraph of create-test about it, with its list: from its first words to the next paragraph's. */
const PARAGRAPH = /\n\nAn API check \(kind `api`\)[\s\S]*?(?=\n\nA local name )/
const MENTION = /API checks?\b|`api`|\bapi_check|kind api\b|settings_expired|stale_task|\/account\/domains/i

/** A copy of `spec` without the API check, and the operations that are gone. */
export function withoutAPICheck(spec) {
  const out = structuredClone(spec)
  const missing = (what) => { throw new Error(`scripts/api-check-spec.mjs: ${what} is not in the specification (any more): bring the list up to date`) }
  const schema = (name) => out.components.schemas[name] ?? missing(name)
  const field = (name, key) => schema(name).properties?.[key] ?? missing(`${name}.${key}`)
  const operations = Object.values(out.paths).flatMap((item) => Object.entries(item).map(([method, op]) => ({ item, method, op })))
  const operation = (id) => operations.find((o) => o.op?.operationId === id) ?? missing(id)
  const without = (list, value, where) => (list?.includes(value) ? list.filter((v) => v !== value) : missing(`${value} in ${where}`))

  for (const id of OPERATIONS) {
    const { item, method } = operation(id)
    delete item[method]
  }
  for (const [name, keys] of Object.entries(FIELDS)) {
    for (const key of keys) {
      field(name, key)
      delete schema(name).properties[key]
      if (schema(name).required) schema(name).required = schema(name).required.filter((k) => k !== key)
    }
  }
  for (const [name, key, value] of VALUES) field(name, key).enum = without(field(name, key).enum, value, `${name}.${key}`)
  for (const [name, key, from, to] of TEXTS) {
    if (!field(name, key).description?.includes(from)) missing(`"${from}" in ${name}.${key}`)
    field(name, key).description = field(name, key).description.replace(from, () => to)
  }
  const kinds = operation('list-tests').op.parameters.find((p) => p.name === 'kind') ?? missing('kind of list-tests')
  kinds.schema.enum = without(kinds.schema.enum, VALUE, 'kind of list-tests')
  const create = operation('create-test').op
  if (!PARAGRAPH.test(create.description)) missing('the paragraph about the API check in create-test')
  create.description = create.description.replace(PARAGRAPH, '')
  const site = Object.values(operation('get-site').op.responses['200'].content)[0].example ?? missing('the example of get-site')
  for (const key of FIELDS.SiteInfo) if (!delete site[key]) missing(`${key} in the example of get-site`)
  return { spec: out, gone: new Set(OPERATIONS) }
}

/** The lines of a generated page that speak of the API check: none while it is left out. */
export const mentions = (page) => page.split('\n').filter((line) => MENTION.test(line))
