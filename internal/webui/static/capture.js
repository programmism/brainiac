// Capture: add an entity or a relationship from the browser (#491). Everything
// here writes, so every form sits behind the write gate and the token.

function captureForms() {
  const gate = writeGate();
  $('capture-forms').classList.toggle('hidden', gate !== '');
  $('capture-gate').innerHTML = gate;
}

function captureFields(ids) {
  const out = {};
  for (const id of ids) out[id] = $('capture-' + id).value.trim();
  return out;
}

function captureClear(ids) {
  for (const id of ids) $('capture-' + id).value = '';
}

const entityFields = ['name', 'type', 'project', 'summary', 'aliases'];

// The last remember result, so a fold button can name its candidate by index.
// A name never goes into an inline handler: the browser decodes the attribute
// before it parses the JS, so escaping there would not hold.
let lastRemember = null;

// doRemember stores the entity and then reports what the memory already had:
// a match, or near-names the person has to answer for.
async function doRemember() {
  const f = captureFields(entityFields);
  const out = $('remember-result');
  if (!f.name) { out.innerHTML = '<div class="help">A name is required.</div>'; return; }
  if (busy('remember-button', true)) return;      // one click, one write
  out.innerHTML = '<div class="help">saving…</div>';
  try {
    const res = await post('/api/remember', {
      canonical_name: f.name, type: f.type, project: f.project, summary: f.summary,
      aliases: f.aliases ? f.aliases.split(',').map(a => a.trim()).filter(Boolean) : [],
    });
    lastRemember = { res, name: f.name };
    out.innerHTML = rememberReport(lastRemember);
    if (res.created) captureClear(entityFields);
  } catch (e) {
    out.innerHTML = `<div class="empty">error: ${esc(e.message)}</div>`;
  } finally {
    busy('remember-button', false);
  }
}

// busy disables a button for the length of a write and reports whether one was
// already running, so a double-click cannot record the same claim twice.
function busy(id, on) {
  const b = $(id);
  if (on && b.disabled) return true;
  b.disabled = on;
  return false;
}

function rememberReport({ res, name }) {
  const head = res.created
    ? `<div class="card">Stored <a href="#node/${esc(res.node_id)}" class="name">${esc(res.canonical_name)}</a>.</div>`
    : `<div class="card">The memory already had <a href="#node/${esc(res.node_id)}" class="name">${esc(res.canonical_name)}</a> — nothing was duplicated.</div>`;
  if (!res.duplicates || !res.duplicates.length) return head;
  // Every candidate shares the new entity's scope — the core dedups within one
  // scope only — so folding one into the other is always a legal merge.
  const rows = res.duplicates.map((d, i) =>
    `<div class="edge"><a href="#node/${esc(d.node_id)}" class="name">${esc(d.canonical_name)}</a> ` +
    `${scopeBadge(d.scope)} <span class="meta">${esc(d.reason)}${d.distance ? ' · ' + d.distance.toFixed(2) : ''}</span> ` +
    `<button onclick="foldInto(${i})">same thing — fold « ${esc(name)} » into this</button></div>`
  ).join('');
  return head + `<div class="card"><div class="meta">the memory may already know this entity — your call, nothing was merged</div>${rows}</div>`;
}

// foldInto answers a duplicate flag by merging the entity just stored into the
// one that was already there. Reversible, like every merge.
async function foldInto(index) {
  const out = $('remember-result');
  if (!lastRemember) return;
  const keep = lastRemember.res.duplicates[index];
  try {
    await post('/api/merge', { Keep: keep.node_id, Drop: lastRemember.res.node_id });
    out.innerHTML = `<div class="card">Folded into <a href="#node/${esc(keep.node_id)}" class="name">${esc(keep.canonical_name)}</a>; the aliases were kept.</div>`;
    lastRemember = null;
    captureClear(entityFields);
  } catch (e) {
    out.innerHTML = `<div class="empty">error: ${esc(e.message)}</div>`;
  }
}

const linkFields = ['from', 'relation', 'to', 'why', 'linkproject', 'source', 'author'];

// doLink records a relationship. The why is required here, not decoration: an
// edge nobody explained is the one nobody can check later.
async function doLink() {
  const f = captureFields(linkFields);
  const out = $('link-result');
  if (!f.from || !f.relation || !f.to) { out.innerHTML = '<div class="help">From, relationship and to are required.</div>'; return; }
  if (!f.why) { out.innerHTML = '<div class="help">Say why — a relationship without its reason is not worth storing.</div>'; return; }
  if (busy('link-button', true)) return;
  out.innerHTML = '<div class="help">saving…</div>';
  try {
    const res = await post('/api/link', {
      from: f.from, type: f.relation, to: f.to, why: f.why,
      project: f.linkproject, source_uri: f.source, author: f.author,
    });
    out.innerHTML = `<div class="card">Linked ${esc(f.from)} <span class="meta">${esc(res.type)}</span> ${esc(f.to)}. ` +
      `${await nodeLink(f.from, f.linkproject)}</div>`;
    captureClear(['from', 'relation', 'to', 'why', 'source']);
  } catch (e) {
    out.innerHTML = `<div class="empty">error: ${esc(e.message)}</div>`;
  } finally {
    busy('link-button', false);
  }
}

// nodeLink resolves a name to its entity page, so the person can check what
// they just wrote. A miss costs nothing: the sentence stands without it.
async function nodeLink(name, project) {
  try {
    const q = new URLSearchParams({ name });
    if (project) q.set('project', project);
    const det = await getJSON('/api/node?' + q.toString());
    return `<a href="#node/${esc(det.node.id)}" class="name">open ${esc(det.node.canonical_name)}</a>`;
  } catch { return ''; }
}
