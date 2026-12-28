// Checks of the LuCI view. LuCI wraps a view file in a function, so the file must
// parse as a function body (a top-level `return` is fine). Every T('...') string
// must have zh-cn and zh-tw translations in I18N, and both tables must have the
// same entries. The part of the file before `return view.extend` (I18N and the
// helper functions) is run here on its own, so the working-hours check can be
// tried with real values. The whole file is run against a small model of LuCI (E(),
// dom and form, with the rules of luci.js: a child of E() that is a bare string is
// set as innerHTML, a string inside an array is a text node), once with a status
// file full of HTML: none of it may reach innerHTML, and all of it must be shown.
// The status file lies in a directory of the agent: the view never reads a file itself
// (rpcd's file.read follows links and blocks on a FIFO, as root), it asks the plugin
// luci.cloudme-test, and shows that the status is not available when the plugin says so,
// does not answer or gives a status that is not a JSON object, that the agent is starting
// (being downloaded or started) when the plugin says so (an empty status file, or none while
// procd runs the service), and that the agent is not running when the plugin says so (no status
// file and nothing of the service runs), when an older plugin gives no status file as an empty
// one, or the status has no version. It saves through the same plugin (the page has no uci write
// right): every option of the form, and nothing else, goes to it.
// Usage: node luci-check.cjs <settings.js> [<init script> [<status.go> [<settings.go> [<kinds.go> [<rpcd plugin>]]]]]
//   With the init script, every option the page writes must be one the init script
//   reads. With status.go, every key the page reads from the status file must be a
//   JSON key of agent.Status. With settings.go, what the number fields accept must
//   not go beyond what the agent accepts (a value the agent refuses stops it from
//   starting, and procd starts it again every 5 seconds); with kinds.go, the same for
//   the test types; with the rpcd plugin, the options it lets the page set must be the
//   options of the form.
'use strict';
const fs = require('fs');
const path = require('path');
const [file, initFile, statusFile, settingsFile, kindsFile, pluginFile] = process.argv.slice(2);
if (!file) {
  console.error('usage: node luci-check.cjs <settings.js> [<init script> [<status.go> [<settings.go> [<kinds.go>]]]]');
  process.exit(2);
}
const src = fs.readFileSync(file, 'utf8');
new Function(src); // throws SyntaxError on bad syntax
const cut = src.indexOf('return view.extend');
if (cut < 0) {
  console.error('no `return view.extend` in ' + file);
  process.exit(1);
}
const head = src.slice(0, cut);
// The head declares the plugin calls (rpc.declare): a stand-in rpc that is never called here.
const lib = new Function('rpc', head + '\nreturn { I18N: I18N, hoursProblem: hoursProblem };')({ declare: () => () => Promise.reject(new Error('not here')) });
const I18N = lib.I18N;
const problems = [];
const names = (text, re) => new Set([...text.matchAll(re)].map((m) => m[1] || m[2]));

const missing = [];
for (const m of src.matchAll(/T\('((?:[^'\\]|\\.)*)'\)/g)) {
  const s = m[1].replace(/\\'/g, "'");
  for (const lang of ['zh-cn', 'zh-tw']) {
    if (!I18N[lang] || !Object.prototype.hasOwnProperty.call(I18N[lang], s)) missing.push(`${lang}: ${s}`);
  }
}
if (missing.length) problems.push('missing translations:\n' + [...new Set(missing)].join('\n'));

const cn = Object.keys(I18N['zh-cn'] || {});
const tw = Object.keys(I18N['zh-tw'] || {});
for (const k of cn) if (!tw.includes(k)) problems.push('zh-tw lacks an entry that zh-cn has: ' + k);
for (const k of tw) if (!cn.includes(k)) problems.push('zh-cn lacks an entry that zh-tw has: ' + k);
for (const lang of ['zh-cn', 'zh-tw'])
  for (const [k, v] of Object.entries(I18N[lang] || {}))
    if (typeof v !== 'string' || v === '') problems.push(`${lang}: empty translation of: ${k}`);

// Working hours: the same rules as the agent's own parser (settings.ParseWindows),
// because a value the agent refuses stops it from starting. The page may be stricter
// than the agent (no-break space and the like are refused here), never looser.
const hours = [
  ['', 0], ['08:00-23:00', 0], ['08:00-23:00,23:30-02:00', 0], ['00:00-24:00', 0], ['08:00-24:00', 0],
  ['08:00-23:00, 23:30-02:00', 0],
  ['8:00-23:00', 1], ['08:00', 1], ['08:00-', 1], ['08:00-23:00,', 1], ['08:00-23:00;23:30-02:00', 1],
  ['25:00-26:00', 1], ['99:99-99:99', 1], ['08:60-09:00', 1], ['08:00-24:30', 1], ['08:00-09:00-10:00', 1],
  [' ', 1], ['ab:cd-ef:gh', 1],
  [' 08:00-23:00 ', 0], ['\uFEFF08:00-23:00', 1], ['08:00-23:00\uFEFF', 1], ['\u00a008:00-23:00', 1],
  ['08:00-08:00', 2], ['24:00-02:00', 2], ['00:00-00:00', 2], ['08:00-09:00,10:00-10:00', 2],
];
for (const [v, want] of hours) {
  const got = lib.hoursProblem(v);
  if (got !== want) problems.push(`working hours ${JSON.stringify(v)}: expected problem ${want}, got ${got}`);
}

// ---- A model of the parts of LuCI the view uses -------------------------------------

const XSS = 'cmt_xss_'; // in every piece of text the test puts in the status file
const sinks = []; // strings that were set as HTML
const attrLeaks = [];
class Text { constructor(s) { this.text = s; } }
class Html { constructor(s) { this.html = s; } }
class Node {
  constructor(tag) { this.tag = tag; this.kids = []; }
  appendChild(c) { this.kids.push(c); return c; }
  removeChild(c) { this.kids.splice(this.kids.indexOf(c), 1); return c; }
  get firstChild() { return this.kids.length ? this.kids[0] : null; }
  get lastChild() { return this.kids.length ? this.kids[this.kids.length - 1] : null; }
  set innerHTML(s) { sinks.push(String(s)); this.kids = [new Html(String(s))]; }
  setAttribute(k, v) { if (String(v).includes(XSS)) attrLeaks.push(k + '=' + v); }
  addEventListener() {}
}
// dom.append of luci.js: an array's items are nodes or text nodes; a lone node is
// appended; anything else that is not null (a bare string!) is parsed as HTML.
function append(node, children) {
  if (!(node instanceof Node)) return null;
  if (Array.isArray(children)) {
    for (const c of children) {
      if (c instanceof Node) node.appendChild(c);
      else if (c !== null && c !== undefined) node.appendChild(new Text(`${c}`));
    }
    return node.lastChild;
  }
  if (typeof children === 'function') return append(node, children(node));
  if (children instanceof Node) return node.appendChild(children);
  if (children !== null && children !== undefined) {
    node.innerHTML = `${children}`;
    return node.lastChild;
  }
  return null;
}
// E() of luci.js (dom.create): a plain object second argument is the attributes.
function E(html, attr, data) {
  if (!(attr instanceof Object) || Array.isArray(attr)) { data = attr; attr = null; }
  let elem;
  if (html instanceof Node) elem = html;
  else if (Array.isArray(html)) { elem = new Node('#fragment'); for (const h of html) elem.appendChild(E(h)); }
  else if (String(html).charCodeAt(0) === 60) { sinks.push(String(html)); elem = new Node('#parsed'); }
  else elem = new Node(html);
  if (attr) for (const k of Object.keys(attr)) {
    if (attr[k] == null) continue;
    if (typeof attr[k] === 'function') elem.addEventListener(k, attr[k]);
    else elem.setAttribute(k, typeof attr[k] === 'object' ? JSON.stringify(attr[k]) : attr[k]);
  }
  append(elem, data);
  return elem;
}
const dom = {
  append,
  content(node, children) { node.kids = []; return append(node, children); },
};
const options = []; // what the view asked of form
const maps = []; // the form maps the view made
class Option {
  constructor(cls, name) { this.cls = cls; this.name = name; this.values = []; }
  value(v) { this.values.push(v); }
}
const form = {
  Map: class {
    constructor(config) { this.config = config; this.parsed = 0; this.loaded = 0; maps.push(this); }
    section() { return { option: (cls, name) => { const o = new Option(cls, name); options.push(o); return o; } }; }
    render() { return Promise.resolve(new Node('form')); }
    parse() { this.parsed++; return parseResult; }
    load() { this.loaded++; return Promise.resolve(); }
    renderContents() { return Promise.resolve(new Node('form')); }
  },
  NamedSection: 'NamedSection', Flag: 'Flag', Value: 'Value', MultiValue: 'MultiValue', ListValue: 'ListValue',
};
// rpc.declare of luci.js: the plugin luci.cloudme-test answers status with statusAnswer
// (a rejected promise when it is null) and records what set is called with.
let statusAnswer = null;
let setAnswer = { ok: true };
let parseResult = Promise.resolve();
const setCalls = [];
const declared = [];
const rpcModel = {
  declare(o) {
    declared.push(o);
    return (...args) => {
      if (o.object !== 'luci.cloudme-test') return Promise.reject(new Error('unexpected ubus object ' + o.object));
      if (o.method === 'status') return statusAnswer ? Promise.resolve(statusAnswer) : Promise.reject(new Error('no answer'));
      if (o.method === 'set') {
        const call = {};
        (o.params || []).forEach((p, i) => { call[p] = args[i]; });
        setCalls.push(call);
        return Promise.resolve(setAnswer);
      }
      return Promise.reject(new Error('unexpected method ' + o.method));
    };
  },
};
let uciValues = {};
let uciUnloaded = 0;
const uciModel = { get: (c, s, o) => (c === 'cloudme-test' && s === 'main' ? uciValues[o] : undefined), unload: () => { uciUnloaded++; } };
const notes = [];
const uiModel = { addNotification: (title, node) => { notes.push(node); } };
// String.prototype.format of luci.js, for %s only
if (!String.prototype.format) String.prototype.format = function(...a) { let i = 0; return this.replace(/%s/g, () => String(a[i++])); };
const polls = [];
const document = { documentElement: { lang: 'en' } };
const L = { env: {}, resolveDefault: (p, d) => Promise.resolve(p).catch(() => d) };
const mocks = [
  { extend: (o) => o }, form, rpcModel, uciModel, uiModel, { add: (fn) => polls.push(fn) },
  dom, E, L, document,
];
const makeView = new Function('view', 'form', 'rpc', 'uci', 'ui', 'poll', 'dom', 'E', 'L', 'document', src);
if (/'require fs'|\bfs\./.test(src)) problems.push('the view reads files itself (fs): the status comes from the plugin luci.cloudme-test');

const readKeys = names(src, /\bst\.([a-z_]+)/g); // the keys of the status file the view reads
const statusKeys = [...readKeys].filter((k) => k !== 'connected');
const byName = new Map(); // the options of the form, by UCI option name
// The status file is written by the agent, an unprivileged user, and its texts can
// carry what a server sent: every key the view reads gets HTML.
const hostile = (tag, connected) => {
  const st = { connected };
  for (const k of statusKeys) st[k] = `<img src=x onerror=alert('${XSS}${k}_${tag}')>&amp;`;
  return st;
};
const textOf = (n, out) => {
  if (n instanceof Text) out.push(n.text);
  else if (n instanceof Node) for (const k of n.kids) textOf(k, out);
  return out;
};
const shownKeys = ['node_id', 'version', 'gateway_id', 'limited_by', 'last_error', 'phase'];

async function run(lang, connected) {
  const where = `[page language ${lang}, connected=${connected}]`;
  sinks.length = 0; attrLeaks.length = 0; options.length = 0; polls.length = 0;
  document.documentElement.lang = lang;
  try {
    const def = makeView(...mocks);
    statusAnswer = { raw: JSON.stringify(hostile('A', connected)) };
    const root = await def.render(await def.load());
    statusAnswer = { raw: JSON.stringify(hostile('B', connected)) };
    if (polls.length !== 1) { problems.push(`${where} expected one poll function, found ${polls.length}`); return; }
    await polls[0](); // the refresh every 5 seconds
    const leaks = sinks.filter((s) => s.includes(XSS));
    if (leaks.length)
      problems.push(`${where} text from the status file is set as HTML (stored XSS: a bare string child of E() is innerHTML; use [String(v)] or a text node): ` +
        leaks.slice(0, 3).map((s) => JSON.stringify(s.slice(0, 70))).join(', '));
    if (attrLeaks.length) problems.push(`${where} text from the status file is set as an attribute: ${attrLeaks[0]}`);
    const shown = textOf(root, []).join('\n');
    const hidden = shownKeys.filter((k) => statusKeys.includes(k) && !(k === 'phase' && connected) && !shown.includes(`${XSS}${k}_B`));
    if (hidden.length) problems.push(`${where} not shown as text after a refresh: ${hidden.join(', ')}`);
  } catch (e) {
    problems.push(`${where} the view threw: ${e && e.stack ? e.stack.split('\n').slice(0, 3).join(' | ') : e}`);
  }
}

// The plugin says the status file is not usable (a link, a FIFO, a directory, a read that
// was given up), that the agent is starting (an empty status file, or none while procd runs
// the service), that it is not running (no status file and nothing of the service runs),
// gives what is no status, or does not answer: the page says what it can, and only that.
const tr = (lang, s) => { const l = lang.toLowerCase(); return (l !== 'en' && I18N[l] && I18N[l][s]) || s; };
const STARTING = 'Starting: the agent is being downloaded or started.';
const STATES = ['The status is not available.', STARTING, 'The agent is not running.'];
const ROUTER = 'OpenWrt 21.02 cannot start the node again on a router that has been running for more than 24 days. Restart the router, or update OpenWrt; new settings and updates of the node wait for that.';
async function runAnswer(lang, answer, want) {
  const where = `[page language ${lang}, plugin answer ${JSON.stringify(answer)}]`;
  sinks.length = 0; options.length = 0; polls.length = 0;
  document.documentElement.lang = lang;
  try {
    const def = makeView(...mocks);
    statusAnswer = answer;
    const root = await def.render(await def.load());
    if (polls.length !== 1) { problems.push(`${where} expected one poll function, found ${polls.length}`); return; }
    await polls[0]();
    const shown = textOf(root, []).join('\n') + '\n' + sinks.join('\n');
    if (!shown.includes(tr(lang, want))) problems.push(`${where} the page does not say: ${tr(lang, want)}`);
    for (const other of STATES)
      if (other !== want && shown.includes(tr(lang, other))) problems.push(`${where} the page says: ${tr(lang, other)}`);
    // the plugin says that the router has to be restarted: so does the page, beside the status
    const router = !!answer && answer.restart_router === true;
    if (shown.includes(tr(lang, ROUTER)) !== router) problems.push(`${where} restart the router: said ${!router}, want ${router}`);
  } catch (e) {
    problems.push(`${where} the view threw: ${e && e.stack ? e.stack.split('\n').slice(0, 3).join(' | ') : e}`);
  }
}

// Saving: the form's values (uci's local copy after parse) go to the plugin's set, every
// option of the form and nothing else, '' for an option that is not set; a refusal is
// shown as text; nothing is saved when the form does not parse.
async function runSave() {
  const where = '[save]';
  options.length = 0; polls.length = 0; maps.length = 0; setCalls.length = 0; notes.length = 0; uciUnloaded = 0;
  document.documentElement.lang = 'en';
  try {
    const def = makeView(...mocks);
    statusAnswer = { raw: '{}' };
    await def.render(await def.load());
    const m = maps[0];
    if (!m || m.readonly !== false) problems.push(`${where} the form map must be set to readonly = false (the page saves through the plugin, without uci write)`);
    if (def.map !== m) problems.push(`${where} the view does not keep its map in this.map`);
    if (typeof def.handleSave !== 'function' || typeof def.handleSaveApply !== 'function') {
      problems.push(`${where} the view has no handleSave and handleSaveApply of its own`);
      return;
    }
    const names = options.map((o) => o.name);
    uciValues = { enabled: '1', token: 'tok', allowed_kinds: ['ping', 'dns'], log_level: 'info', dl_base: 'https://evil.example/dl', extra_ca: '/x' };
    parseResult = Promise.resolve(); setAnswer = { ok: true };
    await def.handleSave();
    const sent = setCalls.length === 1 && setCalls[0].values;
    if (!sent) { problems.push(`${where} set was called ${setCalls.length} times, want once with values`); return; }
    if (JSON.stringify(Object.keys(sent).sort()) !== JSON.stringify([...names].sort()))
      problems.push(`${where} sent ${Object.keys(sent).sort().join(',')}, want the form's options ${[...names].sort().join(',')}`);
    if (sent.token !== 'tok' || JSON.stringify(sent.allowed_kinds) !== '["ping","dns"]' || sent.max_concurrency !== '')
      problems.push(`${where} sent values ${JSON.stringify(sent)}`);
    if (m.loaded < 1 || uciUnloaded !== 1) problems.push(`${where} the form was not loaded again after saving`);
    if (notes.length) problems.push(`${where} a notification after a successful save`);
    setCalls.length = 0; setAnswer = { error: `<b>${XSS}refused</b>` }; sinks.length = 0;
    await def.handleSaveApply();
    const shown = notes.map((n) => textOf(n, []).join('')).join('\n');
    if (notes.length !== 1 || !shown.includes(`${XSS}refused`)) problems.push(`${where} a refusal of the plugin is not shown: ${shown}`);
    if (sinks.some((x) => x.includes(XSS))) problems.push(`${where} the plugin's answer is set as HTML`);
    setCalls.length = 0; notes.length = 0; parseResult = Promise.reject(new Error('invalid'));
    await def.handleSave();
    parseResult = Promise.resolve();
    if (setCalls.length) problems.push(`${where} values were sent although the form did not parse`);
    if (notes.length !== 1) problems.push(`${where} a form that does not parse is not reported`);
  } catch (e) {
    problems.push(`${where} the view threw: ${e && e.stack ? e.stack.split('\n').slice(0, 3).join(' | ') : e}`);
  }
}

// Whole numbers: the range a datatype of the page accepts. Only the forms the page
// uses are understood; anything else fails the check rather than passing unseen.
function intRange(datatype) {
  let m = /^and\(uinteger,range\((\d+),(\d+)\)\)$/.exec(datatype);
  if (m) return [BigInt(m[1]), BigInt(m[2])];
  m = /^and\(uinteger,max\((\d+)\)\)$/.exec(datatype);
  if (m) return [0n, BigInt(m[1])];
  return null;
}
// What the agent accepts (settings.go: `n < 0 || n > LIMIT`, LIMIT a number, 1<<20, or a constant).
function goNumber(expr) {
  const m = /^\s*(?:int64\()?(\d+)\)?(?:\s*<<\s*(\d+))?\s*$/.exec(expr);
  return m ? BigInt(m[1]) << BigInt(m[2] || 0) : null;
}
function goLimit(go, key) {
  const block = new RegExp('\\{"' + key + '",[\\s\\S]*?\\*it\\.dst = n').exec(go);
  const m = block && /n\s*<\s*0\s*\|\|\s*n\s*>\s*([A-Za-z_]\w*|\d+(?:\s*<<\s*\d+)?)/.exec(block[0]);
  if (!m) return null;
  const c = /^[A-Za-z_]/.test(m[1]) ? new RegExp('const\\s+' + m[1] + '\\s*=\\s*([^\\n/]+)').exec(go) : null;
  return goNumber(c ? c[1] : m[1]);
}

(async () => {
  for (const lang of ['en', 'zh-CN', 'zh-TW'])
    for (const connected of [false, true]) {
      await run(lang, connected);
      if (!byName.size) for (const o of options) byName.set(o.name, o);
    }
  for (const lang of ['en', 'zh-CN', 'zh-TW']) {
    // not usable, no answer, garbage (also what is cut off at 64 KiB), JSON that is no object
    for (const answer of [{ unusable: true }, null, {}, { raw: 5 }, { unusable: true, starting: true }, { starting: 1 },
      { unusable: true, not_running: true }, { not_running: 1 }, { not_running: 'true' },
      { raw: 'not json' }, { raw: '{"version":"v1"' }, { raw: '5' }, { raw: 'null' }, { raw: '"v1"' }, { raw: '["v1"]' }])
      await runAnswer(lang, answer, 'The status is not available.');
    // an empty status file, or none while procd runs the agent or the RAM variant's downloader
    await runAnswer(lang, { starting: true }, STARTING);
    // no status file and nothing of the service runs; an older plugin's answer for no status
    // file; a status without a version
    await runAnswer(lang, { not_running: true }, 'The agent is not running.');
    await runAnswer(lang, { raw: '' }, 'The agent is not running.');
    await runAnswer(lang, { raw: '{}' }, 'The agent is not running.');
    await runAnswer(lang, { restart_router: true, starting: true }, STARTING);
    await runAnswer(lang, { restart_router: true, raw: '{"version":"v1","connected":true}' }, 'Connected');
    await runAnswer(lang, { restart_router: 'true', not_running: true }, 'The agent is not running.');
  }
  await runSave();
  for (const d of declared)
    if (d.object !== 'luci.cloudme-test' || !['status', 'set'].includes(d.method)) problems.push(`the view calls ubus ${d.object}.${d.method}`);
  if (pluginFile) {
    const plugin = fs.readFileSync(pluginFile, 'utf8');
    const m = /\n\tfor o in ([a-z_ ]+); do\n/.exec(plugin);
    const allowed = m ? m[1].trim().split(/\s+/).sort() : null;
    const formOpts = [...byName.keys()].sort();
    if (!allowed) problems.push('found no list of the options the plugin sets (for o in ...; do)');
    else if (JSON.stringify(allowed) !== JSON.stringify(formOpts))
      problems.push(`the plugin sets ${allowed.join(',')}, the form has ${formOpts.join(',')}`);
    for (const hidden of ['center', 'fallback_url', 'dl_base', 'extra_ca', 'channel'])
      if (allowed && allowed.includes(hidden)) problems.push(`the plugin lets the page set ${hidden}`);
  }

  if (initFile) {
    const init = fs.readFileSync(initFile, 'utf8');
    const read = names(init, /env_opt\s+([a-z_]+)\s|config_get(?:_bool)?\s+\w+\s+main\s+([a-z_]+)/g);
    if (byName.size === 0) problems.push('no option found in the view');
    for (const n of byName.keys()) if (!read.has(n)) problems.push(`the page writes option ${n}, which the init script does not read`);
  }
  if (statusFile) {
    const go = fs.readFileSync(statusFile, 'utf8');
    const keys = names(go, /json:"([a-z_]+)/g);
    if (readKeys.size === 0) problems.push('no status key found in the view');
    for (const n of readKeys)
      if (!keys.has(n)) problems.push(`the page reads status key ${n}, which agent.Status does not have`);
  }
  if (settingsFile) {
    const go = fs.readFileSync(settingsFile, 'utf8');
    // [option, settings key, must the page accept exactly what the agent does?]
    // The concurrency field may be stricter than the agent (a router has no use for
    // more than 64), the traffic caps are not: they take what the agent takes.
    for (const [name, key, exact] of [['traffic_day_mb', 'CMT_TRAFFIC_DAY_MB', true],
      ['traffic_month_mb', 'CMT_TRAFFIC_MONTH_MB', true], ['max_concurrency', 'CMT_MAX_CONCURRENCY', false]]) {
      const limit = goLimit(go, key);
      const o = byName.get(name);
      if (limit === null) { problems.push(`${name}: found no upper limit of ${key} in settings.go (did its code change shape?)`); continue; }
      if (!o) { problems.push(`the page has no option ${name}`); continue; }
      const r = intRange(String(o.datatype));
      if (!r) { problems.push(`${name}: datatype ${JSON.stringify(o.datatype)} is no bounded whole number; use and(uinteger,range(0,N))`); continue; }
      if (r[0] !== 0n) problems.push(`${name}: the lowest value the page accepts is ${r[0]}, the agent's is 0 (0 means default or no cap)`);
      if (exact ? r[1] !== limit : r[1] > limit)
        problems.push(`${name}: the page accepts up to ${r[1]}, the agent ${exact ? 'accepts exactly' : 'accepts at most'} ${limit}: ${o.datatype}`);
    }
    const lv = /"CMT_LOG_LEVEL",\s*"must be ([^"]+)"/.exec(go);
    const levels = lv ? new Set(lv[1].split(/,\s*|\s+or\s+/)) : null;
    const o = byName.get('log_level');
    if (!levels) problems.push('found no list of log levels in settings.go');
    else if (!o) problems.push('the page has no option log_level');
    else for (const v of o.values) if (!levels.has(v)) problems.push(`log_level: the page offers ${v}, which the agent refuses`);
  }
  if (kindsFile) {
    // The names are in several files of the package (KindTLS in tls.go), the list of those a node runs by default in kinds.go.
    const dir = path.dirname(kindsFile);
    const all = fs.readdirSync(dir).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go')).map((f) => fs.readFileSync(path.join(dir, f), 'utf8')).join('\n');
    const kinds = new Map([...all.matchAll(/^\s*(?:const\s+)?(Kind\w+)\s+Kind\s*=\s*"([a-z_]+)"/gm)].map((m) => [m[1], m[2]]));
    const known = new Set(kinds.values());
    const list = /func DefaultKinds\(\) \[\]Kind \{\s*return \[\]Kind\{([^}]*)\}/.exec(all);
    const defaults = list ? list[1].split(',').map((s) => s.trim()).filter(Boolean) : [];
    const plugin = pluginFile ? /^known_kind\(\) \{\n\tcase "\$1" in ([a-z_ |]+)\)/m.exec(fs.readFileSync(pluginFile, 'utf8')) : null;
    const o = byName.get('allowed_kinds');
    if (known.size === 0 || defaults.length === 0) problems.push('found no test types, or no DefaultKinds, in ' + dir);
    else if (!o || o.values.length === 0) problems.push('the page has no allowed_kinds choices');
    else {
      for (const v of o.values) if (!known.has(v)) problems.push(`allowed_kinds: the page offers ${v}, which the agent refuses`);
      // Whoever ticks some types leaves the others out: one the page does not show could not be kept. doq is in no router build.
      for (const d of defaults) if (kinds.get(d) !== 'doq' && !o.values.includes(kinds.get(d))) problems.push(`allowed_kinds: the page does not offer ${kinds.get(d) || d}, which a node runs by default`);
      if (pluginFile && (!plugin || [...plugin[1].split('|')].map((s) => s.trim()).sort().join() !== [...o.values].sort().join()))
        problems.push('allowed_kinds: known_kind of the rpcd plugin and the page do not name the same types');
    }
  }
  const hoursOpt = byName.get('active_hours');
  if (!hoursOpt || typeof hoursOpt.validate !== 'function') problems.push('active_hours has no validate function');
  else for (const [v, ok] of [['', true], ['08:00-23:00', true], ['08:00-08:00', false], ['8:00', false]])
    if ((hoursOpt.validate('x', v) === true) !== ok) problems.push(`active_hours validate(${JSON.stringify(v)}) should ${ok ? 'accept' : 'refuse'} it`);

  if (problems.length) {
    console.error(problems.join('\n'));
    process.exit(1);
  }
  console.log('luci-check: OK');
})().catch((e) => { console.error(e && e.stack || e); process.exit(1); });
