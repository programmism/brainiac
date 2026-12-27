// The Help section (#501): what the memory is and how to use it. The prose
// lives in /help/*.html so it stays ordinary text a person can edit, instead
// of a string inside this file. Everything here is static; nothing calls /api.

const HELP_PAGES = [
  ['overview', 'What this is'],
  ['writing', 'Putting things in'],
  ['reading', 'Getting things out'],
  ['repair', 'When it is wrong'],
  ['curation', 'The librarian'],
  ['time', 'Why a fact ages'],
  ['tabs', 'The tabs here'],
];

const helpCache = {};        // page -> html, fetched once per visit
let helpPage = HELP_PAGES[0][0];

function helpNav() {
  $('help-nav').innerHTML = HELP_PAGES.map(([id, label]) =>
    `<span class="help-link${id === helpPage ? ' active' : ''}" onclick="doHelp('${id}')">${label}</span>`
  ).join('');
}

// doHelp renders one page; with no argument it re-renders the current one, so
// choosing the tab brings the reader back where they left off.
async function doHelp(page) {
  if (page) helpPage = page;
  helpNav();
  const box = $('help-body');
  if (helpCache[helpPage]) { box.innerHTML = helpCache[helpPage]; box.scrollIntoView({ block: 'nearest' }); return; }
  box.innerHTML = '<div class="empty">loading…</div>';
  const wanted = helpPage;
  try {
    const r = await fetch('/help/' + wanted + '.html');
    if (!r.ok) throw new Error(r.statusText || ('HTTP ' + r.status));
    helpCache[wanted] = await r.text();
    if (wanted !== helpPage) return;   // a later click won
    box.innerHTML = helpCache[wanted];
  } catch (e) {
    if (wanted === helpPage) box.innerHTML = `<div class="empty">could not load this page: ${esc(e.message)}</div>`;
  }
}
