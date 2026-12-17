// Browse the entities, and open one: the reading surface for somebody who has
// no question to type yet (#490). Everything here reads; nothing writes.

const browsePageSize = 50;
let browseCursors = [''];   // one per page visited, so Previous is exact
let browsePage = 0;
let browseRequest = 0;

function browseQuery(cursor) {
  const p = new URLSearchParams({ limit: String(browsePageSize) });
  const q = $('browse-q').value.trim(), project = $('browse-project').value.trim(), type = $('browse-type').value.trim();
  if (q) p.set('q', q);
  if (project) p.set('project', project);
  if (type) p.set('type', type);
  if (cursor) p.set('cursor', cursor);
  return '/api/nodes?' + p.toString();
}

// doBrowse(undefined) restarts at the first page — what a changed filter means.
async function doBrowse(cursor) {
  const request = ++browseRequest;
  if (cursor === undefined) { browseCursors = ['']; browsePage = 0; cursor = ''; }
  const box = $('browse-results'), status = $('browse-status');
  const previous = $('browse-previous'), next = $('browse-next');
  previous.disabled = next.disabled = true;
  status.textContent = 'Loading…';
  try {
    const list = await getJSON(browseQuery(cursor));
    if (request !== browseRequest) return; // a later filter won
    const rows = list.nodes || [];
    box.innerHTML = rows.length ? rows.map(browseRow).join('') : '<div class="empty">no entities match</div>';
    status.textContent = rows.length ? `Page ${browsePage + 1} · ${rows.length} entities` : '';
    previous.disabled = browsePage === 0;
    previous.onclick = () => { browsePage--; doBrowse(browseCursors[browsePage]); };
    next.disabled = !list.next_cursor;
    next.onclick = () => {
      browsePage++;
      browseCursors[browsePage] = list.next_cursor;
      doBrowse(list.next_cursor);
    };
  } catch (e) {
    box.innerHTML = `<div class="empty">error: ${esc(e.message)}</div>`;
    status.textContent = '';
  }
}

function browseRow(n) {
  const scope = (n.discriminators && n.discriminators.project) ? 'project:' + n.discriminators.project : 'global';
  const type = n.type ? ` <span class="meta">[${esc(n.type)}]</span>` : '';
  const edges = `<span class="meta">${n.edge_count} edge(s)</span>`;
  const summary = n.summary ? `<div class="meta">${esc(n.summary)}</div>` : '';
  return `<div class="card"><div><a href="#node/${esc(n.id)}" class="name">${esc(n.canonical_name)}</a>${type} ${scopeBadge(scope)} ${edges}</div>${summary}</div>`;
}

// --- One entity -------------------------------------------------------------

const nodeEdgeCap = 50;        // what the API returns per entity
let nodeRequest = 0;
let nodeShowHistorical = false;
let nodeReturnTab = 'browse';   // the tab the entity page was opened from

// openNode shows the entity page. The id goes in the location hash, so a node
// can be linked to, reloaded and reached with the browser's own Back button.
async function openNode(id) {
  const request = ++nodeRequest;
  const active = document.querySelector('.tab.active');
  if (active) nodeReturnTab = active.dataset.tab;
  showOnly('node');
  if (location.hash !== '#node/' + id) location.hash = '#node/' + id;
  const box = $('node-detail');
  box.innerHTML = '<div class="empty">loading…</div>';
  try {
    const det = await getJSON('/api/node?id=' + encodeURIComponent(id));
    if (request !== nodeRequest) return; // a later entity won
    renderNode(det);
  } catch (e) {
    if (request === nodeRequest) box.innerHTML = `<div class="empty">error: ${esc(e.message)}</div>`;
  }
}

function renderNode(det) {
  const n = det.node;
  const scope = (n.discriminators && n.discriminators.project) ? 'project:' + n.discriminators.project : 'global';
  const head = [
    `<div class="card"><div><span class="name" style="font-size:16px">${esc(n.canonical_name)}</span>` +
    (n.type ? ` <span class="meta">[${esc(n.type)}]</span>` : '') + ` ${scopeBadge(scope)}</div>`,
    (n.aliases && n.aliases.length) ? `<div class="meta">aka: ${esc(n.aliases.join(', '))}</div>` : '',
    n.summary ? `<div style="margin-top:6px">${esc(n.summary)}</div>` : '',
    n.rollup ? `<div style="margin-top:6px">📋 ${esc(n.rollup)}</div>` : '',
    `<div class="meta" style="margin-top:6px">id ${esc(n.id)} · ${esc(n.status)}` +
    (det.trust === 'untrusted' ? ' · <span style="color:#e6b64c">untrusted: known only through untrusted content</span>' : '') +
    `</div></div>`,
  ].join('');

  const all = det.edges || [];
  const live = all.filter(e => e.Edge.status === 'current');
  const shown = nodeShowHistorical ? all : live;
  const out = shown.filter(e => e.Edge.from_id === n.id).map(e => edgeLine(e, e.ToName, e.Edge.to_id, '→'));
  const inc = shown.filter(e => e.Edge.to_id === n.id).map(e => edgeLine(e, e.FromName, e.Edge.from_id, '←'));
  const historyToggle = all.length > live.length
    ? `<label class="help"><input type="checkbox" ${nodeShowHistorical ? 'checked' : ''} onchange="toggleNodeHistory(this.checked)" /> show ${all.length - live.length} retired relationship(s)</label>`
    : '';
  // The API returns at most nodeEdgeCap relationships, so on a hub this page
  // shows fewer than the count the browse row gives.
  const capped = all.length >= nodeEdgeCap
    ? `<div class="help">showing the first ${nodeEdgeCap} relationships</div>` : '';

  $('node-detail').innerHTML = head +
    `<div class="card"><div class="meta">this entity relates to</div>${out.join('') || '<div class="empty">nothing yet</div>'}</div>` +
    `<div class="card"><div class="meta">related to this entity</div>${inc.join('') || '<div class="empty">nothing yet</div>'}</div>` +
    historyToggle + capped;
  $('node-status').textContent = `${live.length} current relationship(s)`;
  lastNode = det;
}

let lastNode = null;

function toggleNodeHistory(on) {
  nodeShowHistorical = on;
  if (lastNode) renderNode(lastNode);
}

function edgeLine(e, otherName, otherID, arrow) {
  const retired = e.Edge.status !== 'current' ? ' <span class="meta">(retired)</span>' : '';
  const stale = e.Edge.flagged_stale ? ' <span class="meta" style="color:#e6b64c">(verify)</span>' : '';
  const why = e.Edge.why ? `<div class="meta">${esc(e.Edge.why)}</div>` : '';
  const src = e.Edge.source_uri ? `<div class="meta">${esc(e.Edge.source_uri)}</div>` : '';
  return `<div class="edge">${arrow} <span class="meta">${esc(e.Edge.type)}</span> ` +
    `<a href="#node/${esc(otherID)}" class="name">${esc(otherName)}</a>${retired}${stale}${why}${src}</div>`;
}

// --- Routing ----------------------------------------------------------------

// showOnly hides every section but one. The entity page is not a tab: it is
// reached from a result, so no tab is marked active while it is open.
function showOnly(section) {
  for (const s of SECTIONS) $(s).classList.toggle('hidden', s !== section);
  if (section === 'node') document.querySelectorAll('.tab').forEach(x => x.classList.remove('active'));
}

let nodeShownID = '';

function routeFromHash() {
  const m = /^#node\/(.+)$/.exec(location.hash);
  if (!m) return;
  const id = decodeURIComponent(m[1]);
  // hashchange and popstate both fire for one fragment move; fetch once.
  if (id === nodeShownID && !$('node').classList.contains('hidden')) return;
  nodeShownID = id;
  openNode(id);
}

// showTab activates a tab by name, the same as clicking it.
function showTab(name) {
  const tab = document.querySelector(`.tab[data-tab="${name}"]`) || document.querySelector('.tab');
  if (tab) tab.onclick();
}

// leaveNode is the page's own Back. It does not call history.back(): somebody
// who opened a link to an entity directly has no history to go back to, and
// would be thrown out of the app.
function leaveNode() {
  if (location.hash.startsWith('#node/')) dropNodeRoute();
  showTab(nodeReturnTab);
}

// dropNodeRoute removes the entity from the URL and keeps the query string.
function dropNodeRoute() {
  nodeShownID = '';
  history.replaceState(null, '', location.pathname + location.search);
}

// The browser's own Back and Forward land here, which is why leaving the node
// route has to put a tab back on screen rather than leave an orphaned page.
// Both events are listened for because a same-document history move fires
// popstate, and only a fragment edit reliably fires hashchange.
for (const event of ['hashchange', 'popstate']) {
  window.addEventListener(event, () => {
    if (location.hash.startsWith('#node/')) routeFromHash();
    else if (!$('node').classList.contains('hidden')) showTab(nodeReturnTab);
  });
}
routeFromHash();
