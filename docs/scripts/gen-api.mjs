// Generates the API reference from api/openapi.yaml: api/reference.md, which lists the operations by what one wants to do, and a page for each
// group (api/tests.md, …) with every operation's parameters, fields and an example. In English at the root and in every language with pages of its
// own; zhtw.ts makes the Traditional Chinese ones. Only what an API key can call (its `security` names the bearer key) is here: signing in, passkeys and
// the like are a browser's, and stand in the specification, which every page links. The groups, their order and the operations' titles in each language
// are in api-words.json; the descriptions are the specification's, in English.
// api/openapi.yaml is a copy of the private repository's server/api/openapi.yaml (the public mirror has no server/ and uses its copy).
//   gen:     first copies server/api/openapi.yaml over api/openapi.yaml when that file exists, then generates;
//   --check: exits 1 when a generated file is out of date, when an operation has no title or no group, or when server/api/openapi.yaml exists and
//            differs from the copy (run `pnpm run gen` and commit the refreshed copy).
import { copyFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { parse } from 'yaml'
import { OPEN } from '../.vitepress/switches.mts'
import { mentions, withoutAPICheck } from './api-check-spec.mjs'

const root = new URL('../', import.meta.url)
const check = process.argv.includes('--check')
const specFile = new URL('api/openapi.yaml', root)
const privateSpec = new URL('../../server/api/openapi.yaml', root)
if (existsSync(privateSpec)) {
  if (!check) {
    copyFileSync(privateSpec, specFile)
  } else if (!existsSync(specFile) || !readFileSync(privateSpec).equals(readFileSync(specFile))) {
    console.error('agent/docs/api/openapi.yaml differs from server/api/openapi.yaml: run `pnpm run gen` in agent/docs and commit the refreshed copy')
    process.exit(1)
  }
}
// Until the API check is open to everybody the reference is made without it (.vitepress/switches.mts).
const whole = parse(readFileSync(specFile, 'utf8'))
const { spec, gone } = OPEN['api-check'] ? { spec: whole, gone: new Set() } : withoutAPICheck(whole)
// And until macOS is offered, without the field of the site's settings that says so.
const siteInfo = spec.components.schemas.SiteInfo?.properties ?? {}
if (!siteInfo.macos_node) throw new Error('gen-api.mjs: SiteInfo has no macos_node (any more): take this out, or bring the name up to date')
if (!OPEN.macos) delete siteInfo.macos_node
const words = JSON.parse(readFileSync(new URL('scripts/api-words.json', root), 'utf8'))
for (const g of words.groups) g.operations = g.operations.filter((id) => !gone.has(id))
const SPEC_URL = 'https://www.cloud.me/api/v1/openapi.yaml'
/** The pages' own words. `scopes` are the permissions as the page for API keys names them. */
const L = {
  en: { dir: '', title: 'API reference', intro: 'Every operation an API key can call.', whole: 'The whole specification, with what only a browser session can call', all: 'All operations', english: '',
    op: 'Operation', request: 'Request', scope: 'Permission', scopes: { read: 'Read only', test: 'Run tests', monitor: 'Manage monitors and notification channels', node: 'Manage nodes' },
    params: 'Parameters', body: 'Request body', answer: 'Answer', field: 'Name', type: 'Type', req: 'required', desc: 'Description',
    where: { path: 'path', query: 'query', header: 'header' }, objects: 'Objects', nothing: 'No content.', errors: 'Errors', errorsText: 'An operation that is refused answers with a status of 400 or above and this object. `code` says why, `details` what it is about.', list: 'list of' },
  zh: { dir: 'zh-cn/', title: '接口参考', intro: 'API Key 可以调用的全部接口。', whole: '完整规范，包括只有浏览器登录后才能调用的接口', all: '全部接口', english: '参数和字段的说明取自接口规范，为英文。',
    op: '接口', request: '请求', scope: '权限', scopes: { read: '只读', test: '发起测试', monitor: '管理监控和通知渠道', node: '管理节点' },
    params: '参数', body: '请求体', answer: '响应', field: '名称', type: '类型', req: '必填', desc: '说明',
    where: { path: '路径', query: '查询', header: '请求头' }, objects: '对象', nothing: '没有内容。', errors: '错误', errorsText: '请求被拒绝时，返回 400 或以上的状态码和这个对象：`code` 说明原因，`details` 说明具体涉及什么。', list: '列表：' },
  ja: { dir: 'ja/', title: 'API リファレンス', intro: 'API キーで呼び出せるすべての操作です。', whole: 'ブラウザーのセッションでのみ呼び出せる操作も含む完全な仕様', all: 'すべての操作', english: 'パラメーターとフィールドの説明は仕様のもので、英語です。',
    op: '操作', request: 'リクエスト', scope: '権限', scopes: { read: '読み取り専用', test: 'テストの実行', monitor: '監視と通知チャネルの管理', node: 'ノードの管理' },
    params: 'パラメーター', body: 'リクエストボディ', answer: 'レスポンス', field: '名前', type: '型', req: '必須', desc: '説明',
    where: { path: 'パス', query: 'クエリ', header: 'ヘッダー' }, objects: 'オブジェクト', nothing: '内容はありません。', errors: 'エラー', errorsText: '拒否されたリクエストには、400 以上のステータスとこのオブジェクトが返されます。`code` は理由、`details` は対象を示します。', list: 'リスト：' },
  ko: { dir: 'ko/', title: 'API 참조', intro: 'API 키로 호출할 수 있는 모든 작업입니다.', whole: '브라우저 세션에서만 호출할 수 있는 작업까지 담은 전체 명세', all: '모든 작업', english: '매개변수와 필드 설명은 명세의 영어 원문입니다.',
    op: '작업', request: '요청', scope: '권한', scopes: { read: '읽기 전용', test: '테스트 실행', monitor: '모니터 및 알림 채널 관리', node: '노드 관리' },
    params: '매개변수', body: '요청 본문', answer: '응답', field: '이름', type: '형식', req: '필수', desc: '설명',
    where: { path: '경로', query: '쿼리', header: '헤더' }, objects: '객체', nothing: '내용이 없습니다.', errors: '오류', errorsText: '거부된 요청에는 400 이상의 상태 코드와 이 객체가 반환됩니다. `code`는 이유를, `details`는 관련 내용을 알려 줍니다.', list: '목록: ' },
  es: { dir: 'es/', title: 'Referencia de la API', intro: 'Todas las operaciones que admite una clave de API.', whole: 'La especificación completa, con lo que solo admite una sesión del navegador', all: 'Todas las operaciones', english: 'Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.',
    op: 'Operación', request: 'Solicitud', scope: 'Permiso', scopes: { read: 'Solo lectura', test: 'Ejecutar pruebas', monitor: 'Gestionar monitores y canales de notificación', node: 'Gestionar nodos' },
    params: 'Parámetros', body: 'Cuerpo de la solicitud', answer: 'Respuesta', field: 'Nombre', type: 'Tipo', req: 'obligatorio', desc: 'Descripción',
    where: { path: 'ruta', query: 'consulta', header: 'encabezado' }, objects: 'Objetos', nothing: 'Sin contenido.', errors: 'Errores', errorsText: 'Una operación rechazada responde con un estado 400 o superior y este objeto. `code` indica el motivo y `details`, a qué se refiere.', list: 'lista de' },
  ru: { dir: 'ru/', title: 'Справочник API', intro: 'Все операции, доступные по API-ключу.', whole: 'Полная спецификация, включая операции, доступные только в сеансе браузера', all: 'Все операции', english: 'Описания параметров и полей взяты из спецификации и приведены на английском языке.',
    op: 'Операция', request: 'Запрос', scope: 'Разрешение', scopes: { read: 'Только чтение', test: 'Запуск тестов', monitor: 'Управление мониторами и каналами уведомлений', node: 'Управление узлами' },
    params: 'Параметры', body: 'Тело запроса', answer: 'Ответ', field: 'Имя', type: 'Тип', req: 'обязательно', desc: 'Описание',
    where: { path: 'путь', query: 'строка запроса', header: 'заголовок' }, objects: 'Объекты', nothing: 'Нет содержимого.', errors: 'Ошибки', errorsText: 'На отклоненный запрос приходит ответ с кодом состояния 400 или выше и этим объектом. `code` указывает причину, `details` — к чему она относится.', list: 'список:' },
  'pt-BR': { dir: 'pt-br/', title: 'Referência da API', intro: 'Todas as operações que uma chave de API pode chamar.', whole: 'A especificação completa, com o que só uma sessão do navegador pode chamar', all: 'Todas as operações', english: 'As descrições dos parâmetros e dos campos vêm da especificação e estão em inglês.',
    op: 'Operação', request: 'Requisição', scope: 'Permissão', scopes: { read: 'Somente leitura', test: 'Executar testes', monitor: 'Gerenciar monitores e canais de notificação', node: 'Gerenciar nós' },
    params: 'Parâmetros', body: 'Corpo da requisição', answer: 'Resposta', field: 'Nome', type: 'Tipo', req: 'obrigatório', desc: 'Descrição',
    where: { path: 'caminho', query: 'consulta', header: 'cabeçalho' }, objects: 'Objetos', nothing: 'Sem conteúdo.', errors: 'Erros', errorsText: 'Uma operação recusada responde com um status 400 ou superior e este objeto. `code` diz o motivo e `details`, a que ele se refere.', list: 'lista de' },
}

// The permissions have the names the page for API keys gives them (the site's texts are in the private repository only).
const site = (lang) => new URL(`../../ui/locales/${lang === 'zh' ? 'zh-CN' : lang}.json`, root)
for (const [lang, t] of Object.entries(L)) {
  if (!existsSync(site(lang))) continue
  const names = JSON.parse(readFileSync(site(lang), 'utf8')).apiKeyScope
  const other = Object.keys(t.scopes).filter((k) => t.scopes[k] !== names[k])
  if (other.length) {
    console.error(`scripts/gen-api.mjs: ${lang}: ${other.map((k) => `"${t.scopes[k]}", the site says "${names[k]}"`).join('; ')}`)
    process.exit(1)
  }
}

/** Chinese and Japanese have no space between sentences, and a colon of their own. */
const wide = (lang) => lang === 'zh' || lang === 'ja'
/**
 * The specification's text as Markdown: "<" and "{{" would be markup and Vue's, and "*" emphasis (a hidden value reads "***"), but not in a code span, where
 * Markdown escapes them itself. A list keeps its marks: the specification's lists have "-".
 */
const text = (s) => String(s ?? '').replace(/\r\n/g, '\n').split(/(`[^`\n]*`)/)
  .map((part, i) => (i % 2 ? part : part.replace(/\*/g, '\\*').replace(/</g, '&lt;').replace(/\{\{/g, '{ {')
    // An address in a description is an example (https://host): as code, or VitePress makes a link of it.
    .replace(/\bhttps?:\/\/[^\s()|]*[^\s()|.,;:]/g, '`$&`'))).join('')
/** The same in a table's cell: one line, no bar that would end it. */
const cell = (s) => text(s).replace(/\s*\n\s*/g, ' ').replace(/\|/g, '\\|')
const deref = (o) => (o?.$ref ? o.$ref.split('/').slice(1).reduce((v, k) => v?.[k], spec) : o)
const nameOf = (o) => o?.$ref?.split('/').pop()
const anchor = (name) => `object-${name.toLowerCase()}`
// Path prefix of the endpoints: the path of the first server URL, relative ("/api/v1") or absolute ("https://host/api/v1"), without a trailing slash.
const base = new URL(spec.servers?.[0]?.url ?? '', 'https://example.invalid').pathname.replace(/\/+$/, '')

/** The operations an API key can call, by id, with the permission each needs. */
const ops = new Map()
for (const [path, item] of Object.entries(spec.paths ?? {})) {
  for (const method of ['get', 'post', 'put', 'patch', 'delete']) {
    const op = item[method]
    const key = op?.security?.find((s) => s.bearer)
    if (key) ops.set(op.operationId, { ...op, method: method.toUpperCase(), path, scope: key.bearer[0], parameters: [...(item.parameters ?? []), ...(op.parameters ?? [])].map(deref) })
  }
}
const grouped = words.groups.flatMap((g) => g.operations)
const wrong = [
  ...[...ops.keys()].filter((id) => !grouped.includes(id)).map((id) => `${id}: an API key can call it, but it is in no group`),
  ...grouped.filter((id) => !ops.has(id)).map((id) => `${id}: no API key can call it (any more)`),
  ...grouped.flatMap((id) => Object.keys(L).filter((l) => !words.titles[id]?.[l]).map((l) => `${id}: no title in ${l}`)),
]
if (wrong.length) {
  console.error(`scripts/api-words.json does not fit the specification:\n  ${wrong.join('\n  ')}`)
  process.exit(1)
}

/**
 * The objects a page names (`names`), and those of them that a request has (`asked`): only there does a table say which fields are required, in an answer
 * it would read as if the reader had to send them. `sent` while a request's table is made.
 */
const naming = () => ({ names: new Set(), asked: new Set(), sent: false })
const sending = (used, sent, make) => {
  used.sent = sent
  return make()
}
/** What a value is: an object of the page by its name, a list, or a plain type with its limits. */
function typeOf(t, s, used) {
  const name = nameOf(s)
  if (name) {
    used.names.add(name)
    if (used.sent) used.asked.add(name)
    return `[${name}](#${anchor(name)})`
  }
  const v = s ?? {}
  if (v.type === 'array') return `${t.list} ${typeOf(t, v.items, used)}`.replace('： ', '：')
  if (v.enum) return v.enum.filter((x) => x !== '').map((x) => `\`${x}\``).join(', ')
  const limits = [v.minimum !== undefined ? `≥ ${v.minimum}` : '', v.maximum !== undefined ? `≤ ${v.maximum}` : '', v.maxLength !== undefined ? `≤ ${v.maxLength}` : ''].filter(Boolean).join(', ')
  return [[].concat(v.type ?? 'any').join(' / '), v.format === 'date-time' ? '(RFC 3339)' : '', limits && `(${limits})`].filter(Boolean).join(' ')
}
/** A word that must not break between two of its characters, as Chinese and Japanese ones may (必 / 填): a word joiner between them. */
const unbroken = (word) => (/[\u3040-\u30ff\u4e00-\u9fff]/.test(word) ? [...word].join('\u2060') : word)
/** Fields or parameters as a table: the name, what it is and whether it must be there, what it means. */
const table = (t, rows, used) => [`| ${t.field} | ${t.type} | ${t.desc} |`, '|---|---|---|',
  ...rows.map(([name, schema, required, desc]) => `| ${name} | ${typeOf(t, schema, used).replace(/\|/g, '\\|')}${required && used.sent ? ` · ${unbroken(t.req)}` : ''} | ${cell(desc)} |`), '']
/** The fields of an object; its own text first. */
function fields(t, schema, used) {
  const props = Object.entries(schema?.properties ?? {})
  if (!props.length) return schema?.description ? [text(schema.description), ''] : []
  const required = new Set(schema.required ?? [])
  return [...(schema.description ? [text(schema.description), ''] : []), ...table(t, props.map(([k, v]) => [`\`${k}\``, v, required.has(k), v.description ?? deref(v)?.description]), used)]
}
/** A media type's example, wherever the specification has it. */
const exampleOf = (media) => media?.example ?? Object.values(media?.examples ?? {}).map(deref)[0]?.value ?? deref(media?.schema)?.example ?? deref(media?.schema)?.examples?.[0]
/** The request as a command: the parameters by their examples, the key from the environment, the body as the specification has it. */
function curl(op) {
  const value = (p) => p?.example ?? p?.schema?.example
  const path = op.path.replace(/\{(\w+)\}/g, (_, k) => encodeURIComponent(String(value(op.parameters.find((p) => p.in === 'path' && p.name === k)) ?? k.toUpperCase())))
  const query = op.parameters.filter((p) => p.in === 'query' && value(p) !== undefined).map((p) => `${p.name}=${encodeURIComponent(String(value(p)))}`).join('&')
  const url = `https://www.cloud.me${base}${path}${query && `?${query}`}`
  const body = exampleOf(deref(op.requestBody)?.content?.['application/json'])
  const streams = Object.values(op.responses ?? {}).some((r) => deref(r)?.content?.['text/event-stream'])
  // -N shows a stream as it comes; a body makes the request a POST by itself.
  const method = streams ? ' -N' : op.method === 'GET' || (op.method === 'POST' && body !== undefined) ? '' : ` -X ${op.method}`
  const lines = [`curl${method} ${query ? `'${url}'` : url}`, '-H "Authorization: Bearer $CMT_API_KEY"']
  if (body !== undefined) lines.push("-H 'Content-Type: application/json'", `-d '${JSON.stringify(body, null, 2).replace(/'/g, "'\\''")}'`)
  return lines.join(' \\\n  ')
}

function operation(t, lang, id, used) {
  const op = ops.get(id)
  const out = [`## ${words.titles[id][lang]} {#${id}}`, '', `\`${op.method} ${base}${op.path}\` · ${t.scope}${wide(lang) ? '：' : ': '}${t.scopes[op.scope]}`, '']
  if (op.summary && op.summary !== words.titles[id].en) out.push(text(op.summary), '')
  // What it looks like first: the command, and the answer where the specification has one.
  out.push('```sh', curl(op), '```', '')
  const [code, good] = Object.entries(op.responses ?? {}).find(([c]) => /^2/.test(c)) ?? []
  // An answer may come in more than one type (an export): the example is that of the type that has one.
  const answers = Object.entries(deref(good)?.content ?? {})
  const example = answers.map(([, media]) => exampleOf(media)).find((e) => e !== undefined)
  if (example !== undefined) out.push(`\`\`\`${typeof example === 'string' ? 'text' : 'json'}`, typeof example === 'string' ? example.trimEnd() : JSON.stringify(example, null, 2), '```', '')
  if (op.description) out.push(text(op.description), '')
  if (op.parameters.length) {
    out.push(`**${t.params}**`, '', ...sending(used, true, () => table(t, op.parameters.map((p) => [`\`${p.name}\` (${t.where[p.in]})`, p.schema, p.required, p.description ?? p.schema?.description]), used)))
  }
  const body = deref(op.requestBody)?.content?.['application/json']?.schema
  if (body) out.push(`**${t.body}**`, '', ...sending(used, true, () => fields(t, deref(body), used)))
  const types = answers.map(([type]) => type)
  out.push(`**${t.answer}** \`${code}\`${types.some((type) => type !== 'application/json') ? types.map((type) => ` \`${type}\``).join('') : ''}`, '')
  if (!answers.length) out.push(t.nothing, '')
  for (const [type, media] of answers) if (type === 'application/json') out.push(...sending(used, false, () => fields(t, deref(media.schema), used)))
  return out
}

/** The objects named on a page, each once, with those they name, in the order of their names. */
function objects(t, used) {
  const tables = new Map()
  // The ones a request has first: what they name is a request's too.
  for (const from of [used.asked, used.names]) {
    for (let next; (next = [...from].find((n) => !tables.has(n)));) tables.set(next, sending(used, from === used.asked, () => fields(t, spec.components.schemas[next], used)))
  }
  if (!tables.size) return []
  return [`## ${t.objects} {#objects}`, '', ...[...tables].sort(([a], [b]) => (a < b ? -1 : 1)).flatMap(([n, rows]) => [`### ${n} {#${anchor(n)}}`, '', ...rows])]
}

/** The pages' tables have rules of their own (.vitepress/theme/custom.css). */
const HEAD = ['---', 'pageClass: cmt-reference', '---', '']

const files = new Map()
for (const [lang, t] of Object.entries(L)) {
  const index = [...HEAD, `# ${t.title}`, '', [t.intro, t.english].filter(Boolean).join(wide(lang) ? '' : ' '), '', `${t.whole}${wide(lang) ? '：' : ': '}[openapi.yaml](${SPEC_URL}) (OpenAPI ${spec.openapi})`, '']
  for (const g of words.groups) {
    index.push(`## ${g.title[lang]} {#${g.id}}`, '', g.lead[lang], '', `| ${t.op} | ${t.request} |`, '|---|---|',
      ...g.operations.map((id) => `| [${words.titles[id][lang]}](./${g.id}#${id}) | \`${ops.get(id).method} ${base}${ops.get(id).path}\` |`), '')
    const used = naming()
    const page = [...HEAD, `# ${g.title[lang]}`, '', g.lead[lang], '', `[${t.all}](./reference)${t.english ? ` · ${t.english}` : ''}`, '', ...g.operations.flatMap((id) => operation(t, lang, id, used))]
    files.set(`${t.dir}api/${g.id}.md`, [...page, ...objects(t, used)].join('\n'))
  }
  index.push(`## ${t.errors} {#errors}`, '', t.errorsText, '', ...fields(t, spec.components.schemas.Error, naming()))
  files.set(`${t.dir}api/reference.md`, index.join('\n'))
}

const leaks = OPEN['api-check'] ? [] : [...files].flatMap(([name, content]) => mentions(content).map((line) => `${name}: ${line.slice(0, 160)}`))
if (leaks.length) {
  console.error(`the API check is not open to everybody (.vitepress/switches.mts), but the reference speaks of it; add it to scripts/api-check-spec.mjs:\n  ${leaks.join('\n  ')}`)
  process.exit(1)
}

const stale = []
for (const [name, content] of files) {
  const file = new URL(name, root)
  if (!check) writeFileSync(file, content)
  else if (!existsSync(file) || readFileSync(file, 'utf8') !== content) stale.push(name)
}
if (stale.length) {
  console.error(`out of date: ${stale.join(', ')} (run pnpm run gen)`)
  process.exit(1)
}
// An operation that answers with something has an example of it (one with no content has none).
const bare = [...ops].filter(([, op]) => !Object.entries(op.responses ?? {}).some(([c, r]) => /^2/.test(c) && (!deref(r)?.content || Object.values(deref(r).content).some((m) => exampleOf(m) !== undefined)))).map(([id]) => id)
if (bare.length) {
  console.error(`api/openapi.yaml: no example of the answer: ${bare.join(', ')}`)
  process.exit(1)
}
console.log(`gen-api: ${check ? 'ok' : 'written'}: ${ops.size} operations on ${words.groups.length} pages in ${Object.keys(L).length} languages`)
