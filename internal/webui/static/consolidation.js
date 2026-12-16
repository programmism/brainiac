// Display the ranked consolidation sections and their shared page controls.

const consolidationLimit = 5;
let consolidationOffset = 0;
let consolidationRequest = 0;

async function doConsolidate(offset = 0) {
  const request = ++consolidationRequest;
  const box = $('consolidate-results');
  const previous = $('consolidate-previous');
  const next = $('consolidate-next');
  const status = $('consolidate-status');
  status.textContent = 'Loading…';
  previous.disabled = next.disabled = true;
  box.innerHTML = '';
  try {
    const report = await getJSON(`/api/consolidate?limit=${consolidationLimit}&offset=${offset}`);
    if (request !== consolidationRequest) return;
    const longestSection = Math.max(0, ...Object.values(report.counts));
    if (offset > 0 && offset >= longestSection) {
      const lastOffset = Math.floor(Math.max(0, longestSection - 1) / report.limit) * report.limit;
      return doConsolidate(lastOffset);
    }
    consolidationOffset = report.offset;
    previous.disabled = report.offset === 0;
    previous.onclick = () => doConsolidate(Math.max(0, report.offset - report.limit));
    next.disabled = report.next_offset === undefined;
    next.onclick = () => doConsolidate(report.next_offset);
    status.textContent = longestSection
      ? `Page ${1 + Math.floor(report.offset / report.limit)} of ${Math.ceil(longestSection / report.limit)}`
      : 'Nothing to review';
    box.innerHTML = renderConsolidation(report);
  } catch (e) {
    if (request === consolidationRequest) status.textContent = `Could not load queue: ${e.message}`;
  }
}

function renderConsolidation(report) {
  const gate = writeGate();
  const disabled = gate ? ' disabled' : '';
  const edge = (e, canRetire) => {
    const from = report.endpoint_names?.[e.from_id] || e.from_id;
    const to = report.endpoint_names?.[e.to_id] || e.to_id;
    const checked = (e.last_confirmed_at || e.created_at).slice(0, 10);
    const checkedLabel = e.last_confirmed_at ? 'Last confirmed' : 'Recorded';
    const retire = canRetire ? ` <button${disabled} onclick="reviewConsolidationEdge('${e.id}','retire')">Retire</button>` : '';
    return `<div class="edge"><span class="name">${esc(from)}</span> —${esc(e.type)}→ ${esc(to)}` +
      ` <span class="meta">${checkedLabel} ${esc(checked)}${e.source_uri ? ` · ${esc(e.source_uri)}` : ''}</span>` +
      ` <button${disabled} onclick="reviewConsolidationEdge('${e.id}','confirm')">Confirm</button>${retire}</div>`;
  };

  const sections = [
    ['stale', 'Flagged edges', 'Edges flagged for verification. Confirm the relationship if it still holds.', e => edge(e, false)],
    ['merge_groups', 'Merge candidates', 'Likely duplicates in the same scope. Merge only when they represent the same entity.', group => {
      const keep = group[0];
      const names = group.map(n => esc(n.canonical_name)).join(' ↔ ');
      const buttons = group.slice(1).map(n =>
        `<button${disabled} onclick="mergeConsolidationNodes('${keep.id}','${n.id}')">Merge « ${esc(n.canonical_name)} » into « ${esc(keep.canonical_name)} »</button>`
      ).join(' ');
      return `<div class="edge">${names}<div class="row" style="margin-top:8px">${buttons}</div></div>`;
    }],
    ['cross_scope_duplicates', 'Cross-scope duplicates', 'Possible duplicates across scopes. Review their scopes before changing anything.', g => {
      const names = g.nodes.map(n => esc(n.name) + ' ' + scopeBadge(n.scope || 'global'));
      return '<div class="edge">' + names.join(' ↔ ') + '</div>';
    }],
    ['conflicts', 'Conflicts', 'Either an edge that states a disagreement, or a one-target relationship with two targets. For the latter, keep the correct one to retire the other.', c => {
      // An asserted conflict is one edge: there is no losing side to keep, and
      // retiring it would discard the statement rather than resolve it.
      if (!c.edge_b) {
        return `<div class="edge"><span class="name">${esc(c.from)}</span> —${esc(c.type)}→ ${esc(c.to_a)}` +
          ` <span class="meta">stated outright — resolve the two entities, not this edge</span></div>`;
      }
      return `<div class="edge"><span class="name">${esc(c.from)}</span> —${esc(c.type)}→ ${esc(c.to_a)} <span class="meta">vs</span> ${esc(c.to_b)}` +
        ` <button${disabled} onclick="reviewConsolidationEdge('${c.edge_b}','retire')">Keep « ${esc(c.to_a)} »</button>` +
        ` <button${disabled} onclick="reviewConsolidationEdge('${c.edge_a}','retire')">Keep « ${esc(c.to_b)} »</button></div>`;
    }],
    ['splits', 'Split candidates', 'Check whether the entity represents several things. Route its edges with kb split.', s =>
      `<div class="edge"><span class="name">${esc(s.node.canonical_name)}</span> <code>${esc(s.node.id)}</code></div>`],
    ['aging', 'Faded relationships', 'Freshness has fallen below the review mark: a decision keeps its freshness far longer than an observation, and each restatement stretches it.', e =>
      `<div class="freshness"><span class="meta">${e.freshness.toFixed(2)}</span></div>` + edge(e, true)],
    ['orphans', 'Orphan nodes', 'Entities without current relationships.', n =>
      `<div class="edge"><span class="name">${esc(n.canonical_name)}</span> <span class="meta">${esc(n.type)}</span></div>`],
    ['rollups', 'Rollup candidates', 'Entities with enough relationships for a current-state summary.', r =>
      `<div class="edge"><span class="name">${esc(r.name)}</span> <span class="meta">${r.edge_count} edges</span></div>`],
  ];

  const content = sections.map(([key, title, help, render]) => {
    const items = report[key] || [];
    if (items.length === 0) return '';
    const range = `${report.offset + 1}–${report.offset + items.length} of ${report.counts[key]}`;
    return `<h3>${title} <span class="meta">${range}</span></h3><div class="help">${help}</div>` +
      `<div class="card">${items.map(render).join('')}</div>`;
  }).join('');
  return content ? gate + content : '';
}

async function mergeConsolidationNodes(keep, drop) {
  try {
    await post('/api/merge', { Keep: keep, Drop: drop });
    await doConsolidate(consolidationOffset);
  } catch (e) { alert('Merge failed: ' + e.message); }
}

async function reviewConsolidationEdge(id, action) {
  try {
    await post(`/api/edges/${encodeURIComponent(id)}/${action}`);
    await doConsolidate(consolidationOffset);
  } catch (e) { alert(`${action} failed: ${e.message}`); }
}
