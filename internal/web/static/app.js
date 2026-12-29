// The page of patcc. It is a client of patcc's JSON API and of nothing else.
//
// What comes from the service or from Pat is put into the page as text, never as
// HTML. The page is built once and only what differs is written, so that a form
// the operator is filling in stays as it is.
'use strict';

const POLL = 3000; // ms between questions for the state
const PATIENCE = 10000; // ms to wait for an answer that needs no action
// ms to wait for an action. To stop a program can take half a minute, Pat may be
// away for 10 seconds after a reload, and another action may have to end first.
const ACTION_PATIENCE = 60000;
const LOG_LINES = 50;
// What a blank field of the settings stands for: without carried programs, and
// with them.
const BLANK_HAMLIB = ['Blank: wherever rigctld is found', 'Blank: the Hamlib carried by patcc'];
const BLANK_PAT = ['Blank: the pat on the PATH', 'Blank: the Pat carried by patcc'];
const BLANK_XARA = ['Blank: the xara on the PATH', 'Blank: the XARA carried by patcc'];

const $ = (id) => document.getElementById(id);

// ---- Small helpers for the page ----

function setText(el, text) {
  if (el.textContent !== text) el.textContent = text;
}

function show(el, visible) {
  if (el.hidden === visible) el.hidden = !visible;
}

// note shows text in el, or hides el when there is none.
function note(el, text) {
  setText(el, text || '');
  show(el, Boolean(text));
}

function setClass(el, name) {
  if (el.className !== name) el.className = name;
}

function setAttr(el, name, value) {
  if (el.getAttribute(name) !== value) el.setAttribute(name, value);
}

// setLines shows lines in a <pre>, and keeps its end in view if it was.
function setLines(el, lines, none) {
  const text = lines.length > 0 ? lines.join('\n') : none;
  if (el.textContent === text) return;
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 5;
  el.textContent = text;
  if (atEnd) el.scrollTop = el.scrollHeight;
}

// parts are the elements of a cloned template by their data-is.
function parts(root) {
  const found = {};
  for (const el of root.querySelectorAll('[data-is]')) found[el.dataset.is] = el;
  return found;
}

function clone(id) {
  return $(id).content.firstElementChild.cloneNode(true);
}

// ---- The API ----

class ApiError extends Error {
  constructor(code, msg) {
    super(msg);
    this.code = code;
  }
}

const radioPath = (name, action = '') => '/api/radios/' + encodeURIComponent(name) + action;

// request asks the service once and waits at most limit ms.
async function request(method, path, body, limit) {
  const options = { method, cache: 'no-store' };
  if (body !== undefined) {
    options.headers = { 'Content-Type': 'application/json' };
    options.body = JSON.stringify(body);
  }
  const abort = new AbortController();
  options.signal = abort.signal;
  const timer = setTimeout(() => abort.abort(), limit);
  let response;
  let text;
  try {
    response = await fetch(path, options);
    text = await response.text();
  } catch {
    throw new ApiError('no_answer', 'patcc does not answer');
  } finally {
    clearTimeout(timer);
  }
  let answer = null;
  try {
    answer = text === '' ? null : JSON.parse(text);
  } catch {
    // told below
  }
  if (!response.ok) {
    const error = (answer && answer.error) || {};
    throw new ApiError(error.code || '', error.msg || `patcc answered with status ${response.status}`);
  }
  return answer;
}

const get = (path) => request('GET', path, undefined, PATIENCE);

// CANCELLED is what an action gives when the operator answers "No".
const CANCELLED = Symbol('cancelled');

// change asks for an action, and for the operator's word if the service wants it.
async function change(method, path, body) {
  try {
    return await request(method, path, body, ACTION_PATIENCE);
  } catch (error) {
    if (error.code !== 'needs_confirm') throw error;
    if (!(await confirmed(error.message))) return CANCELLED;
    return request(method, path + '?confirm=1', body, ACTION_PATIENCE);
  }
}

const SETTLE = 300; // ms for which a new question takes no click

let lastQuestion = Promise.resolve();
let askedAt = 0; // when the question on the page came up

// confirmed shows the service's message and waits for Yes or No. Questions of
// several actions come one after the other.
function confirmed(message) {
  const answer = lastQuestion.then(() => new Promise((resolve) => {
    const dialog = $('confirm');
    setText($('confirm-text'), message);
    dialog.returnValue = '';
    dialog.addEventListener('close', () => resolve(dialog.returnValue === 'yes'), { once: true });
    dialog.showModal();
    askedAt = performance.now();
  }));
  lastQuestion = answer;
  return answer;
}

// answerQuestion closes the question with the button that was clicked, unless
// the click cannot be meant for it: the second one of a double click on the
// question before, or one from just when this question came up.
function answerQuestion(event, answer) {
  if (event.detail > 1 || event.timeStamp - askedAt < SETTLE) return;
  $('confirm').close(answer);
}

// ---- What the page knows ----

let state = null; // the last answer of /api/state
let noAnswer = ''; // since when the service has not answered
// Set when the operator stopped patcc from this page: when, and how to start it
// again. It stays until patcc has gone and answers again.
let stopped = null;

// A scope is a part of the page with actions of its own: while one is under way
// its buttons are disabled, and its last error stays until the next action.
const scope = () => ({ busy: '', error: '' });
const pat = scope();
const add = scope();
const settings = Object.assign(scope(), { loaded: false, done: '' });
const finder = Object.assign(scope(), { filled: false, edited: false });
const startup = Object.assign(scope(), {
  view: null, // the last answer of /api/startup
  asked: 0, // counts the questions and changes, so that an old answer is not shown
  asking: false,
  unanswered: '', // why there was no answer
  wanted: '', // the level whose command is shown
  switched: '', // the level that was just set from this page
});
const rows = new Map(); // by the radio's name

const hamlibMissing = () => state === null || state.hamlib.error !== '';

// act does one action of a scope and returns its answer, or null when it failed
// or was cancelled. While one is under way, another is not begun. The scope stays
// busy until the page shows a state from after the action: what the page showed
// before could offer the same action again.
async function act(where, doing, action) {
  if (where.busy) return null;
  where.busy = doing;
  where.error = '';
  note($('page-error'), '');
  render();
  let answer = null;
  let unknown = false; // whether the action was done
  try {
    const got = await action();
    if (got !== CANCELLED) answer = got === null ? {} : got;
  } catch (error) {
    unknown = error.code === 'no_answer';
    where.error = unknown ? 'The page got no answer; the log shows whether this was done.' : error.message;
    if (unknown) where.busy = 'Waiting for patcc to answer…';
    if (!(error instanceof ApiError)) console.error(error);
    render();
  }
  // A state that cannot be had does not lock the scope for good, unless it alone
  // can tell what became of the action.
  while (!(await refresh()) && unknown) await new Promise((resolve) => setTimeout(resolve, POLL));
  where.busy = '';
  if (where.gone) note($('page-error'), where.error);
  render();
  return answer;
}

// ---- Asking for the state ----

let current = null; // the question under way
let following = null; // the one to come after it

function question() {
  current = ask()
    .catch((error) => {
      console.error(error);
      return false;
    })
    .finally(() => { current = null; });
  return current;
}

// refresh asks for the state after an action and says whether it was drawn. A
// question already under way may be older than the action, so another follows it.
function refresh() {
  if (!current) return question();
  following ||= current.then(() => {
    following = null;
    return current || question();
  });
  return following;
}

async function ask() {
  let answer;
  try {
    answer = await get('/api/state');
  } catch (error) {
    if (!noAnswer) noAnswer = new Date().toLocaleTimeString();
    if (stopped) stopped.gone = true;
    // A patcc that was stopped from here does not answer, as it should.
    note($('no-answer'), stopped ? '' : state === null
      ? `${error.message}. Is it running?`
      : `${error.message} since ${noAnswer}. What is shown below is from before that.`);
    renderLight();
    renderStopped();
    return false;
  }
  noAnswer = '';
  if (stopped && stopped.gone) stopped = null; // it was started again
  note($('no-answer'), '');
  state = answer;
  render();
  askDetails();
  // The command that is shown may have been run by now, a level that could not
  // be read may be readable, and a question may have had no answer. Otherwise the
  // level is not asked for here, since that runs programs of the system.
  const unsettled = startup.wanted || startup.unanswered || (startup.view && startup.view.error);
  if ($('settings').open && unsettled && !startup.busy && !startup.asking) askStartup();
  return true;
}

let askingDetails = false;

// askDetails gets the log and what open rows show. The state does not wait for it.
async function askDetails() {
  if (askingDetails) return;
  askingDetails = true;
  const open = [...rows.values()].filter((row) => row.open);
  await Promise.all([askLog(), ...open.map(askRow), ...openBindings().map(askBinding)]);
  askingDetails = false;
}

const logLine = (e) => `${e.time.slice(0, 19).replace('T', ' ')}  ${e.radio.padEnd(8)} ${e.text}`;

async function askLog() {
  try {
    const events = await get(`/api/log?n=${LOG_LINES}`);
    setLines($('log-lines'), events.map(logLine), 'Nothing yet.');
  } catch {
    // The next question for the state tells if the service is gone.
  }
}

// askRow gets what an open row shows beyond the state.
async function askRow(row) {
  const name = row.name;
  try {
    const [output, events] = await Promise.all([
      get(radioPath(name, '/output')),
      get(`/api/log?n=${LOG_LINES}&radio=${encodeURIComponent(name)}`),
    ]);
    setLines(row.is.output, output, 'Nothing printed.');
    setLines(row.is.log, events.map(logLine), 'Nothing yet.');
  } catch {
    // The radio may be gone; the next state tells.
  }
}

// ---- Drawing ----

// renderStopped shows how to start a patcc that was stopped from this page,
// and offers to stop only one that answers.
function renderStopped() {
  show($('stopped'), stopped !== null);
  if (stopped) {
    setText($('stopped-at'), stopped.at);
    setText($('stopped-start'), stopped.start);
  }
  setItem('menu-stop', state !== null && !noAnswer && !stopped && pat.busy === '');
}

function render() {
  if (state === null) return;
  show($('main'), true);
  renderStopped();
  renderTop();
  show($('net-warning'), state.open_to_network);
  renderNoHamlib();
  renderRadios();
  renderAdd();
  renderOtherRigs();
  renderXara();
  renderPatEntries();
  renderBindings();
  renderAddBinding();
  renderSettings();
  renderStartup();
  renderAbout();
  note($('log-error'), state.log_error && `The log file cannot be written: ${state.log_error}`);
  setText($('version'), `patcc ${state.version}`);
}

const LOOPBACK = /^(localhost|127\.\d+\.\d+\.\d+|\[::1\])$/i;
const EVERYWHERE = /^(0\.0\.0\.0|\[::\])$/; // every network interface of a machine

// patURL is a page of Pat for the operator's browser, or '' if Pat's address
// gives none. An address on patcc's machine is, seen from another device, the
// name under which that device reached this page. A Pat on every interface is at
// that name for any browser.
function patURL(path) {
  let url;
  try {
    url = new URL(state.pat.addr);
  } catch {
    return '';
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return '';
  // By localhost the browser tries both the IPv4 and the IPv6 address.
  const here = EVERYWHERE.test(location.hostname) || location.hostname === '[::1]' ? 'localhost' : location.hostname;
  if (EVERYWHERE.test(url.hostname) || (LOOPBACK.test(url.hostname) && !LOOPBACK.test(here))) url.hostname = here;
  url.pathname = url.pathname.replace(/\/$/, '') + path;
  return url.href;
}

function setLink(el, path) {
  const url = state.pat.reachable ? patURL(path) : '';
  if (url) setAttr(el, 'href', url);
  show(el, url !== '');
}

// hamlibName is Hamlib as it names itself: its version and, if it says so,
// when it was built, from which commit and for which word size.
const hamlibName = (h) => ['Hamlib', h.version, h.build].filter(Boolean).join(' ');

// hamlibLines are the lines of "patcc status" about Hamlib while patcc uses
// what it carries: each with whether it is an error.
function hamlibLines(hamlibs) {
  return hamlibs.map((h) => {
    let line = h.error || [hamlibName(h), h.note, 'carried by patcc'].filter(Boolean).join(', ');
    if (h.only.length > 0) line = `For the ${h.only_names.join(', ')}: ${line}`;
    return [line, h.error !== ''];
  });
}

// renderHamlibs writes the Hamlib in use into the box under the bar: one line
// with its folder, or a line for each while they are carried ones.
function renderHamlibs() {
  const { hamlib, hamlibs } = state;
  const box = $('hamlib-state');
  if (!hamlibs.some((h) => h.origin === 'carried')) {
    setText(box, hamlib.error ? 'Hamlib not found' : `${hamlibName(hamlib)} in ${hamlib.dir}`);
    setClass(box, hamlib.error ? 'text-danger' : '');
    return;
  }
  const lines = hamlibLines(hamlibs);
  setClass(box, '');
  if (box.children.length !== lines.length) box.replaceChildren(...lines.map(() => document.createElement('div')));
  lines.forEach(([line, bad], i) => {
    setText(box.children[i], line);
    setClass(box.children[i], bad ? 'text-danger' : '');
  });
}

function patText(p) {
  if (!p.reachable) return p.started ? 'started by patcc, not reachable' : 'not reachable';
  return (p.started ? 'running, started by patcc' : 'running (not started by patcc)') +
    (p.session ? ', in a Winlink session' : '');
}

// setItem makes an entry of the Action menu one that can be chosen, or not.
function setItem(id, enabled) {
  $(id).parentElement.classList.toggle('disabled', !enabled);
  setAttr($(id), 'aria-disabled', String(!enabled));
}

// renderLight colours the light next to the name, as Pat's page does: red when
// patcc cannot work, yellow when Pat needs a look, and green otherwise.
function renderLight() {
  let [colour, text] = ['success', 'patcc, Hamlib and Pat are running'];
  if (stopped && (stopped.gone || noAnswer)) [colour, text] = ['danger', 'patcc was stopped'];
  else if (state === null || noAnswer) [colour, text] = ['danger', 'patcc does not answer'];
  else if (state.hamlib.error) [colour, text] = ['danger', 'Hamlib not found'];
  else if (!state.pat.reachable) [colour, text] = ['warning', 'Pat is not reachable'];
  else if (state.pat.needs_apply) [colour, text] = ['warning', 'Changes are waiting for Pat'];
  const light = $('status-light');
  setClass(light, `btn status-light btn-${colour}`);
  setAttr(light, 'aria-label', text);
  setAttr(light, 'title', text);
}

function renderTop() {
  const { pat: p } = state;
  renderLight();
  renderHamlibs();
  // Pat's address leads to Pat's page, as Open Pat does, while Pat can be opened.
  const addr = p.addr.replace(/^\w+:\/\//, '');
  setText($('pat-addr-link'), addr);
  setText($('pat-addr-text'), addr);
  setLink($('pat-addr-link'), '/');
  show($('pat-addr-text'), $('pat-addr-link').hidden);
  setText($('pat-state-text'), patText(p) + (p.carried ? ` (Pat ${p.version}, carried by patcc)` : ''));
  setLink($('pat-link'), '/');
  const free = pat.busy === '';
  setItem('menu-add', !hamlibMissing());
  setItem('pat-start', free && !p.reachable && !p.started);
  setItem('pat-stop', free && p.started);
  setItem('pat-apply', free && p.needs_apply);
  show($('pat-waits'), p.needs_apply);
  $('pat-apply-now').disabled = !free;
  note($('pat-busy'), pat.busy);
  note($('pat-error'), pat.error);
  show($('pat-output'), p.output.length > 0);
  setLines($('pat-output-lines'), p.output, '');
}

function renderNoHamlib() {
  const { error } = state.hamlib;
  show($('no-hamlib'), error !== '');
  setText($('no-hamlib-reason'), error);
  // A patcc that carries Hamlib needs none installed, and blank means its own.
  const carries = Number(state.components.length > 0);
  show($('find-hamlib-install'), !carries);
  show($('find-hamlib-carried'), carries === 1);
  setAttr($('find-hamlib-dir'), 'placeholder', BLANK_HAMLIB[carries]);
  $('find-hamlib').querySelector('fieldset').disabled = finder.busy !== '';
  note($('find-hamlib-busy'), finder.busy);
  // Hamlib still missing is told above already.
  note($('find-hamlib-error'), finder.error === error ? '' : finder.error);
  if (!error) finder.filled = false; // read it again the next time
  if (error && !finder.filled) {
    finder.filled = true;
    get('/api/settings').then((s) => {
      if (!finder.edited) $('find-hamlib-dir').value = s.hamlib_dir;
    }, () => { finder.filled = false; });
  }
}

function renderOtherRigs() {
  const { reachable, other_rigs: rigs } = state.pat;
  const list = $('other-rigs-list');
  const lines = rigs.map((r) => [r.name, r.address + (r.network === 'tcp' ? '' : ` (${r.network})`)]);
  if (list.children.length !== lines.length ||
      lines.some(([name, address], i) => {
        const [a, b] = list.children[i].children;
        return a.textContent !== name || b.textContent !== address;
      })) {
    list.replaceChildren(...lines.map(([name, address]) => {
      const item = document.createElement('li');
      item.className = 'list-group-item';
      const strong = document.createElement('strong');
      strong.textContent = name;
      const span = document.createElement('span');
      span.textContent = address;
      item.append(strong, ' ', span);
      return item;
    }));
  }
  show(list, lines.length > 0);
  note($('other-rigs-none'), lines.length > 0 ? ''
    : reachable ? 'None.' : 'Pat is not reachable, so its rigs cannot be listed.');
}

// ---- Radios ----

const KEYING = { cat: 'By CAT command', rts: 'RTS line', dtr: 'DTR line', none: 'None' };
const VFO = { '': 'Default', A: 'VFO A', B: 'VFO B' };
const PROBLEMS = {
  port_conflict: 'port conflict',
  stopped: 'rigctld stopped',
  not_answering: 'not answering',
};
const OUTPUT_HINT = 'Open this row to see what rigctld printed.';
const UNPLUGGED = 'radio unplugged';

// megahertz writes hertz as "7.074 000 MHz".
function megahertz(hz) {
  const digits = String(hz).padStart(7, '0');
  return `${digits.slice(0, -6)}.${digits.slice(-6, -3)} ${digits.slice(-3)} MHz`;
}

// describe gives a radio's state in words and what else there is to say, which
// is about Pat unless the radio itself has the problem.
function describe(r) {
  if (r.state in PROBLEMS) {
    const detail = r.state === 'not_answering' ? [r.detail, OUTPUT_HINT].filter(Boolean).join('. ') : r.detail;
    return { mark: '✕', color: 'text-danger', text: PROBLEMS[r.state], detail };
  }
  if (r.state === 'ready') {
    return { mark: '●', color: 'text-success', text: r.freq ? megahertz(r.freq) : 'ready', detail: r.detail };
  }
  if (r.state === 'unplugged') {
    const detail = r.detail === UNPLUGGED ? '' : r.detail.replace(UNPLUGGED + '; ', '');
    return { mark: '○', color: 'text-muted', text: UNPLUGGED, detail };
  }
  return { mark: '○', color: 'text-muted', text: r.state, detail: r.detail }; // off, starting
}

function describePat(r) {
  switch (r.pat) {
    case 'in_pat': return ['in Pat', ''];
    case 'not_in_pat': return ['not in Pat', 'text-warning'];
    case 'differs': return ['other address in Pat', 'text-warning'];
    case 'pending': return ['in Pat, not applied yet', 'text-warning'];
    default: return [state.pat.reachable ? 'not known' : 'Pat not reachable', 'text-muted'];
  }
}

// quoted writes a command as it could be typed. patcc itself uses no shell.
const quoted = (args) => args
  .map((a) => (/^[\w@%+=:,./-]+$/.test(a) ? a : `'${a.replaceAll("'", "'\\''")}'`))
  .join(' ');

// told holds the radios for which the operator has dismissed the hint to choose
// the rig in Pat. The browser keeps it.
const told = {
  names: new Set(),
  load() {
    try {
      this.names = new Set(JSON.parse(localStorage.getItem('patcc.told') || '[]'));
    } catch {
      // Without storage the hint comes again with the next visit.
    }
  },
  set(name, on) {
    if (this.names.has(name) === on) return;
    if (on) this.names.add(name);
    else this.names.delete(name);
    try {
      localStorage.setItem('patcc.told', JSON.stringify([...this.names]));
    } catch {
      // as above
    }
  },
};

function renderRadios() {
  // A radio renamed from this page keeps its row, also while that is under way.
  for (const row of [...rows.values()]) {
    const has = (name) => state.radios.some((r) => r.name === name);
    if (row.newName && !has(row.name) && has(row.newName)) {
      rows.delete(row.name);
      told.set(row.newName, told.names.has(row.name));
      told.set(row.name, false);
      row.name = row.newName;
      row.newName = '';
      rows.set(row.name, row);
    }
  }
  const names = new Set(state.radios.map((r) => r.name));
  for (const [name, row] of rows) {
    if (names.has(name)) continue;
    row.gone = true;
    row.el.remove();
    rows.delete(name);
    told.set(name, false); // a new radio of that name is to be chosen again
  }
  let before = $('radios').firstElementChild; // the head
  for (const r of state.radios) {
    let row = rows.get(r.name);
    if (!row) {
      row = newRow(r.name);
      rows.set(r.name, row);
    }
    if (before.nextElementSibling !== row.el) before.after(row.el);
    before = row.el;
    renderRow(row, r);
  }
  show($('radios'), state.radios.length > 0);
  show($('no-radios'), state.radios.length === 0);
}

function renderRow(row, r) {
  row.radio = r;
  const { is } = row;
  const locked = row.busy !== '' || hamlibMissing();
  const { mark, color, text, detail } = describe(r);
  setText(row.mark, mark);
  setClass(row.mark, `rig-mark ${color}`);
  setText(row.title, r.name);
  setText(is.model, r.model_name);
  setText(is.port, r.port || 'none');
  setText(is.address, r.address);
  const [patState, patColor] = describePat(r);
  setText(is.pat, patState);
  setClass(is.pat, patColor);
  // What is wrong with the radio itself stands in the row, the rest below it.
  const problem = r.state in PROBLEMS && r.state !== 'not_answering' && detail !== '';
  setText(is.state, problem ? detail : text);
  setClass(is.state, r.state === 'ready' ? '' : color);
  note(is.detail, problem ? '' : detail);

  setAttr(is.switch, 'aria-checked', String(r.on));
  setAttr(is.switch, 'aria-label', `${r.name} on`);
  setAttr(is.switch, 'title', r.on ? 'Switch off' : 'Switch on');

  show(is['keying-note'], r.state === 'ready');
  show(is.conflict, r.state === 'port_conflict' && is['port-form'].hidden);
  const absent = r.pat === 'not_in_pat' || r.pat === 'differs';
  // A rig of this name that is not patcc's stands in the way of adding it.
  const taken = r.pat === 'not_in_pat' && state.pat.other_rigs.some((rig) => rig.name === r.name);
  show(is.taken, taken);
  // A radio that starts for the first time is added by the service itself.
  show(is['to-pat'], absent && !taken && r.state !== 'starting');
  setText(is['to-pat'], r.in_pat || r.pat === 'differs' ? 'Add to Pat again' : 'Add to Pat');
  note(is.pending, r.pat !== 'pending' ? ''
    : state.pat.session
      ? 'Pat is in a session. Press "Apply to Pat" at the top when it is over.'
      : 'Pat has yet to read this. Press "Apply to Pat" at the top.');

  setText(is['choose-text'], `Now choose ${r.name} under VARA HF (or another transport) in Pat's Configure page.`);
  setLink(is['choose-link'], '/ui/config');
  show(is.choose, (r.pat === 'in_pat' || r.pat === 'pending') && !told.names.has(r.name));
  setText(is['moved-text'], row.oldAddress &&
    `The address was ${row.oldAddress} and is now ${r.address}. Update any modem that keys through the old one.`);
  show(is.moved, row.oldAddress !== '' && row.oldAddress !== r.address);

  // While the radio is edited, they stand in the form.
  note(is.busy, row.form ? '' : row.busy);
  note(is.error, row.form ? '' : row.error);
  for (const name of ['switch', 'change-port', 'next-port', 'to-pat', 'edit', 'remove']) is[name].disabled = locked;
  is.restart.disabled = locked || !r.on;
  is['port-form'].querySelector('fieldset').disabled = locked;
  if (row.form) row.form.render(locked, row.busy, row.error);

  setText(is.speed, r.speed ? String(r.speed) : "Model's default");
  setText(is.keying, KEYING[r.keying] || r.keying);
  setText(is.vfo, VFO[r.vfo] || r.vfo);
  setText(is.lines, r.leave_lines ? 'As Hamlib sets them' : 'Held off, except a keying line');
  setText(is.extra, r.extra || 'None');
  setText(is.hamlib, r.hamlib || 'None');
  setText(is.command, quoted(r.command));
}

function newRow(name) {
  const el = clone('radio-row');
  const is = parts(el);
  const row = Object.assign(scope(), {
    name,
    newName: '', // what it is being renamed to
    el,
    is,
    mark: el.querySelector('.rig-mark'),
    title: el.querySelector('.rig-name'),
    radio: null, // as in the last state
    open: false,
    form: null, // while it is being edited
    oldAddress: '', // before a change of the port number from this page
    gone: false,
  });

  const post = (doing, action, body) => act(row, doing, () => change('POST', radioPath(row.name, action), body));

  is.switch.addEventListener('click', () => {
    if (row.radio.on) post('Switching off…', '/off');
    else post('Switching on…', '/on');
  });
  is.restart.addEventListener('click', () => post('Restarting…', '/restart'));
  is['to-pat'].addEventListener('click', () => post('Adding to Pat…', '/pat'));
  is.remove.addEventListener('click', () => {
    act(row, 'Removing…', () => change('DELETE', radioPath(row.name)));
  });

  is.open.addEventListener('click', () => {
    row.open = !row.open;
    setAttr(is.open, 'aria-expanded', String(row.open));
    show(is.more, row.open);
    if (row.open) askRow(row);
  });

  const move = async (port) => {
    const old = row.radio.address;
    const answer = await post('Changing the port…', '/move', { port });
    if (!answer) return;
    row.oldAddress ||= old;
    showPortForm(false);
  };
  const portForm = is['port-form'];
  const showPortForm = (visible) => {
    show(portForm, visible);
    render();
  };
  is['next-port'].addEventListener('click', () => move(0)); // 0 is the next free one
  is['change-port'].addEventListener('click', () => {
    portForm.elements.port.value = '';
    showPortForm(true);
    portForm.elements.port.focus();
  });
  is['port-cancel'].addEventListener('click', () => showPortForm(false));
  portForm.addEventListener('submit', (event) => {
    event.preventDefault();
    move(Number(portForm.elements.port.value));
  });

  is.edit.addEventListener('click', () => {
    if (row.form) closeEdit();
    else openEdit();
  });
  const closeEdit = () => {
    row.form = null;
    is['edit-form'].replaceChildren();
    show(is['edit-form'], false);
  };
  const openEdit = () => {
    row.form = new RadioForm(row.radio, async (input) => {
      const old = row.radio.address;
      row.newName = input.name === row.name ? '' : input.name;
      const answer = await act(row, 'Saving…', () => change('PUT', radioPath(row.name), input));
      if (!answer) {
        row.newName = '';
        return;
      }
      if (answer.address !== old) row.oldAddress ||= old;
      closeEdit();
      render();
    }, closeEdit);
    is['edit-form'].replaceChildren(row.form.el);
    show(is['edit-form'], true);
    row.form.focus();
  };

  is['choose-done'].addEventListener('click', () => {
    told.set(row.name, true);
    render();
  });
  is['moved-done'].addEventListener('click', () => {
    row.oldAddress = '';
    render();
  });
  return row;
}

// ---- The form of a radio ----

// A Picker is a text field with a list of choices below it. Typing narrows the
// list to the choices that hold every word typed.
class Picker {
  constructor(input, id) {
    this.input = input;
    this.choices = [];
    this.found = [];
    this.active = -1;
    this.wanted = false; // open, or to be opened once there are choices
    this.list = document.createElement('ul');
    this.list.className = 'dropdown-menu';
    this.list.id = id;
    this.list.setAttribute('role', 'listbox');
    input.after(this.list);
    input.setAttribute('role', 'combobox');
    input.setAttribute('aria-autocomplete', 'list');
    input.setAttribute('aria-controls', id);
    input.setAttribute('aria-expanded', 'false');

    input.addEventListener('focus', () => this.open(''));
    input.addEventListener('click', () => { if (!this.isOpen()) this.open(''); });
    input.addEventListener('input', () => this.open(input.value));
    input.addEventListener('blur', () => this.close());
    input.addEventListener('keydown', (event) => this.key(event));
    this.list.addEventListener('mousedown', (event) => event.preventDefault()); // keeps the focus in the field
    this.list.addEventListener('click', (event) => {
      const item = event.target.closest('li');
      if (item) this.pick([...this.list.children].indexOf(item));
    });
  }

  isOpen() {
    return this.input.parentElement.classList.contains('open');
  }

  setChoices(choices) {
    this.choices = choices;
    if (this.wanted) this.open(this.typed);
  }

  open(typed) {
    this.wanted = true;
    this.typed = typed;
    const words = typed.toLowerCase().split(/\s+/).filter(Boolean);
    this.found = this.choices.filter((c) => words.every((w) => c.toLowerCase().includes(w)));
    this.list.replaceChildren(...this.found.map((choice, i) => {
      const item = document.createElement('li');
      item.id = `${this.list.id}-${i}`;
      item.setAttribute('role', 'option');
      const a = document.createElement('a');
      a.textContent = choice;
      item.append(a);
      return item;
    }));
    const visible = this.found.length > 0;
    this.input.parentElement.classList.toggle('open', visible);
    this.input.setAttribute('aria-expanded', String(visible));
    this.activate(this.found.indexOf(this.input.value));
  }

  close() {
    this.wanted = false;
    this.input.parentElement.classList.remove('open');
    this.input.setAttribute('aria-expanded', 'false');
    this.input.removeAttribute('aria-activedescendant');
  }

  activate(index) {
    const items = this.list.children;
    if (items[this.active]) items[this.active].className = '';
    this.active = index;
    [...items].forEach((item, i) => item.setAttribute('aria-selected', String(i === index)));
    if (index < 0) {
      this.input.removeAttribute('aria-activedescendant');
      return;
    }
    items[index].className = 'active';
    this.input.setAttribute('aria-activedescendant', items[index].id);
    // Not scrollIntoView, which would move the page too.
    const { offsetTop, offsetHeight } = items[index];
    const { scrollTop, clientHeight } = this.list;
    if (offsetTop < scrollTop) this.list.scrollTop = offsetTop;
    else if (offsetTop + offsetHeight > scrollTop + clientHeight) this.list.scrollTop = offsetTop + offsetHeight - clientHeight;
  }

  pick(index) {
    this.input.value = this.found[index];
    this.input.dispatchEvent(new Event('change'));
    this.close();
  }

  key(event) {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) {
      event.preventDefault();
      if (!this.isOpen()) this.open('');
      const n = this.found.length;
      if (n > 0) this.activate(this.active < 0 && step < 0 ? n - 1 : (this.active + step + n) % n);
    } else if (event.key === 'Enter' && this.isOpen() && this.active >= 0) {
      event.preventDefault();
      this.pick(this.active);
    } else if (event.key === 'Escape' && this.isOpen()) {
      event.preventDefault();
      this.close();
    }
  }
}

const modelText = (m) => `${m.mfg} ${m.name} (${m.id})`;

let forms = 0; // makes the ids of each form its own

class RadioForm {
  // radio is the one to edit, or null for a new one. save gets what the
  // operator entered.
  constructor(radio, save, cancel) {
    this.el = clone('radio-form');
    this.is = parts(this.el);
    this.models = [];
    this.listError = ''; // why there are no models to choose from
    const prefix = `form${++forms}-`;
    for (const group of this.el.querySelectorAll('.form-group')) {
      const field = group.querySelector('.form-control');
      field.id = prefix + field.name;
      group.querySelector('label').htmlFor = field.id;
    }
    const f = this.fields = this.el.elements;
    this.port = new Picker(f.port, prefix + 'ports');
    this.model = new Picker(f.model, prefix + 'models');
    f.port.addEventListener('focus', () => this.loadPorts());
    f.test.addEventListener('change', () => this.loadModels());
    for (const type of ['input', 'change']) f.model.addEventListener(type, () => this.noteOwnHamlib());
    // The message of an earlier try goes when the field is changed.
    for (const type of ['input', 'change']) f.model.addEventListener(type, () => f.model.setCustomValidity(''));
    this.is.cancel.addEventListener('click', cancel);
    this.el.addEventListener('submit', (event) => {
      event.preventDefault();
      const input = this.input();
      if (input) save(input);
    });

    this.portEdited = false;
    f.tcp_port.addEventListener('input', () => { this.portEdited = true; });
    setText(this.is.save, radio ? 'Save' : 'Save and start');
    show(this.is.tcp, radio !== null);
    f.tcp_port.disabled = radio === null;
    if (radio) {
      f.name.value = radio.name;
      f.port.value = radio.port;
      f.speed.value = radio.speed || '';
      f.keying.value = radio.keying;
      f.vfo.value = radio.vfo;
      f.extra.value = radio.extra;
      f.leave_lines.checked = radio.leave_lines;
      f.tcp_port.value = radio.tcp_port;
    }
    this.loadPorts();
    this.loadModels(radio ? radio.model : 0);
  }

  focus() {
    this.fields.name.focus();
  }

  async loadPorts() {
    try {
      this.port.setChoices(await get('/api/ports'));
    } catch {
      // A port can be typed as well.
    }
  }

  // loadModels fills the list of models and, if given, chooses one by number.
  async loadModels(chosen = 0) {
    const f = this.fields;
    try {
      let models = await get(f.test.checked ? '/api/models?test=1' : '/api/models');
      if (chosen && !models.some((m) => m.id === chosen)) {
        f.test.checked = true;
        models = await get('/api/models?test=1');
      }
      this.listError = '';
      this.models = models;
      this.model.setChoices(models.map(modelText));
      const model = models.find((m) => m.id === chosen);
      if (model) f.model.value = modelText(model);
      this.noteOwnHamlib();
    } catch (error) {
      this.listError = `The radio models cannot be listed: ${error.message}`;
    }
  }

  // chosenModel is the model that the text in the field stands for.
  chosenModel() {
    const text = this.fields.model.value.trim().toLowerCase();
    const whole = this.models.filter((m) =>
      [modelText(m), `${m.mfg} ${m.name}`, String(m.id)].some((t) => t.toLowerCase() === text));
    return whole.length === 1 ? whole[0] : null;
  }

  // noteOwnHamlib shows the note under the model while the chosen one is of
  // those that a Hamlib serves alone.
  noteOwnHamlib() {
    const model = this.chosenModel();
    show(this.is['own-hamlib'], model !== null && state.hamlibs.some((h) => h.only.includes(model.id)));
  }

  // input is what the operator entered, or null if no model is chosen.
  input() {
    const f = this.fields;
    const model = this.chosenModel();
    if (!model) {
      f.model.setCustomValidity('Choose a radio from the list.');
      f.model.reportValidity();
      return null;
    }
    return {
      name: f.name.value.trim(),
      port: f.port.value.trim(),
      model: model.id,
      speed: Number(f.speed.value),
      keying: f.keying.value,
      vfo: f.vfo.value,
      extra: f.extra.value.trim(),
      leave_lines: f.leave_lines.checked,
      // 0 is the next free one for a new radio, and no change for another: the
      // radio may have been moved since the form was opened.
      tcp_port: this.portEdited ? Number(f.tcp_port.value) : 0,
    };
  }

  render(locked, busy, error) {
    this.el.querySelector('fieldset').disabled = locked;
    note(this.is.busy, busy);
    note(this.is.error, error || this.listError);
    this.noteOwnHamlib();
  }
}

function renderAdd() {
  $('add-open').disabled = hamlibMissing();
  if (add.form) add.form.render(add.busy !== '' || hamlibMissing(), add.busy, add.error);
}

function closeAdd() {
  add.form = null;
  add.error = '';
  show($('add'), false);
  setAttr($('add-open'), 'aria-expanded', 'false');
}

function openAdd() {
  if (!add.form) {
    add.form = new RadioForm(null, async (input) => {
      if (await act(add, 'Saving and starting…', () => change('POST', '/api/radios', input))) closeAdd();
    }, closeAdd);
    $('add').querySelector('.panel-body').replaceChildren(add.form.el);
    show($('add'), true);
    setAttr($('add-open'), 'aria-expanded', 'true');
  }
  add.form.focus();
}

// ---- Settings ----

const settingsFields = () => $('settings-form').elements;

function renderSettings() {
  const locked = settings.busy !== '' || !settings.loaded || hamlibMissing();
  $('settings-form').querySelector('fieldset').disabled = locked;
  const carries = Number(state.components.length > 0);
  setAttr(settingsFields().hamlib_dir, 'placeholder', BLANK_HAMLIB[carries]);
  setAttr(settingsFields().pat_bin, 'placeholder', BLANK_PAT[carries]);
  const carriesXara = Number(state.components.some((c) => c.id === 'xara'));
  setAttr(settingsFields().xara_bin, 'placeholder', BLANK_XARA[carriesXara]);
  setText($('pat-addr-now'), state.pat.addr);
  note($('settings-busy'), settings.busy || settings.done);
  note($('settings-error'), settings.error);
}

function fillSettings(s) {
  const f = settingsFields();
  f.pat_addr.value = s.pat_addr;
  f.pat_bin.value = s.pat_bin;
  f.hamlib_dir.value = s.hamlib_dir;
  f.first_port.value = s.first_port || '';
  f.with_pat.checked = s.with_pat;
  f.xara_bin.value = s.xara_bin;
  f.xara_hf_addr.value = s.xara_hf_addr;
  f.xara_fm_addr.value = s.xara_fm_addr;
  f.first_modem_port.value = s.first_modem_port || '';
  settings.read = s; // to send only what the operator changed
  // What goes before a setting where patcc runs is told under its field.
  for (const el of $('settings-form').querySelectorAll('[data-over]')) {
    const name = el.dataset.over;
    const value = s.env[name];
    let text = value ? `${name} is set where patcc runs and goes before this setting: ${value}` : '';
    if (name === 'PATCC_WITH_PAT' && s.with_pat_option) {
      text = 'patcc was started with --with-pat, which goes before this setting: Pat is started with patcc.';
    }
    note(el, text);
  }
  settings.loaded = true;
}

async function loadSettings() {
  if (settings.busy) return;
  Object.assign(settings, { busy: 'Reading…', error: '', done: '', loaded: false });
  render();
  try {
    fillSettings(await get('/api/settings'));
  } catch (error) {
    settings.error = error.message;
  }
  settings.busy = '';
  render();
}

async function saveSettings() {
  const f = settingsFields();
  settings.done = '';
  const body = {
    pat_addr: f.pat_addr.value,
    pat_bin: f.pat_bin.value,
    hamlib_dir: f.hamlib_dir.value,
    with_pat: f.with_pat.checked,
    first_port: Number(f.first_port.value), // blank is 0, the default
  };
  // Those of the modems stay as they are when they are not sent.
  for (const name of ['xara_bin', 'xara_hf_addr', 'xara_fm_addr']) {
    if (f[name].value !== settings.read[name]) body[name] = f[name].value;
  }
  const port = Number(f.first_modem_port.value);
  if (port !== settings.read.first_modem_port) body.first_modem_port = port;
  const answer = await act(settings, 'Saving…', () => change('PUT', '/api/settings', body));
  if (answer) {
    fillSettings(answer);
    settings.done = 'Saved.';
    render();
  }
}

async function rescan() {
  settings.done = '';
  const found = await act(settings, 'Looking for Hamlib…', () => change('POST', '/api/hamlib/rescan'));
  if (found) {
    settings.done = `Using Hamlib ${found.version} in ${found.dir}.`;
    render();
  }
}

// findHamlib is the way out when Hamlib is missing and the settings are off.
async function findHamlib() {
  const dir = $('find-hamlib-dir').value.trim();
  await act(finder, 'Looking for Hamlib…', async () => {
    // Only a folder that the operator entered is stored.
    if (finder.edited) {
      const stored = await get('/api/settings');
      if (stored.hamlib_dir !== dir) await change('PUT', '/api/settings', { ...stored, hamlib_dir: dir });
      finder.edited = false;
    }
    return change('POST', '/api/hamlib/rescan');
  });
  if ($('settings').open) loadSettings();
}

// ---- Starting with the computer ----

const LEVELS = { login: 'at login', boot: 'at boot, with nobody logged in' };
const COUNTS_FROM = { login: 'next login', boot: 'next start of the computer' };

// startupNow says what the system has set up. After a change from this page it
// says too what that means for the patcc that runs.
function startupNow(v) {
  const switched = startup.switched === v.level;
  let text;
  if (v.level === 'off') {
    text = 'Now: off.';
    if (switched) text += ' This patcc goes on until it is stopped, and does not start by itself again.';
  } else {
    text = `Now: ${LEVELS[v.level]}`;
    if (v.differs.length === 0) text += ` · as it runs now: ${v.set_up}`;
    if (switched) text += `. It counts from the ${COUNTS_FROM[v.level]}; this patcc goes on as it is.`;
    else if (v.note) text += '.';
  }
  return v.note ? `${text} ${v.note}` : text;
}

// renderStartup shows the level that the system has, whatever was pressed. The
// service calls a level that it cannot read "off", which may be untrue: then the
// switch takes no press, and the page says that it does not know.
function renderStartup() {
  const v = startup.view;
  const free = v !== null && startup.busy === '';
  const on = v !== null && v.level !== 'off';
  $('startup-switch').disabled = !free || v.error !== '' || (v.refusal !== '' && !on);
  setAttr($('startup-switch'), 'aria-checked', String(on));
  const box = $('startup-boot');
  box.disabled = !free || !on || v.refusal !== '' || v.boot_refusal !== '';
  box.checked = on && v.level === 'boot';
  note($('startup-boot-note'), v && v.boot_refusal);
  note($('startup-now'), v && !v.error && startupNow(v));
  note($('startup-refusal'), v && v.refusal);

  const differs = v ? v.differs : [];
  show($('startup-differs'), differs.length > 0);
  const list = $('startup-differences');
  if (list.children.length !== differs.length) list.replaceChildren(...differs.map(() => document.createElement('li')));
  differs.forEach((text, i) => setText(list.children[i], text));
  $('startup-again').disabled = !free || v.refusal !== '';

  const step = v && startup.wanted ? v.steps[startup.wanted] : { command: '', why: '' };
  show($('startup-command'), step.command !== '');
  setText($('startup-why'), step.why);
  if ($('startup-line').textContent !== step.command) setText($('startup-copied'), '');
  setText($('startup-line'), step.command);

  note($('startup-busy'), startup.busy || (v === null && startup.asking ? 'Reading…' : ''));
  // The switch and the box are described by this text, so it goes when it is hidden.
  setText($('startup-unread'), v && v.error ? `What is set up could not be read: ${v.error}` : '');
  show($('startup-unknown'), v !== null && v.error !== '');
  $('startup-off').disabled = !free;
  note($('startup-error'), startup.error || startup.unanswered);
}

// takeStartup keeps what the service says. A command is shown until there is
// none for that level any more; one that is run leads there.
function takeStartup(v) {
  startup.view = v;
  if (v.level !== startup.switched) startup.switched = '';
  if (startup.wanted && !v.error && !v.steps[startup.wanted].command) startup.wanted = '';
}

// askStartup reads the level from the system, which may be slow to answer.
async function askStartup() {
  const asked = ++startup.asked;
  startup.asking = true;
  render();
  try {
    const v = await request('GET', '/api/startup', undefined, ACTION_PATIENCE);
    if (asked !== startup.asked) return;
    startup.unanswered = '';
    takeStartup(v);
  } catch (error) {
    if (asked !== startup.asked) return;
    startup.unanswered = error.message;
  }
  startup.asking = false;
  render();
}

// openStartup forgets what an earlier visit to the section left, the level too:
// it may have changed since, so the switch takes no press until it is read.
function openStartup() {
  if (startup.busy) return;
  Object.assign(startup, { view: null, error: '', unanswered: '', wanted: '', switched: '' });
  askStartup();
}

// setStartup leads to a level. If that takes a command, it is shown and nothing
// is sent.
async function setStartup(level) {
  if (startup.busy || !startup.view) return;
  const focused = document.activeElement;
  startup.switched = '';
  startup.wanted = startup.view.steps[level].command ? level : '';
  if (startup.wanted) {
    startup.error = '';
  } else {
    startup.asked++; // a question under way is older than this
    startup.asking = false;
    await act(startup, level === 'off' ? 'Switching off…' : 'Setting it up…', async () => {
      let v;
      try {
        v = await change('POST', '/api/startup', { level });
      } catch (error) {
        if (error.code !== 'needs_command') throw error;
        startup.wanted = level; // since the page last asked; the next answer has it
        return {};
      }
      if (v.steps[level].command) startup.wanted = level;
      else if (!v.error) startup.switched = v.level;
      takeStartup(v);
      return v;
    });
  }
  await askStartup();
  // What is disabled for the time of the action loses the keyboard. Safari still
  // names a button that was just hidden.
  if (![document.body, focused].includes(document.activeElement)) return;
  (focused.disabled || focused.closest('[hidden]') ? $('startup-switch') : focused).focus();
}

// copyStartup copies the command. A page that was opened by plain http from
// another computer has no clipboard, so there the text is selected and copied
// in the old way; what is selected can be copied by hand if that fails too.
async function copyStartup() {
  const line = $('startup-line');
  let copied = false;
  try {
    await navigator.clipboard.writeText(line.textContent);
    copied = true;
  } catch {
    getSelection().selectAllChildren(line);
    try {
      copied = document.execCommand('copy');
    } catch {
      // It stays selected.
    }
  }
  setText($('startup-copied'), copied ? 'Copied.' : 'Selected; copy it with the keyboard.');
}

function startStartup() {
  $('startup-switch').addEventListener('click', () => setStartup(startup.view.level === 'off' ? 'login' : 'off'));
  $('startup-boot').addEventListener('change', (event) => setStartup(event.target.checked ? 'boot' : 'login'));
  $('startup-again').addEventListener('click', () => setStartup(startup.view.level));
  $('startup-off').addEventListener('click', () => setStartup('off'));
  $('startup-copy').addEventListener('click', copyStartup);
}

// ---- About ----

let listed = null; // the components and their folder that the About box shows

// componentItem is one carried component and, further in, those inside it, as
// "patcc components" names them. A source is text: the page links to no host.
function componentItem(c, all) {
  const item = document.createElement('li');
  const name = document.createElement('strong');
  name.textContent = `${c.name} ${c.version}`;
  item.append(name, c.note ? `, ${c.note}` : '');
  const lines = [`built from: ${c.from}`];
  if (c.built_by) lines.push(`built by: ${c.built_by}`);
  lines.push(`licence: ${c.licence}`, `source: ${c.source}`);
  for (const text of lines) {
    const line = document.createElement('div');
    line.textContent = text;
    item.append(line);
  }
  const inside = all.filter((part) => part.inside === c.id);
  if (inside.length > 0) {
    const list = document.createElement('ul');
    list.append(...inside.map((part) => componentItem(part, all)));
    item.append(list);
  }
  return item;
}

function renderAbout() {
  const all = state.components;
  const dir = state.carried_dir;
  const text = JSON.stringify([all, dir]);
  if (text === listed) return;
  listed = text;
  const list = document.createElement(all.length > 0 ? 'ul' : 'p');
  if (all.length > 0) {
    list.className = 'list-unstyled';
    list.append(...all.filter((c) => !c.inside).map((c) => componentItem(c, all)));
  } else {
    list.textContent = 'This patcc carries no third-party programs.';
  }
  $('about-components').replaceChildren(list);
  if (dir) {
    const line = document.createElement('p');
    line.textContent = `patcc unpacks them into ${dir}`;
    $('about-components').append(line);
  }
}

// ---- The menu ----

function setMenuOpen(open) {
  $('action').classList.toggle('open', open);
  setAttr($('action-toggle'), 'aria-expanded', String(open));
}

// setBarOpen opens and closes the bar's entries on a narrow screen, where the
// button with the three lines stands for them.
function setBarOpen(open) {
  $('menu').classList.toggle('in', open);
  $('menu-toggle').classList.toggle('collapsed', !open);
  setAttr($('menu-toggle'), 'aria-expanded', String(open));
}

const menuItems = () => [...$('action-menu').querySelectorAll('li:not(.disabled) > a')];

// menuKey moves through the open menu with the arrow keys and closes it with
// Escape.
function menuKey(event) {
  const open = $('action').classList.contains('open');
  if (event.key === 'Escape' && open) {
    setMenuOpen(false);
    $('action-toggle').focus();
    return;
  }
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
  event.preventDefault();
  if (!open) setMenuOpen(true);
  const items = menuItems();
  if (items.length === 0) return;
  const step = event.key === 'ArrowDown' ? 1 : -1;
  const at = items.indexOf(document.activeElement);
  items[at < 0 ? (step > 0 ? 0 : items.length - 1) : (at + step + items.length) % items.length].focus();
}

// onItem gives an entry of the Action menu what to do when it is chosen.
function onItem(id, action) {
  $(id).addEventListener('click', (event) => {
    event.preventDefault();
    if ($(id).parentElement.classList.contains('disabled')) return;
    setMenuOpen(false);
    setBarOpen(false);
    action();
  });
}

function startMenu() {
  $('action-toggle').addEventListener('click', (event) => {
    event.preventDefault();
    setMenuOpen(!$('action').classList.contains('open'));
  });
  $('action').addEventListener('keydown', menuKey);
  document.addEventListener('click', (event) => {
    if (!$('action').contains(event.target)) setMenuOpen(false);
  });
  $('menu-toggle').addEventListener('click', () => setBarOpen(!$('menu').classList.contains('in')));
  $('pat-link').addEventListener('click', () => setBarOpen(false));

  const patAction = (doing, path) => () => act(pat, doing, () => change('POST', path));
  const apply = patAction('Applying…', '/api/pat/apply');
  onItem('pat-start', patAction('Starting Pat…', '/api/pat/start'));
  onItem('pat-stop', patAction('Stopping Pat…', '/api/pat/stop'));
  onItem('pat-apply', apply);
  $('pat-apply-now').addEventListener('click', apply);
  onItem('menu-add', () => {
    openAdd();
    $('add').scrollIntoView({ block: 'nearest' });
  });
  // What the answer says is kept before the page asks for the state again:
  // by then patcc may be gone.
  onItem('menu-stop', () => act(pat, 'Stopping patcc…', async () => {
    const answer = await change('POST', '/api/stop');
    if (answer !== CANCELLED && answer && answer.start) {
      stopped = { at: new Date().toLocaleTimeString(), start: answer.start, gone: false };
    }
    return answer;
  }));
  onItem('menu-settings', () => {
    $('settings').open = true;
    $('settings').scrollIntoView();
  });
  onItem('menu-about', () => {
    $('about').showModal();
    $('about').scrollTop = 0; // it may have been closed scrolled to its end
  });
  for (const id of ['about-ok', 'about-x']) $(id).addEventListener('click', () => $('about').close());
}

// ---- Start ----

function start() {
  told.load();
  $('confirm-yes').addEventListener('click', (event) => answerQuestion(event, 'yes'));
  $('confirm-no').addEventListener('click', (event) => answerQuestion(event, 'no'));

  startMenu();
  $('add-open').addEventListener('click', openAdd);
  $('binding-add-open').addEventListener('click', openAddBinding);
  $('settings').addEventListener('toggle', () => {
    if (!$('settings').open) return;
    loadSettings();
    openStartup();
  });
  startStartup();
  $('settings-form').addEventListener('submit', (event) => {
    event.preventDefault();
    saveSettings();
  });
  $('hamlib-rescan').addEventListener('click', rescan);
  $('find-hamlib-dir').addEventListener('input', () => { finder.edited = true; });
  $('find-hamlib').addEventListener('submit', (event) => {
    event.preventDefault();
    findHamlib();
  });

  const poll = async () => {
    try {
      await (current || question());
    } finally {
      setTimeout(poll, POLL);
    }
  };
  poll();
}

// bindings.js, which is read after this file, has its part of the page: nothing
// may be drawn before it is there.
document.addEventListener('DOMContentLoaded', start);
