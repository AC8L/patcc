// The section "Modem to Radio Bindings" of patcc's page. It is read after app.js
// and is part of the same page: it uses that file's helpers, and app.js draws it
// with everything else.
'use strict';

const MODES = { varahf: 'VARA HF', varafm: 'VARA FM' };
const BUSY_STATES = ['starting', 'running', 'stopping'];

const bindingKey = (mode, radio) => `${mode}|${radio}`;
const bindingPath = (b, action = '') =>
  `/api/bindings/${b.modem}/${b.mode}/${encodeURIComponent(b.radio)}${action}`;

const entryRows = new Map(); // by the mode
const bindingRows = new Map(); // by mode and radio
const addBinding = scope();

// setOptions fills a select with [value, text, disabled] choices. It writes only
// when they differ, and keeps what is chosen if that is still among them.
function setOptions(select, choices) {
  const key = JSON.stringify(choices);
  if (select.dataset.choices === key) return;
  select.dataset.choices = key;
  const chosen = select.value;
  select.replaceChildren(...choices.map(([value, text, disabled]) => {
    const option = document.createElement('option');
    option.value = value;
    option.textContent = text;
    option.disabled = Boolean(disabled);
    return option;
  }));
  if (choices.some(([value, , disabled]) => value === chosen && !disabled)) select.value = chosen;
}

// place keeps the rows of a list in the order of the items, makes those that are
// new and removes those that are gone.
function place(list, rows, items, key, make, draw) {
  const keys = new Set(items.map(key));
  for (const [k, row] of rows) {
    if (keys.has(k)) continue;
    row.gone = true;
    row.el.remove();
    rows.delete(k);
  }
  let before = null;
  for (const item of items) {
    let row = rows.get(key(item));
    if (!row) {
      row = make(item);
      rows.set(key(item), row);
    }
    const next = before ? before.nextElementSibling : list.firstElementChild;
    if (next !== row.el) list.insertBefore(row.el, next);
    before = row.el;
    draw(row, item);
  }
  show(list, items.length > 0);
}

// ---- The XARA in use ----

// renderXara writes the line for XARA into the box under the bar, and in the
// section says why no binding can be added.
function renderXara() {
  const x = state.xara;
  const line = $('xara-state');
  if (x.asking) {
    setText(line, 'XARA: asking…');
  } else if (x.available) {
    // Without a binding xara is not asked for its version.
    const name = ['XARA', x.version].filter(Boolean).join(' ');
    const carried = state.components.find((c) => c.id === 'xara');
    setText(line, x.carried
      ? [name, carried && carried.note, 'carried by patcc'].filter(Boolean).join(', ')
      : `${name} at ${x.path}`);
  }
  setClass(line, x.asking ? 'text-muted' : '');
  show(line, x.asking || x.available);
  const none = !x.available && !x.asking;
  show($('no-xara'), none);
  setText($('no-xara-reason'), x.error);
  // It is a fault only for somebody who has a binding.
  setClass($('no-xara-reason'), state.bindings.length > 0 ? 'text-danger' : 'text-muted');
  show($('xara-asking'), x.asking);
  show($('binding-add-open'), x.available);
  show($('no-bindings'), state.bindings.length === 0);
}

// ---- Pat's two entries ----

function renderPatEntries() {
  place($('pat-entries'), entryRows, state.pat_entries, (e) => e.mode, newEntryRow, renderEntryRow);
}

function newEntryRow(entry) {
  const el = clone('entry-row');
  const is = parts(el);
  // chosen is what the operator picked and has not set yet.
  const row = Object.assign(scope(), { el, is, mode: entry.mode, chosen: null, gone: false });
  is.choice.id = `entry-${entry.mode}`;
  is.label.htmlFor = is.choice.id;
  setText(is.label, `Pat's ${MODES[entry.mode]} uses`);
  is.choice.addEventListener('change', () => { row.chosen = is.choice.value; });
  el.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const body = { mode: row.mode, modem: 'xara', radio: is.choice.value };
    if (await act(row, 'Setting…', () => change('POST', '/api/pat/use', body))) {
      row.chosen = null;
      render();
    }
  });
  return row;
}

function renderEntryRow(row, entry) {
  const { is } = row;
  const mode = MODES[entry.mode];
  const bound = state.bindings.filter((b) => b.mode === entry.mode);
  setOptions(is.choice, [
    ...bound.map((b) => [b.radio, `XARA on ${b.radio}`]),
    ['', 'No radio'],
  ]);
  // What Pat holds, when that is a choice of the list, and else the first one.
  let held = bound.length > 0 ? bound[0].radio : '';
  if (entry.modem && (entry.radio || !entry.rig)) held = entry.radio;
  const chosen = row.chosen !== null && [...is.choice.options].some((o) => o.value === row.chosen);
  const value = chosen ? row.chosen : held;
  if (is.choice.value !== value) is.choice.value = value;

  let now = 'now in Pat: not known, as Pat is not reachable';
  if (state.pat.reachable) {
    now = `now in Pat: ${entry.addr || 'no address'}, ${entry.rig ? `rig ${entry.rig}` : 'no rig'}`;
    if (!entry.modem) now += ': not a modem of patcc';
    else if (entry.rig && !entry.radio) now += ': not a binding of patcc';
  }
  setText(is.now, now);
  note(is.conflict, entry.conflict.length > 0 &&
    `Pat's ${entry.conflict.join(' and ')} ${entry.conflict.length > 1 ? 'point' : 'points'} ` +
    `at the address of XARA for ${mode} as well. ` +
    "patcc refuses Pat's connects there until only one entry does; see Pat's Configure page.");
  note(is.listen, entry.listen_error && `patcc cannot listen for ${mode}: ${entry.listen_error}`);
  note(is.ptt, entry.ptt_ctrl &&
    `"PTT control" is ticked under ${mode} in Pat, so Pat will key the radio as well.`);
  show(is.owed, entry.owed);
  note(is.busy, row.busy);
  note(is.error, row.error);
  is.choice.disabled = row.busy !== '';
  is.set.disabled = row.busy !== '';
}

// ---- The bindings ----

function renderBindings() {
  place($('bindings-list'), bindingRows, state.bindings,
    (b) => bindingKey(b.mode, b.radio), newBindingRow, renderBindingRow);
}

// A blank drive is XARA's own, which is -5.
const driveText = (drive) => `drive ${drive || '-5'} dB`;

// clock is the time of day of a moment the service names.
const clock = (time) => new Date(time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

function describeBinding(b) {
  if (b.state === 'cannot start' || b.state === 'unusable') return ['✕', 'text-danger', b.state];
  if (b.state === 'running') {
    let text = b.session ? `in a session since ${clock(b.since)}` : 'running';
    if (b.pat_listening) text += ', Pat is listening';
    return ['●', 'text-success', text];
  }
  return ['○', 'text-muted', b.state]; // idle, starting, stopping
}

// xaraPage is the address of the running XARA's own page: on the host under
// which the browser reached this page, at the port the service names.
function xaraPage(port) {
  const url = new URL('/', location.href);
  url.protocol = 'http:';
  url.port = port.slice(port.lastIndexOf(':') + 1);
  return url.href;
}

function newBindingRow(binding) {
  const el = clone('binding-row');
  const is = parts(el);
  const row = Object.assign(scope(), {
    el,
    is,
    mark: el.querySelector('.rig-mark'),
    binding,
    open: false,
    form: null, // while it is being edited
    gone: false,
  });

  is.stop.addEventListener('click', () => {
    const { modem, mode } = row.binding;
    act(row, 'Stopping XARA…', () => change('POST', `/api/modems/${modem}/${mode}/stop`));
  });
  is.remove.addEventListener('click', () => {
    act(row, 'Removing…', () => change('DELETE', bindingPath(row.binding)));
  });
  is.open.addEventListener('click', () => {
    row.open = !row.open;
    setAttr(is.open, 'aria-expanded', String(row.open));
    show(is.more, row.open);
    if (row.open) askBinding(row);
  });

  const closeEdit = () => {
    row.form = null;
    is['edit-form'].replaceChildren();
    show(is['edit-form'], false);
  };
  is.edit.addEventListener('click', () => {
    if (row.form) {
      closeEdit();
      return;
    }
    row.form = new BindingForm(row.binding, async (input) => {
      const path = bindingPath(row.binding);
      if (!(await act(row, 'Saving…', () => change('PUT', path, input)))) return;
      closeEdit();
      render();
      askBinding(row);
    }, closeEdit);
    is['edit-form'].replaceChildren(row.form.el);
    show(is['edit-form'], true);
    render();
    row.form.focus();
  });
  return row;
}

function renderBindingRow(row, b) {
  row.binding = b;
  const { is } = row;
  const mode = MODES[b.mode];
  const locked = row.busy !== '';
  const [mark, color, text] = describeBinding(b);
  setText(row.mark, mark);
  setClass(row.mark, `rig-mark ${color}`);
  setText(is.mode, mode);
  setText(is.radio, b.radio);
  setText(is.device, b.capture_name);
  setText(is.drive, driveText(b.drive));
  setText(is.used, b.used_by_pat ? `Pat's ${mode}` : '');
  setText(is.state, text);
  setClass(is.state, color === 'text-success' ? '' : color);
  note(is.detail, b.detail);

  if (b.page) setAttr(is.page, 'href', xaraPage(b.page));
  show(is.page, b.page !== '');
  show(is.stop, BUSY_STATES.includes(b.state));

  setText(is['hint-text'], `Now choose it for Pat's ${mode} above, or choose ${b.radio} as the rig ` +
    `under ${mode} on Pat's Configure page.`);
  setLink(is['hint-link'], '/ui/config');
  show(is.hint, b.first_hint);

  // While the binding is edited, they stand in the form.
  note(is.busy, row.form ? '' : row.busy);
  note(is.error, row.form ? '' : row.error);
  for (const name of ['stop', 'edit', 'remove']) is[name].disabled = locked;
  if (row.form) row.form.render(locked, row.busy, row.error);

  setText(is.capture, `${b.capture_name} (${b.capture})`);
  setText(is.playback, `${b.playback_name} (${b.playback})`);
  setText(is['drive-all'], b.drive ? `${b.drive} dB` : "XARA's own, -5 dB");
  show(is['width-name'], b.mode === 'varafm');
  show(is.width, b.mode === 'varafm');
  setText(is.width, b.fm_width);
  setText(is.registered, b.registered ? 'Yes' : 'No');
  setText(is.extra, b.extra || 'None');
  show(is['peer-name'], b.session && b.peer !== '');
  show(is.peer, b.session && b.peer !== '');
  setText(is.peer, b.peer);
}

const openBindings = () => [...bindingRows.values()].filter((row) => row.open);

// askBinding gets what an open row shows beyond the state.
async function askBinding(row) {
  try {
    const details = await get(bindingPath(row.binding));
    setText(row.is.command, details.command.length > 0 ? quoted(details.command) : 'XARA has not run yet.');
    setLines(row.is.output, details.output, 'Nothing printed.');
  } catch {
    // The binding may be gone; the next state tells.
  }
}

// ---- The form of a binding ----

class BindingForm {
  // binding is the one to edit, or null for a new one. save gets what the
  // request is to hold.
  constructor(binding, save, cancel) {
    this.binding = binding;
    this.el = clone('binding-form');
    this.is = parts(this.el);
    this.devices = null; // as /api/audio names them
    this.listError = ''; // why there are none
    this.driveEdited = false;
    const prefix = `form${++forms}-`;
    for (const group of this.el.querySelectorAll('.form-group')) {
      const field = group.querySelector('.form-control');
      field.id = prefix + field.name;
      group.querySelector('label').htmlFor = field.id;
    }
    const f = this.fields = this.el.elements;
    f.drive.addEventListener('input', () => { this.driveEdited = true; });
    for (const field of [f.mode, f.radio]) field.addEventListener('change', () => this.renderChoices());
    this.is.cancel.addEventListener('click', cancel);
    this.el.addEventListener('submit', (event) => {
      event.preventDefault();
      save(this.input());
    });

    setText(this.is.save, binding ? 'Save' : 'Add');
    show(this.is['modem-group'], !binding);
    show(this.is['radio-group'], !binding);
    f.radio.required = !binding;
    if (binding) {
      f.mode.value = binding.mode;
      f.drive.value = binding.drive;
      f.fm_width.value = binding.fm_width || 'wide';
      f.registered.checked = binding.registered;
      f.extra.value = binding.extra;
    }
    this.renderChoices();
    this.renderDevices();
    this.loadDevices();
  }

  focus() {
    (this.binding ? this.fields.capture : this.fields.mode).focus();
  }

  async loadDevices() {
    try {
      this.devices = await get('/api/audio');
    } catch (error) {
      this.listError = `The sound devices cannot be listed: ${error.message}`;
      this.devices = { capture: [], playback: [] };
    }
    this.renderDevices();
    note(this.is.error, this.listError);
    // The list came from the program xara, which has told of itself with that.
    // Before the first binding nothing else asks it, and the drive depends on it.
    refresh();
  }

  // renderDevices fills both lists. A stored device stays chosen, also when the
  // list of now lacks it. It is called missing only if a list was read: one that
  // could not be says nothing about the devices.
  renderDevices() {
    for (const use of ['capture', 'playback']) {
      const select = this.fields[use];
      const list = this.devices ? this.devices[use] : [];
      const stored = this.binding ? this.binding[use] : '';
      // Two devices of one name are told apart by their ids.
      const twice = (name) => list.filter((d) => d.name === name).length > 1;
      const choices = list.map((d) => [d.id, twice(d.name) ? `${d.name} (${d.id})` : d.name]);
      if (stored && !list.some((d) => d.id === stored)) {
        const name = this.binding[`${use}_name`];
        choices.unshift([stored, this.devices && !this.listError ? `${name} (not present)` : name]);
      }
      let blank = this.devices ? 'Choose a sound device' : 'asking…';
      if (this.listError) blank = 'The sound devices could not be listed';
      if (!stored) choices.unshift(['', blank]);
      const first = select.options.length === 0 || select.value === '';
      setOptions(select, choices);
      if (first && stored) select.value = stored;
    }
  }

  // renderChoices fills the list of radios and writes what depends on the mode
  // and the radio.
  renderChoices() {
    const f = this.fields;
    const mode = f.mode.value;
    show(this.is['width-group'], mode === 'varafm');
    let radio = this.binding && this.binding.radio;
    if (!this.binding) {
      const free = state.radios.filter((r) =>
        !state.bindings.some((b) => b.mode === mode && b.radio === r.name));
      const choices = free.map((r) => [r.name, r.vfo ? `${r.name} (has a Default VFO)` : r.name, r.vfo !== '']);
      if (!free.some((r) => r.vfo === '')) choices.unshift(['', 'No radio to bind']);
      setOptions(f.radio, choices);
      const chosen = f.radio.selectedOptions[0];
      if (!chosen || chosen.disabled) f.radio.value = (free.find((r) => r.vfo === '') || { name: '' }).name;
      show(this.is.vfo, free.some((r) => r.vfo !== ''));
      radio = f.radio.value;
    }
    this.renderDrive(radio);
  }

  // renderDrive fills the drive of a new binding with the level at which the
  // chosen radio starts, until the operator types one, and says what it may be.
  renderDrive(name) {
    const radio = state.radios.find((r) => r.name === name);
    const { version, drive_max: knows } = state.xara;
    if (!this.binding && !this.driveEdited) {
      // A xara without --drive-max-db starts at its own level.
      const start = radio && knows ? radio.drive_start : '';
      if (this.fields.drive.value !== start) this.fields.drive.value = start;
    }
    let text = "Blank: XARA's own, -5.";
    if (radio && radio.drive_most > 0) {
      text += ` This radio may go up to ${radio.drive_most}.`;
      if (version && !knows) { // without a version it has not been asked yet
        text += ' The xara in use does not know --drive-max-db, so it cannot be driven above 0.';
      }
    } else if (radio) {
      text += ' This radio may not be driven above 0.';
    }
    setText(this.is['drive-note'], text);
  }

  // input is the body of the request: for a change, only what differs from the
  // binding as the form was filled from it.
  input() {
    const f = this.fields;
    const b = this.binding;
    const values = {
      capture: f.capture.value,
      playback: f.playback.value,
      drive: f.drive.value.trim(),
      registered: f.registered.checked,
      extra: f.extra.value.trim(),
    };
    if (f.mode.value === 'varafm') values.fm_width = f.fm_width.value;
    if (b) {
      return Object.fromEntries(Object.entries(values).filter(([name, value]) => value !== b[name]));
    }
    // A drive that is blank and that nobody typed in is left to the service; one
    // that the operator emptied means XARA's own.
    if (!values.drive && !this.driveEdited) delete values.drive;
    return { modem: 'xara', mode: f.mode.value, radio: f.radio.value, ...values };
  }

  render(locked, busy, error) {
    this.el.querySelector('fieldset').disabled = locked;
    note(this.is.busy, busy);
    note(this.is.error, error || this.listError);
    this.renderChoices();
  }
}

function renderAddBinding() {
  if (addBinding.form) addBinding.form.render(addBinding.busy !== '', addBinding.busy, addBinding.error);
}

function closeAddBinding() {
  addBinding.form = null;
  addBinding.error = '';
  show($('binding-add'), false);
  setAttr($('binding-add-open'), 'aria-expanded', 'false');
}

function openAddBinding() {
  if (!addBinding.form) {
    addBinding.form = new BindingForm(null, async (input) => {
      if (await act(addBinding, 'Adding…', () => change('POST', '/api/bindings', input))) closeAddBinding();
    }, closeAddBinding);
    $('binding-add').querySelector('.panel-body').replaceChildren(addBinding.form.el);
    show($('binding-add'), true);
    setAttr($('binding-add-open'), 'aria-expanded', 'true');
  }
  addBinding.form.focus();
}
