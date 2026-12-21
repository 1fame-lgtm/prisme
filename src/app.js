'use strict';

// Cœur de la fenêtre : état reçu du processus principal, composants réutilisables, navigation, thème.

const App = {
  state: null,
  pages: {},
  order: [],
  current: null,
  api: window.prisme,
  listeners: [],
};

// ---------- DOM ----------

function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs ?? {})) {
    if (value === undefined || value === null || value === false) continue;
    if (key === 'class') el.className = value;
    else if (key === 'html') el.innerHTML = value;
    else if (key === 'text') el.textContent = value;
    else if (key.startsWith('on')) el.addEventListener(key.slice(2).toLowerCase(), value);
    else if (key === 'style' && typeof value === 'object') {
      // les variables CSS (--x) ne passent que par setProperty
      for (const [prop, v] of Object.entries(value)) {
        if (prop.startsWith('--')) el.style.setProperty(prop, v);
        else el.style[prop] = v;
      }
    }
    else el.setAttribute(key, value === true ? '' : value);
  }
  for (const child of children.flat()) {
    if (child === null || child === undefined || child === false) continue;
    el.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
  return el;
}

const icon = (name, cls) => h('span', { class: 'icon-wrap', html: Icons.svg(name, cls), style: { display: 'contents' } });

function throttle(fn, ms) {
  let last = 0;
  let timer = null;
  let pendingArgs = null;
  return (...args) => {
    pendingArgs = args;
    const now = Date.now();
    if (now - last >= ms) {
      last = now;
      fn(...pendingArgs);
      return;
    }
    clearTimeout(timer);
    timer = setTimeout(() => {
      last = Date.now();
      fn(...pendingArgs);
    }, ms - (now - last));
  };
}

function debounce(fn, ms) {
  let timer = null;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), ms);
  };
}

const formatBytes = (bytes) => {
  if (bytes >= 2 ** 30) return `${(bytes / 2 ** 30).toFixed(1).replace('.', ',')} Go`;
  if (bytes >= 2 ** 20) return `${Math.round(bytes / 2 ** 20)} Mo`;
  return `${Math.round(bytes / 1024)} Ko`;
};

// ---------- appels au processus principal ----------

async function call(name, ...args) {
  const result = await App.api[name](...args);
  if (result.state) setState(result.state);
  if (!result.ok) toast('error', result.error);
  return result;
}

const save = (patch) => call('set', patch);

// Icône d'une appli, demandée une seule fois par fenêtre.
const iconRequests = new Map();
function appIcon(exe) {
  if (!exe) return Promise.resolve(null);
  const key = exe.toLowerCase();
  if (!iconRequests.has(key)) iconRequests.set(key, App.api.fileIcon(exe).then((r) => (r.ok ? r.value : null), () => null));
  return iconRequests.get(key);
}

// ---------- composants ----------

const UI = {};

UI.switch = ({ on = false, onChange, big = false, title }) => {
  const el = h('button', { class: `switch${big ? ' big' : ''}${on ? ' on' : ''}`, role: 'switch', 'aria-checked': String(on), title });
  el.addEventListener('click', () => {
    const next = !el.classList.contains('on');
    el.set(next);
    onChange(next);
  });
  el.set = (value) => {
    el.classList.toggle('on', value);
    el.setAttribute('aria-checked', String(value));
  };
  return el;
};

/**
 * Curseur avec nom, note et valeur. La molette ne le fait jamais bouger (curseurs natifs de Chromium).
 * onInput : pendant le glissement (limité), onChange : au relâchement.
 */
UI.slider = ({ name, note, min, max, step = 1, value, format = (v) => String(v), onInput, onChange }) => {
  const valueEl = h('span', { class: 'slider-value' });
  const input = h('input', { type: 'range', min, max, step, value });
  const el = h('div', { class: 'slider' },
    h('div', { class: 'slider-top' }, h('span', { class: 'slider-name', text: name }), note ? h('span', { class: 'slider-note', text: note }) : null, valueEl),
    input);
  let dragging = false;
  const paint = () => {
    const v = Number(input.value);
    input.style.setProperty('--fill', `${((v - min) / (max - min)) * 100}%`);
    valueEl.textContent = format(v);
  };
  input.addEventListener('pointerdown', () => { dragging = true; });
  input.addEventListener('pointerup', () => { dragging = false; });
  input.addEventListener('input', () => {
    paint();
    onInput?.(Number(input.value));
  });
  input.addEventListener('change', () => {
    dragging = false;
    onChange?.(Number(input.value));
  });
  el.set = (v) => {
    if (dragging) return;
    input.value = v;
    paint();
  };
  el.setDisabled = (disabled) => el.classList.toggle('disabled', disabled);
  el.input = input;
  paint();
  return el;
};

UI.seg = (options, value, onChange, { full = false } = {}) => {
  const el = h('div', { class: `seg${full ? ' full' : ''}` });
  const buttons = options.map((o) => {
    const b = h('button', { text: o.label, title: o.title ?? o.label });
    b.addEventListener('click', () => {
      el.set(o.value);
      onChange(o.value);
    });
    b.dataset.value = String(o.value);
    el.append(b);
    return b;
  });
  el.set = (v) => buttons.forEach((b) => b.classList.toggle('active', b.dataset.value === String(v)));
  el.set(value);
  return el;
};

UI.select = (options, value, onChange) => {
  const el = h('select', { class: 'field' }, options.map((o) => h('option', { value: o.value, text: o.label })));
  el.value = value;
  el.addEventListener('change', () => onChange(el.value));
  el.set = (v) => {
    if (document.activeElement !== el) el.value = v;
  };
  return el;
};

// Jeu en plein écran exclusif : Windows n'y dessine aucune fenêtre (HUD, viseur).
UI.exclusiveBanner = () => {
  const el = h('div', { class: 'banner warn wrap' });
  el.hidden = true;
  let last = null;
  return {
    el,
    update(state) {
      const name = state.exclusiveGame || '';
      if (name === last) return;
      last = name;
      el.hidden = !name;
      if (!name) return;
      const how = /rocket league/i.test(name)
        ? 'Dans Rocket League : Réglages › Vidéo › Mode d\'affichage › Sans bordure (Borderless). Ça se change en jeu, sans relancer.'
        : 'Passe le jeu en plein écran fenêtré (sans bordure) dans ses réglages vidéo.';
      el.replaceChildren(h('span', { html: Icons.svg('alert') }),
        h('div', {}, h('b', { text: `${name} est en plein écran exclusif : Windows n'affiche rien par-dessus.` }), h('span', { class: 'faint', text: how })));
    },
  };
};

UI.card = (title, { icon: iconName, hint, actions = [] } = {}, ...body) => h('section', { class: 'card' },
  title ? h('div', { class: 'card-head' },
    iconName ? h('div', { class: 'icon-tile', html: Icons.svg(iconName, 'icon sm') }) : null,
    h('div', { style: { minWidth: 0, flex: 1 } }, h('h2', { text: title }), hint ? h('div', { class: 'hint', text: hint }) : null),
    ...actions) : null,
  ...body);

UI.row = (title, detail, control) => h('div', { class: 'row' },
  h('div', { class: 'label' }, h('b', { text: title }), detail ? h('span', { text: detail }) : null),
  control);

UI.head = (title, subtitle, ...actions) => {
  const sub = h('p', { text: subtitle });
  const el = h('header', { class: 'page-head' },
    h('div', { class: 'page-title' }, h('h1', { text: title }), sub),
    h('div', { class: 'page-actions' }, ...actions));
  el.setSubtitle = (text) => { sub.textContent = text; };
  return el;
};

UI.button = (label, { kind = '', iconName, onClick, small = false, title } = {}) => h('button', {
  class: `btn ${kind}${small ? ' small' : ''}${label ? '' : ' icon-only'}`,
  title: title ?? label,
  onclick: onClick,
  html: `${iconName ? Icons.svg(iconName, 'icon sm') : ''}${label ? `<span>${label}</span>` : ''}`,
});

function toast(tone, text) {
  const box = document.getElementById('toasts');
  const iconName = tone === 'error' ? 'alert' : tone === 'ok' ? 'check' : 'info';
  const el = h('div', { class: `toast ${tone}`, html: Icons.svg(iconName, 'icon sm') }, h('div', { text }));
  box.append(el);
  setTimeout(() => {
    el.classList.add('out');
    setTimeout(() => el.remove(), 300);
  }, tone === 'error' ? 6500 : 3500);
}

// Petit menu ancré sous un bouton ; se ferme au clic ailleurs.
function popover(anchor, items) {
  document.querySelector('.popover')?.remove();
  const rect = anchor.getBoundingClientRect();
  const el = h('div', { class: 'popover' });
  if (items.length === 0) el.append(h('div', { class: 'empty', text: 'Rien à afficher.' }));
  for (const item of items) {
    const b = h('button', { onclick: () => { el.remove(); item.onClick(); } },
      item.img ? h('img', { src: item.img, alt: '' }) : h('span', { html: Icons.svg(item.icon ?? 'chevron', 'icon sm'), style: { flex: 'none', display: 'grid' } }),
      h('span', { text: item.label }),
      item.tag ? h('span', { class: 'tag', text: item.tag, style: { flex: 'none' } }) : null);
    el.append(b);
  }
  document.body.append(el);
  const width = el.offsetWidth;
  el.style.left = `${Math.max(12, Math.min(window.innerWidth - width - 12, rect.right - width))}px`;
  el.style.top = `${Math.min(window.innerHeight - el.offsetHeight - 12, rect.bottom + 6)}px`;
  setTimeout(() => document.addEventListener('pointerdown', function close(e) {
    if (el.contains(e.target)) return;
    el.remove();
    document.removeEventListener('pointerdown', close);
  }), 0);
}

// ---------- écrans ----------

function monitorLabel(m) {
  const index = App.state.monitors.indexOf(m) + 1;
  return `Écran ${index}${m.primary ? ' (principal)' : ''}`;
}

function monitorOptions() {
  return App.state.monitors.map((m) => ({ value: m.id, label: monitorLabel(m), title: `${m.name} · ${m.current.width} × ${m.current.height}` }));
}

const selectedMonitor = () => App.state.monitors.find((m) => m.id === App.state.settings.selectedMonitor) ?? App.state.monitors[0];

/** Choix d'écran partagé par les pages Couleurs et Résolution. */
function monitorPicker() {
  const wrap = h('div', { style: { display: 'contents' } });
  let seg = null;
  wrap.update = () => {
    const ids = App.state.monitors.map((m) => m.id).join('|');
    if (!seg || seg.dataset.ids !== ids) {
      seg = UI.seg(monitorOptions(), App.state.settings.selectedMonitor, (id) => save({ selectedMonitor: id }));
      seg.dataset.ids = ids;
      wrap.replaceChildren(App.state.monitors.length > 1 ? seg : h('span', { class: 'tag', text: App.state.monitors[0]?.name ?? 'Écran' }));
    }
    seg.set(App.state.settings.selectedMonitor);
  };
  return wrap;
}

// ---------- thème ----------

let backdropMounted = null;

function applyTheme(theme, wallpaperUrl) {
  const root = document.documentElement;
  root.dataset.theme = theme.id;
  root.classList.toggle('no-motion', !theme.motion);
  const [a, b] = ThemeColors.accentPair(theme);
  root.style.setProperty('--accent', a);
  root.style.setProperty('--accent-2', b);
  root.style.setProperty('--glass', theme.glass);
  root.style.setProperty('--wallpaper', wallpaperUrl ? `url("${wallpaperUrl}")` : 'none');
  root.style.setProperty('--wallpaper-dim', theme.wallpaperDim);
  root.style.setProperty('--wallpaper-blur', `${theme.wallpaperBlur}px`);
  const key = `${theme.id}|${theme.motion}`;
  if (backdropMounted !== key) {
    backdropMounted = key;
    Backgrounds.mount(document.getElementById('bgCanvas'), theme.id, { motion: theme.motion });
  }
  Liquid.setTheme(theme.id);
}

// ---------- navigation ----------

function registerPage(page) {
  App.pages[page.id] = page;
  App.order.push(page.id);
}

function showPage(id) {
  const previous = App.current;
  if (previous && previous !== id) App.pages[previous]?.onHide?.();
  App.current = id;
  localStorage.setItem('page', id);
  for (const item of document.querySelectorAll('.nav-item')) item.classList.toggle('active', item.dataset.page === id);
  for (const page of document.querySelectorAll('.page')) page.classList.toggle('active', page.dataset.page === id);
  App.pages[id].onShow?.();
  Liquid.pageChanged();
}

function buildNav() {
  const groups = { jeu: document.getElementById('navJeu'), perf: document.getElementById('navPerf'), bas: document.getElementById('navBas') };
  const pagesEl = document.getElementById('pages');
  for (const id of App.order) {
    const page = App.pages[id];
    const item = h('button', { class: 'nav-item', 'data-page': id, onclick: () => showPage(id) },
      h('span', { html: Icons.svg(page.icon), style: { display: 'grid' } }),
      h('span', { text: page.title }),
      h('span', { class: 'nav-dot' }));
    page.navDot = item.querySelector('.nav-dot');
    groups[page.group].append(item);
    const root = h('section', { class: 'page', 'data-page': id });
    pagesEl.append(root);
    page.build(root);
  }
}

// ---------- état ----------

function setState(state) {
  App.state = state;
  applyTheme(state.settings.theme, state.settings.wallpaperUrl);
  for (const id of App.order) {
    const page = App.pages[id];
    page.update(state);
    if (page.navDot) page.navDot.classList.toggle('on', Boolean(page.isOn?.(state)));
  }
  updateStatusCard(state);
  showNotice(state.notice);
}

let lastNoticeAt = 0;
function showNotice(notice) {
  if (!notice || notice.at <= lastNoticeAt) return;
  lastNoticeAt = notice.at;
  toast(notice.tone ?? 'info', notice.text);
}

function updateStatusCard(state) {
  const title = document.getElementById('statusTitle');
  const sub = document.getElementById('statusSub');
  const tag = document.getElementById('statusTag');
  const monitor = selectedMonitor();
  const on = state.settings.color.enabled;
  const values = monitor && state.settings.color.monitors[monitor.id];
  const preset = Presets.COLOR_PRESETS.find((p) => p.id === (values?.preset ?? 'neutre'));
  tag.textContent = on ? 'ON' : 'OFF';
  tag.className = `tag ${on ? 'on' : ''}`;
  title.textContent = state.foreground ? state.foreground.name : (preset ? preset.name : 'Personnalisé');
  sub.textContent = state.foreground ? 'Jeu au premier plan' : (monitor ? `${monitorLabel(monitor)} · ${monitor.current.width} × ${monitor.current.height}` : '');
}

// ---------- démarrage ----------

async function start() {
  document.getElementById('winClose').addEventListener('click', () => App.api.close());
  document.getElementById('winMin').addEventListener('click', () => App.api.minimize());
  document.getElementById('winMax').addEventListener('click', () => App.api.maximize());
  App.api.onState(setState);
  App.api.onStats((stats) => App.listeners.forEach((fn) => fn(stats)));
  const result = await App.api.init();
  App.state = result.state;
  document.getElementById('version').textContent = `v${result.state.version}`;
  buildNav();
  setState(result.state);
  const last = localStorage.getItem('page');
  showPage(App.pages[last] ? last : App.order[0]);
}

window.addEventListener('DOMContentLoaded', () => {
  start().catch((error) => {
    console.error(error);
    toast('error', `Erreur au démarrage : ${error.message}`);
  });
});
