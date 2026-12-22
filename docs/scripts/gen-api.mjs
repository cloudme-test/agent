// Generates api/reference.md (English, the root language) and zh-cn/api/reference.md (Simplified Chinese headings;
// zhtw.ts makes zh-tw/api/reference.md from it) from api/openapi.yaml,
// a copy of the private repository's server/api/openapi.yaml (the public mirror has no server/ and uses its copy).
//   gen:     first copies server/api/openapi.yaml over api/openapi.yaml when that file exists, then generates;
//   --check: exits 1 when a generated file is out of date, or when server/api/openapi.yaml exists and differs
//            from the copy (run `pnpm run gen` and commit the refreshed copy).
import { copyFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { parse } from 'yaml'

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
const spec = parse(readFileSync(specFile, 'utf8'))
const L = {
  zh: { file: 'zh-cn/api/reference.md', title: '接口参考', intro: '本页由 OpenAPI 规范自动生成，请勿手工修改。规范文件：', params: '参数', name: '名称', where: '位置', req: '必填', desc: '说明', body: '请求体', resp: '响应', yes: '是', no: '否' },
  en: { file: 'api/reference.md', title: 'API reference', intro: 'Generated from the OpenAPI specification; do not edit. Specification:', params: 'Parameters', name: 'Name', where: 'In', req: 'Required', desc: 'Description', body: 'Request body', resp: 'Responses', yes: 'yes', no: 'no' },
  ja: { file: 'ja/api/reference.md', title: 'APIリファレンス', intro: 'OpenAPI仕様から生成されています。編集しないでください。仕様：', params: 'パラメーター', name: '名前', where: '位置', req: '必須', desc: '説明', body: 'リクエストボディ', resp: 'レスポンス', yes: 'はい', no: 'いいえ' },
  ko: { file: 'ko/api/reference.md', title: 'API 참조', intro: 'OpenAPI 명세를 바탕으로 생성되었습니다. 수정하지 마세요. 명세:', params: '매개변수', name: '이름', where: '위치', req: '필수', desc: '설명', body: '요청 본문', resp: '응답', yes: '예', no: '아니요' },
  es: { file: 'es/api/reference.md', title: 'Referencia de la API', intro: 'Esta página se generó a partir de la especificación de OpenAPI. No la edites. Especificación:', params: 'Parámetros', name: 'Nombre', where: 'Ubicación', req: 'Obligatorio', desc: 'Descripción', body: 'Cuerpo de la solicitud', resp: 'Respuestas', yes: 'sí', no: 'no' },
  ru: { file: 'ru/api/reference.md', title: 'Справочник API', intro: 'Сгенерировано по спецификации OpenAPI. Не редактируйте. Спецификация:', params: 'Параметры', name: 'Имя', where: 'Расположение', req: 'Обязательно', desc: 'Описание', body: 'Тело запроса', resp: 'Ответы', yes: 'да', no: 'нет' },
  'pt-BR': { file: 'pt-br/api/reference.md', title: 'Referência da API', intro: 'Gerada a partir da especificação OpenAPI. Não edite. Especificação:', params: 'Parâmetros', name: 'Nome', where: 'Local', req: 'Obrigatório', desc: 'Descrição', body: 'Corpo da requisição', resp: 'Respostas', yes: 'sim', no: 'não' },
}
const cell = (s) => String(s ?? '').replace(/\|/g, '\\|').replace(/\r?\n/g, ' ').replace(/</g, '&lt;').replace(/\{\{/g, '{ {')
// An operation's description is Markdown of its own (paragraphs, lists): its lines are kept, not joined like a cell's.
const block = (s) => String(s ?? '').replace(/\r\n/g, '\n').replace(/</g, '&lt;').replace(/\{\{/g, '{ {')
const ref = (o) => {
  if (!o || !o.$ref) return o
  return o.$ref.split('/').slice(1).reduce((v, k) => v?.[k], spec)
}
// Path prefix of the endpoints: the path of the first server URL, relative ("/api/v1") or absolute
// ("https://host/api/v1"), without a trailing slash. The host of an absolute URL is never printed.
const base = new URL(spec.servers?.[0]?.url ?? '', 'https://example.invalid').pathname.replace(/\/+$/, '')

function render(t) {
  const out = [`# ${t.title}`, '', `${t.intro} [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml)`, '',
    `OpenAPI ${cell(spec.openapi)} · ${cell(spec.info?.title)} ${cell(spec.info?.version)}`, '']
  for (const path of Object.keys(spec.paths ?? {}).sort()) {
    const item = spec.paths[path]
    for (const method of ['get', 'post', 'put', 'patch', 'delete']) {
      const op = item[method]
      if (!op) continue
      out.push(`## \`${method.toUpperCase()} ${base}${path}\``, '')
      if (op.summary) out.push(cell(op.summary), '')
      if (op.description) out.push(block(op.description), '')
      const params = [...(item.parameters ?? []), ...(op.parameters ?? [])].map(ref)
      if (params.length) {
        out.push(`**${t.params}**`, '', `| ${t.name} | ${t.where} | ${t.req} | ${t.desc} |`, '|---|---|---|---|')
        for (const p of params) out.push(`| \`${cell(p.name)}\` | ${cell(p.in)} | ${p.required ? t.yes : t.no} | ${cell(p.description)} |`)
        out.push('')
      }
      const body = ref(op.requestBody)?.content?.['application/json']?.schema
      if (body) out.push(`**${t.body}**：\`${cell(body.$ref ? body.$ref.split('/').pop() : body.type)}\``, '')
      const codes = Object.keys(op.responses ?? {}).sort()
      if (codes.length) {
        out.push(`**${t.resp}**`, '')
        for (const c of codes) out.push(`- \`${c}\` ${cell(ref(op.responses[c])?.description)}`)
        out.push('')
      }
    }
  }
  return out.join('\n')
}

let stale = []
for (const t of Object.values(L)) {
  const text = render(t)
  const file = new URL(t.file, root)
  if (check) {
    if (!existsSync(file) || readFileSync(file, 'utf8') !== text) stale.push(t.file)
  } else {
    writeFileSync(file, text)
  }
}
if (stale.length) {
  console.error(`out of date: ${stale.join(', ')} (run pnpm run gen)`)
  process.exit(1)
}
