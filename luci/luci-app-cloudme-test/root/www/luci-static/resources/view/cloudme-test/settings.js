'use strict';
'require view';
'require form';
'require rpc';
'require uci';
'require ui';
'require poll';
'require dom';

// Texts: English is written in the code, Simplified and Traditional Chinese are
// looked up here by the language of the page (not through LuCI's .po files).
var I18N = {
	'zh-cn': {
		'Cloud.me Test node': '云测试节点',
		'This router runs speed tests for Cloud.me Test. The limits below apply together with the limits set in the member center; the stricter one wins.':
			'本路由器为云测试执行测速任务。下面的限额与会员中心里设置的限额同时生效，以更严的为准。',
		'Status': '状态',
		'Settings': '设置',
		'Connected': '已连接',
		'Not connected': '未连接',
		'Node ID': '节点 ID',
		'Version': '版本',
		'Gateway': '网关',
		'Running tests': '正在执行的测试',
		'Traffic today / this month': '今日 / 本月流量',
		'Paused by limit': '因限额暂停',
		'Last error': '最近错误',
		'The agent is not running.': '节点程序未运行。',
		'Starting: the agent is being downloaded or started.': '启动中：正在下载或启动节点程序。',
		'The status is not available.': '状态无法读取。',
		'OpenWrt 21.02 cannot start the node again on a router that has been running for more than 24 days. Restart the router, or update OpenWrt; new settings and updates of the node wait for that.':
			'路由器连续运行超过 24 天后，OpenWrt 21.02 无法重新启动节点程序。请重启路由器或升级 OpenWrt；在那之前，新设置和节点更新不会生效。',
		'The settings could not be saved: %s': '设置未能保存：%s',
		'Enabled': '启用',
		'Install token': '安装令牌',
		'From the member center (Contribute a node). Used once.': '在会员中心「贡献节点」获取，只能使用一次。',
		'Max concurrent tests': '最大并发测试数',
		'0 = default (4)': '0 = 默认（4）',
		'Daily traffic cap (MiB)': '每日流量上限（MiB）',
		'Monthly traffic cap (MiB)': '每月流量上限（MiB）',
		'0 = no cap': '0 = 不限',
		'Allowed test types': '允许的测试类型',
		'None selected = all types': '不选 = 全部类型',
		'Working hours': '工作时段',
		'For example 08:00-23:00,23:30-02:00 in router time; empty = always': '例如 08:00-23:00,23:30-02:00（路由器时间），留空 = 全天',
		'Format: HH:MM-HH:MM, separated by commas': '格式：HH:MM-HH:MM，多个用逗号分隔',
		'Start and end must differ, and 24:00 can only end a window': '开始和结束时间不能相同，24:00 只能作为结束时间',
		'Log level': '日志级别',
		'Website speed (HTTP)': '网站测速（HTTP）',
		'Ping': 'PING',
		'TCPing': 'TCPing',
		'DNS': 'DNS',
		'Traceroute': '路由追踪',
		'MTR': 'MTR',
		'Continuous ping': '持续 PING',
		'Continuous TCPing': '持续 TCPing',
		'DNS pollution probe': '污染探测',
		'DNS over HTTPS (DoH)': '加密 DNS（DoH）',
		'DNS over TLS (DoT)': '加密 DNS（DoT）',
		'TLS check': 'TLS 检测'
	},
	'zh-tw': {
		'Cloud.me Test node': '雲測試節點',
		'This router runs speed tests for Cloud.me Test. The limits below apply together with the limits set in the member center; the stricter one wins.':
			'本路由器為雲測試執行測速任務。下面的限額與會員中心裡設定的限額同時生效，以較嚴格者為準。',
		'Status': '狀態',
		'Settings': '設定',
		'Connected': '已連線',
		'Not connected': '未連線',
		'Node ID': '節點 ID',
		'Version': '版本',
		'Gateway': '閘道',
		'Running tests': '正在執行的測試',
		'Traffic today / this month': '今日 / 本月流量',
		'Paused by limit': '因限額暫停',
		'Last error': '最近錯誤',
		'The agent is not running.': '節點程式未執行。',
		'Starting: the agent is being downloaded or started.': '啟動中：正在下載或啟動節點程式。',
		'The status is not available.': '狀態無法讀取。',
		'OpenWrt 21.02 cannot start the node again on a router that has been running for more than 24 days. Restart the router, or update OpenWrt; new settings and updates of the node wait for that.':
			'路由器連續執行超過 24 天後，OpenWrt 21.02 無法重新啟動節點程式。請重新啟動路由器或升級 OpenWrt；在那之前，新設定和節點更新不會生效。',
		'The settings could not be saved: %s': '設定未能儲存：%s',
		'Enabled': '啟用',
		'Install token': '安裝權杖',
		'From the member center (Contribute a node). Used once.': '在會員中心「貢獻節點」取得，只能使用一次。',
		'Max concurrent tests': '最大同時測試數',
		'0 = default (4)': '0 = 預設（4）',
		'Daily traffic cap (MiB)': '每日流量上限（MiB）',
		'Monthly traffic cap (MiB)': '每月流量上限（MiB）',
		'0 = no cap': '0 = 不限',
		'Allowed test types': '允許的測試類型',
		'None selected = all types': '不選 = 全部類型',
		'Working hours': '工作時段',
		'For example 08:00-23:00,23:30-02:00 in router time; empty = always': '例如 08:00-23:00,23:30-02:00（路由器時間），留空 = 全天',
		'Format: HH:MM-HH:MM, separated by commas': '格式：HH:MM-HH:MM，多個以逗號分隔',
		'Start and end must differ, and 24:00 can only end a window': '開始與結束時間不能相同，24:00 只能作為結束時間',
		'Log level': '日誌等級',
		'Website speed (HTTP)': '網站測速（HTTP）',
		'Ping': 'PING',
		'TCPing': 'TCPing',
		'DNS': 'DNS',
		'Traceroute': '路由追蹤',
		'MTR': 'MTR',
		'Continuous ping': '持續 PING',
		'Continuous TCPing': '持續 TCPing',
		'DNS pollution probe': '污染探測',
		'DNS over HTTPS (DoH)': '加密 DNS（DoH）',
		'DNS over TLS (DoT)': '加密 DNS（DoT）',
		'TLS check': 'TLS 檢測'
	}
};

function lang() {
	var l = String(document.documentElement.lang || (L.env && L.env.lang) || 'en').toLowerCase().replace('_', '-');
	if (l === 'zh-tw' || l === 'zh-hk' || l === 'zh-hant' || l.indexOf('zh-hant') === 0) return 'zh-tw';
	if (l.indexOf('zh') === 0) return 'zh-cn';
	return 'en';
}

function T(s) {
	var d = I18N[lang()];
	return (d && d[s]) || s;
}

function mib(bytes) {
	return ((bytes || 0) / 1048576).toFixed(1) + ' MiB';
}

// Trims spaces and tabs only. String.prototype.trim also removes U+FEFF, which the
// agent does not treat as white space, so a value that looks fine here would be refused.
function trim(s) {
	return s.replace(/^[ \t]+|[ \t]+$/g, '');
}

// "HH:MM" as minutes since midnight, or -1. Hours 00-24, minutes 00-59, 24:00 only as 24:00.
function clockMinutes(s) {
	var m = /^(\d\d):(\d\d)$/.exec(trim(s)), h, mi;
	if (!m) return -1;
	h = +m[1];
	mi = +m[2];
	if (h > 24 || mi > 59 || (h === 24 && mi !== 0)) return -1;
	return h * 60 + mi;
}

// Checks the working hours the way the agent reads them (a value the agent refuses
// stops it from starting). 0 = fine (empty is fine), 1 = not HH:MM-HH:MM windows
// separated by commas, 2 = a window starts and ends at the same time or starts at 24:00.
function hoursProblem(v) {
	var parts, p, cut, start, end, i;
	if (v == null || v === '') return 0;
	parts = String(v).split(',');
	for (i = 0; i < parts.length; i++) {
		p = trim(parts[i]);
		cut = p.indexOf('-');
		if (cut < 0) return 1;
		start = clockMinutes(p.slice(0, cut));
		end = clockMinutes(p.slice(cut + 1));
		if (start < 0 || end < 0) return 1;
		if (start === 1440 || start === end) return 2;
	}
	return 0;
}

// The box above the settings: the status, below a warning while the router has to be restarted.
function statusBox(res) {
	var box = [E('h3', {}, T('Status'))];
	if (res && res.restart_router)
		box.push(E('p', { 'class': 'alert-message warning' }, T('OpenWrt 21.02 cannot start the node again on a router that has been running for more than 24 days. Restart the router, or update OpenWrt; new settings and updates of the node wait for that.')));
	box.push(statusTable(res));
	return box;
}

// res is what readStatus resolves to. A status file that is not a JSON object (cut off at
// 64 KiB, or garbage) is not available; a JSON object without a version is no agent's.
// Starting can last a while: the RAM variant downloads the program first.
function statusTable(res) {
	if (!res || res.unusable)
		return E('p', {}, T('The status is not available.'));
	if (res.starting)
		return E('p', {}, T('Starting: the agent is being downloaded or started.'));
	if (res.not_running)
		return E('p', {}, T('The agent is not running.'));
	var st;
	try { st = JSON.parse(res.raw || '{}'); } catch (e) { st = null; }
	if (!st || typeof st !== 'object' || Array.isArray(st))
		return E('p', {}, T('The status is not available.'));
	if (!st.version)
		return E('p', {}, T('The agent is not running.'));
	var rows = [
		[T('Status'), st.connected ? T('Connected') : T('Not connected') + (st.phase ? ' (' + st.phase + ')' : '')],
		[T('Node ID'), st.node_id || '-'],
		[T('Version'), st.version],
		[T('Gateway'), st.gateway_id || '-'],
		[T('Running tests'), String(st.running_tasks || 0)],
		[T('Traffic today / this month'), mib(st.traffic_day_bytes) + ' / ' + mib(st.traffic_month_bytes)]
	];
	if (st.limited_by) rows.push([T('Paused by limit'), st.limited_by]);
	if (st.last_error) rows.push([T('Last error'), st.last_error]);
	return E('table', { 'class': 'table' }, rows.map(function(r) {
		// The status file is written by the agent (an unprivileged user) and holds text
		// that came from the network. E() sets a lone string child as HTML, but a string
		// in an array as text: so every cell is an array with a string, never a bare one.
		return E('tr', { 'class': 'tr' }, [
			E('td', { 'class': 'td left', 'width': '33%' }, [String(r[0])]),
			E('td', { 'class': 'td left' }, [String(r[1])])
		]);
	}));
}

// The status file lies in a directory of the agent (an unprivileged user), which can put
// a link, a FIFO or something huge in its place at any moment. The page does not read it
// itself (rpcd's file.read would follow a link and block on a FIFO, as root): the plugin
// luci.cloudme-test (/usr/libexec/rpcd/luci.cloudme-test) reads at most 64 KiB of it as the
// agent's user and gives up after 3 seconds.
var callStatus = rpc.declare({ object: 'luci.cloudme-test', method: 'status' });

// The settings are written through the same plugin, which writes the options of this page
// and nothing else (the page's access rights give no uci write): the other options decide
// where the agent connects, what it trusts and what the RAM variant downloads, and are the
// router owner's.
var callSet = rpc.declare({ object: 'luci.cloudme-test', method: 'set', params: [ 'values' ] });
var FIELDS = [ 'enabled', 'token', 'max_concurrency', 'traffic_day_mb', 'traffic_month_mb', 'allowed_kinds',
	'active_hours', 'log_level' ];

// readStatus resolves to { raw: text }, to { starting: true } when the status file is empty
// or there is none while procd runs the service (the agent has not written its status yet,
// or the RAM variant still downloads it), to { not_running: true } when there is no status
// file and nothing of the service runs (an older plugin answers { raw: '' } then, which is
// '{}': no version, not running), or to { unusable: true } when it is not a regular file or
// could not be read, procd did not answer, or the plugin did not answer. restart_router: true
// is with it while the plugin says so.
function readStatus() {
	return L.resolveDefault(callStatus(), null).then(function(res) {
		var answer = statusOf(res);
		if (res && res.restart_router === true)
			answer.restart_router = true;
		return answer;
	});
}

function statusOf(res) {
	if (!res || res.unusable)
		return { unusable: true };
	if (res.starting === true)
		return { starting: true };
	if (res.not_running === true)
		return { not_running: true };
	if (typeof res.raw !== 'string')
		return { unusable: true };
	return { raw: res.raw || '{}' };
}

return view.extend({
	load: function() {
		return readStatus();
	},

	render: function(status) {
		var m, s, o;
		var box = E('div', { 'class': 'cbi-section' }, statusBox(status));

		// The title, the status and the settings are separate nodes: saving re-renders
		// the form (and only the form), which must not remove the status.
		m = new form.Map('cloudme-test');
		// Saved through luci.cloudme-test (see handleSave), not uci: the map must not turn
		// read-only because the page has no uci write right.
		m.readonly = false;
		this.map = m;
		s = m.section(form.NamedSection, 'main', 'agent', T('Settings'));
		s.addremove = false;

		o = s.option(form.Flag, 'enabled', T('Enabled'));
		o.default = '1';
		o.rmempty = false;

		o = s.option(form.Value, 'token', T('Install token'), T('From the member center (Contribute a node). Used once.'));
		o.password = true;

		o = s.option(form.Value, 'max_concurrency', T('Max concurrent tests'), T('0 = default (4)'));
		o.datatype = 'and(uinteger,range(0,64))';
		o.placeholder = '0';

		// The agent refuses more than 1<<40 MiB (1099511627776) and then does not start:
		// the page takes the same range, whole numbers only.
		o = s.option(form.Value, 'traffic_day_mb', T('Daily traffic cap (MiB)'), T('0 = no cap'));
		o.datatype = 'and(uinteger,range(0,1099511627776))';
		o.placeholder = '0';

		o = s.option(form.Value, 'traffic_month_mb', T('Monthly traffic cap (MiB)'), T('0 = no cap'));
		o.datatype = 'and(uinteger,range(0,1099511627776))';
		o.placeholder = '0';

		o = s.option(form.MultiValue, 'allowed_kinds', T('Allowed test types'), T('None selected = all types'));
		o.value('http', T('Website speed (HTTP)'));
		o.value('ping', T('Ping'));
		o.value('tcping', T('TCPing'));
		o.value('dns', T('DNS'));
		o.value('trace', T('Traceroute'));
		o.value('mtr', T('MTR'));
		o.value('ping_stream', T('Continuous ping'));
		o.value('tcping_stream', T('Continuous TCPing'));
		o.value('pollution_probe', T('DNS pollution probe'));
		o.value('doh', T('DNS over HTTPS (DoH)'));
		o.value('dot', T('DNS over TLS (DoT)'));
		o.value('tls', T('TLS check'));

		o = s.option(form.Value, 'active_hours', T('Working hours'),
			T('For example 08:00-23:00,23:30-02:00 in router time; empty = always'));
		o.validate = function(id, v) {
			switch (hoursProblem(v)) {
			case 0: return true;
			case 1: return T('Format: HH:MM-HH:MM, separated by commas');
			default: return T('Start and end must differ, and 24:00 can only end a window');
			}
		};

		o = s.option(form.ListValue, 'log_level', T('Log level'));
		o.value('info');
		o.value('debug');
		o.value('warn');
		o.value('error');
		o.default = 'info';

		poll.add(function() {
			return readStatus().then(function(r) {
				dom.content(box, statusBox(r));
			});
		}, 5);

		return m.render().then(function(node) {
			return E('div', {}, [
				E('h2', { 'name': 'content' }, T('Cloud.me Test node')),
				E('div', { 'class': 'cbi-map-descr' },
					T('This router runs speed tests for Cloud.me Test. The limits below apply together with the limits set in the member center; the stricter one wins.')),
				box,
				node
			]);
		});
	},

	// The form writes its values into uci's local copy (parse); they go to the plugin,
	// which checks them, commits and has procd restart the agent. Then the form is loaded
	// again from what was saved.
	handleSave: function(ev) {
		var m = this.map;
		return m.parse().then(function() {
			var values = {};
			FIELDS.forEach(function(o) {
				var v = uci.get('cloudme-test', 'main', o);
				values[o] = (v == null) ? '' : v;
			});
			return callSet(values);
		}).then(function(res) {
			if (!res || !res.ok)
				throw new Error((res && res.error) ? String(res.error) : '-');
			uci.unload('cloudme-test');
			return m.load().then(function() { return m.renderContents(); });
		}).catch(function(e) {
			ui.addNotification(null, E('p', {}, [ T('The settings could not be saved: %s').format(String(e && e.message || e)) ]), 'error');
		});
	},

	handleSaveApply: function(ev) {
		return this.handleSave(ev);
	}
});
