// Ares private app. Vanilla JS; every string from the network is set with textContent.
'use strict';
(() => {
  const $ = (id) => document.getElementById(id);
  const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
  let state = null;

  async function api(path, opts = {}) {
    const headers = Object.assign({ 'X-Ares': '1' }, opts.headers || {});
    const res = await fetch(path, Object.assign({ credentials: 'same-origin' }, opts, { headers }));
    const text = await res.text();
    let body = null;
    try { body = text ? JSON.parse(text) : null; } catch (_) { body = null; }
    if (!res.ok) throw new Error((body && body.error && body.error.message) || ('HTTP ' + res.status));
    return body;
  }
  const act = (name, args) => api('/api/action/' + name, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(args || {}) });

  let toastTimer;
  function toast(msg, err) {
    const t = $('toast'); t.textContent = msg; t.className = 'show' + (err ? ' err' : '');
    clearTimeout(toastTimer); toastTimer = setTimeout(() => { t.className = ''; }, 3500);
  }
  const guard = (fn) => async (...a) => { try { await fn(...a); } catch (e) { toast(e.message, true); } };

  const fmt = (s) => { if (!isFinite(s) || s < 0) s = 0; s = Math.floor(s); return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0'); };
  const credits = (cs) => (cs || []).map((c) => c.name + ' (' + c.role + ')').join(', ');

  // Appearance is local to this browser, never sent to indexes or artist hosts.
  const accents = { Iris: '#a99aff', Ocean: '#70c9ff', Peach: '#ffae91', Mint: '#74d9ac', Reset: '#a99aff' };
  function tint(hex, active = '') {
    if (!/^#[0-9a-f]{6}$/i.test(hex)) hex = accents.Iris;
    let l = 0;
    for (const [i, c] of [.2126, .7152, .0722].entries()) {
      const v = parseInt(hex.slice(1 + 2 * i, 3 + 2 * i), 16) / 255;
      l += c * (v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4);
    }
    const vars = document.documentElement.style;
    vars.setProperty('--tint', hex);
    vars.setProperty('--on-tint', l > .179 ? '#000' : '#fff');
    vars.setProperty('--tint-text', l >= .25 ? hex : '#e3dfff');
    $('custom-accent').value = hex;
    for (const b of $('accents').children) b.setAttribute('aria-pressed', String(active ? b.textContent === active && active !== 'Reset' : b.textContent !== 'Reset' && accents[b.textContent] === hex));
  }
  function storeAccent(hex, active) {
    try { if (active === 'Reset') localStorage.removeItem('ares-accent'); else localStorage.setItem('ares-accent', hex); } catch (_) {}
    tint(hex, active);
  }
  for (const [name, hex] of Object.entries(accents)) {
    const b = el('button', 'plain accent-choice', name); b.type = 'button';
    b.style.setProperty('--swatch', hex);
    b.addEventListener('click', () => storeAccent(hex, name)); $('accents').append(b);
  }
  let cachedAccent = null;
  try { cachedAccent = localStorage.getItem('ares-accent'); } catch (_) {}
  tint(cachedAccent || accents.Iris);
  $('custom-accent').addEventListener('input', (e) => storeAccent(e.target.value, 'custom'));

  // Tabs.
  function show(tab) {
    for (const b of $('tabs').children) b.setAttribute('aria-pressed', String(b.dataset.tab === tab));
    for (const v of document.querySelectorAll('.view')) v.hidden = v.id !== tab;
    if (tab === 'following') loadFollows();
    if (tab === 'library') loadLibrary();
    if (tab === 'studio') loadStudio();
    history.replaceState(null, '', '#' + tab);
  }
  $('tabs').addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) show(b.dataset.tab); });

  $('start-hosting').addEventListener('click', guard(async () => {
    if ($('tabs').querySelector('[data-tab="studio"]').hidden) {
      await act('ares.set', { mode: state.config.mode === 'index' ? 'both' : 'creator' });
      await loadSettings();
    }
    show('studio');
  }));

  // Player.
  const audio = $('audio');
  let current = null;
  function play(artist, track, title, name) {
    current = { artist, track };
    audio.src = '/api/play/' + encodeURIComponent(artist) + '/' + encodeURIComponent(track);
    $('now-title').textContent = title; $('now-sub').textContent = name;
    $('player').hidden = false;
    audio.play().catch((e) => toast('Could not play: ' + e.message, true));
    if ('mediaSession' in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({ title, artist: name, album: 'Ares' });
    }
    for (const it of document.querySelectorAll('.item[data-track]')) it.classList.toggle('playing', it.dataset.track === track);
  }
  $('pp').addEventListener('click', () => { if (audio.paused) audio.play(); else audio.pause(); });
  audio.addEventListener('play', () => { $('pp-play').toggleAttribute('hidden', true); $('pp-pause').toggleAttribute('hidden', false); $('pp').setAttribute('aria-label', 'Pause'); });
  audio.addEventListener('pause', () => { $('pp-play').toggleAttribute('hidden', false); $('pp-pause').toggleAttribute('hidden', true); $('pp').setAttribute('aria-label', 'Play'); });
  audio.addEventListener('timeupdate', () => {
    $('t-cur').textContent = fmt(audio.currentTime); $('t-dur').textContent = fmt(audio.duration);
    if (audio.duration && !seeking) $('seek').value = String(Math.round(1000 * audio.currentTime / audio.duration));
  });
  audio.addEventListener('error', async () => {
    if (!current) return;
    try { await fetch(audio.src, { headers: { Range: 'bytes=0-0' } }).then(async (r) => { if (!r.ok) { const b = await r.json(); throw new Error(b.error.message); } }); }
    catch (e) { toast(e.message, true); }
  });
  let seeking = false;
  $('seek').addEventListener('input', () => { seeking = true; });
  $('seek').addEventListener('change', () => { if (audio.duration) audio.currentTime = audio.duration * Number($('seek').value) / 1000; seeking = false; });
  if ('mediaSession' in navigator) {
    navigator.mediaSession.setActionHandler('play', () => audio.play());
    navigator.mediaSession.setActionHandler('pause', () => audio.pause());
    navigator.mediaSession.setActionHandler('seekto', (d) => { audio.currentTime = d.seekTime; });
  }

  // A track row: art, title, artist, play button, optional extra buttons.
  function trackRow(artist, name, t, artwork, extra) {
    const row = el('div', 'item'); row.dataset.track = t.id;
    const a = t.artwork || artwork;
    let art;
    if (a) { art = el('img', 'art'); art.alt = ''; art.loading = 'lazy'; art.src = '/api/art/' + artist + '/' + a.hash.replace('sha256:', ''); art.onerror = () => art.replaceWith(el('div', 'art')); }
    else art = el('div', 'art');
    const txt = el('div', 'txt');
    txt.append(el('div', 't1', t.title));
    const sub = [name]; if (t.duration_ms) sub.push(fmt(t.duration_ms / 1000)); if (t.credits && t.credits.length) sub.push(credits(t.credits));
    txt.append(el('div', 't2', sub.join(' · ')));
    const p = el('button', 'play primary'); p.setAttribute('aria-label', 'Play ' + t.title);
    p.innerHTML = '<svg viewBox="0 0 24 24" width="18" height="18" fill="currentColor" aria-hidden="true"><path d="M8 5v14l11-7z"/></svg>';
    p.addEventListener('click', () => play(artist, t.id, t.title, name));
    row.append(art, txt);
    for (const b of extra || []) row.append(b);
    row.append(p);
    if (current && current.track === t.id) row.classList.add('playing');
    return row;
  }
  function button(label, cls, fn) { const b = el('button', cls, label); b.addEventListener('click', guard(fn)); return b; }

  // Discover.
  let searchSerial = 0;
  $('search-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault();
    const q = $('q').value.trim(); if (!q) return;
    const box = $('results'); box.replaceChildren(el('p', 'hint', 'Searching…'));
    const serial = ++searchSerial;
    let r;
    try { r = await act('ares.search', { query: q }); } catch (err) {
      if (serial === searchSerial) box.replaceChildren(el('p', 'hint', err.message));
      return;
    }
    if (serial !== searchSerial) return;
    box.replaceChildren();
    if (!r.hits || !r.hits.length) box.append(el('p', 'empty-note', 'Nothing found.'));
    const hits = r.hits || [];
    let offset = 0;
    const more = button('Show more', 'plain', async () => appendPage());
    function appendPage() {
      more.remove();
    for (const h of hits.slice(offset, offset + 30)) {
      const extra = [];
      if (!h.following) extra.push(button('Follow', 'tinted', async () => { await act('ares.follow', { link: h.artist }); toast('Following ' + h.name); }));
      if (h.track) {
        extra.unshift(button('Save', 'ghost', async () => { await act('ares.save', { artist: h.artist, track: h.track.id }); toast('Saved'); }));
        box.append(trackRow(h.artist, h.name, h.track, h.artwork, extra));
      } else {
        const row = el('div', 'item'); const txt = el('div', 'txt');
        txt.append(el('div', 't1', h.name), el('div', 't2', 'Artist'));
        row.append(txt, ...extra);
        row.addEventListener('click', guard(async (ev) => { if (ev.target.closest('button')) return; await openLink(h.artist); }));
        box.append(row);
      }
    }
      offset += 30;
      if (offset < hits.length) box.append(more);
    }
    appendPage();
    const failures = Object.entries(r.errors || {});
    const errs = failures.length;
    if (errs) {
      const details = el('details', 'hint');
      details.append(el('summary', null, 'Index errors'));
      const list = el('ul');
      for (const [index, error] of failures) list.append(el('li', 'mono', index + ': ' + error));
      details.append(list); box.prepend(details);
    }
    $('discover-hint').textContent = (r.indexes ? 'Searched ' + r.indexes + (r.indexes === 1 ? ' index' : ' indexes') : 'No indexes: searching only what this device knows') +
      (errs ? ', ' + errs + ' could not be reached' : '') + '.';
  }));

  async function openLink(link) {
    const r = await act('ares.open', { link });
    const box = $('opened'); box.replaceChildren(artistBlock(r));
  }
  $('open-form').addEventListener('submit', guard(async (e) => { e.preventDefault(); const l = $('link').value.trim(); if (l) await openLink(l); }));

  function artistBlock(v) {
    const wrap = el('div', 'artist-block');
    const head = el('div', 'artist-head');
    if (!v.catalog) {
      head.append(el('h3', null, 'Withdrawn'));
      wrap.append(head, el('p', 'hint', 'The artist withdrew this catalog.'));
      return wrap;
    }
    head.append(el('h3', null, v.catalog.name));
    if (!v.following) head.append(button('Follow', 'tinted', async () => { await act('ares.follow', { link: v.artist }); toast('Following ' + v.catalog.name); }));
    wrap.append(head);
    if (v.catalog.bio) wrap.append(el('p', 'hint', v.catalog.bio));
    for (const t of v.catalog.tracks) {
      wrap.append(trackRow(v.artist, v.catalog.name, t, v.catalog.artwork, [button('Save', 'ghost', async () => { await act('ares.save', { artist: v.artist, track: t.id }); toast('Saved'); })]));
    }
    if (!v.catalog.tracks.length) wrap.append(el('p', 'hint', 'No tracks yet.'));
    wrap.append(el('p', 'hint mono', 'Artist key ' + v.artist));
    return wrap;
  }

  // Following.
  async function loadFollows() {
    const list = await act('ares.follows');
    const box = $('follows'); box.replaceChildren();
    if (!list.length) box.append(el('p', 'empty-note', 'Follow an artist from a link they shared. No account or contact needed.'));
    for (const f of list) {
      const b = artistBlock({ artist: f.artist, catalog: f.catalog, following: true });
      const head = b.querySelector('.artist-head');
      if (f.error) head.append(el('span', 'badge warn', 'Offline'));
      head.append(button('Unfollow', 'ghost', async () => { await act('ares.unfollow', { artist: f.artist }); loadFollows(); }));
      box.append(b);
    }
  }
  $('follow-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault(); const l = $('follow-link').value.trim(); if (!l) return;
    const f = await act('ares.follow', { link: l }); $('follow-link').value = ''; toast('Following ' + (f.name || 'artist')); loadFollows();
  }));
  $('refresh-all').addEventListener('click', guard(async () => { await act('ares.refresh', {}); await loadFollows(); toast('Up to date'); }));

  // Library.
  async function loadLibrary() {
    const list = await act('ares.library');
    const box = $('library-list'); box.replaceChildren();
    if (!list.length) box.append(el('p', 'empty-note', 'Saved tracks show up here.'));
    for (const it of list) {
      const rm = button('Remove', 'ghost', async () => { await act('ares.unsave', { artist: it.artist, track: it.track }); loadLibrary(); });
      if (it.available) box.append(trackRow(it.artist, it.name, it.track_record, null, [rm]));
      else { const row = el('div', 'item'); const txt = el('div', 'txt'); txt.append(el('div', 't1', it.title), el('div', 't2', it.name + ' · no longer published')); row.append(txt, rm); box.append(row); }
    }
  }

  // Studio.
  async function loadStudio() {
    state = await api('/api/state');
    const c = state.creator;
    $('p-name').value = c.name || ''; $('p-bio').value = c.bio || '';
    $('p-endpoints').value = (c.endpoints || []).join('\n');
    $('p-mirrors').value = (c.mirrors || []).join('\n'); $('p-discoverable').checked = !!c.discoverable;
    const pv = $('p-art-view'); pv.replaceChildren();
    if (c.artwork) { const i = el('img', 'art big'); i.alt = 'Artwork'; i.src = '/api/draft/' + c.artwork.hash.replace('sha256:', ''); pv.replaceWith(i); i.id = 'p-art-view'; }
    const box = $('tracks'); box.replaceChildren();
    if (!c.tracks.length) box.append(el('p', 'empty-note', 'Upload your first track.'));
    for (const t of c.tracks) box.append(trackEditor(t));
    const pub = state.status.published;
    $('pub-state').textContent = pub ? (pub.type === 'ares.withdrawal' ? 'Withdrawn (sequence ' + pub.seq + ').' :
      'Published: ' + pub.tracks + ' track' + (pub.tracks === 1 ? '' : 's') + (pub.discoverable ? ', listed in Discover' : ', not listed in Discover') + '. Changes above go live when you publish again.') :
      'Nothing published yet.';
    const links = $('links'); links.replaceChildren();
    for (const l of (state.links && state.links.links) || []) { const p = el('div', 'item share-link'); p.append(el('code', 'mono', l), button('Copy', 'plain', async () => { await navigator.clipboard.writeText(l); toast('Link copied'); })); links.append(p); }
  }
  function trackEditor(t) {
    const box = el('div', 'track-edit');
    const head = el('div', 'headrow');
    const title = el('strong', null, t.title);
    const vis = el('span', 'badge', t.visibility === 'published' ? 'Published' : 'Draft');
    const prev = button('Preview', 'ghost', async () => { audio.src = '/api/draft/' + t.media.hash.replace('sha256:', ''); $('now-title').textContent = t.title; $('now-sub').textContent = 'Preview'; $('player').hidden = false; await audio.play(); });
    head.append(title, vis, prev);
    const grid = el('div', 'grid');
    const mk = (lab, val) => { const l = el('label', null, lab); const i = el('input'); i.value = val || ''; l.append(i); grid.append(l); return i; };
    const ti = mk('Title', t.title);
    const cr = mk('Credits (Name: role, Name: role)', (t.credits || []).map((c) => c.name + ': ' + c.role).join(', '));
    const ri = mk('Rights', t.rights);
    const sw = el('label', 'switch'); const cb = el('input'); cb.type = 'checkbox'; cb.setAttribute('role', 'switch'); cb.checked = t.visibility === 'published';
    sw.append(cb, document.createTextNode(' Include in the next publish'));
    const artBtn = el('label', 'btn plain file', t.artwork ? 'Change artwork' : 'Add artwork');
    const artIn = el('input'); artIn.type = 'file'; artIn.hidden = true; artIn.accept = 'image/png,image/jpeg,image/webp,image/gif';
    artBtn.append(artIn);
    artIn.addEventListener('change', guard(async () => { const f = artIn.files[0]; if (!f) return; const m = await uploadArt(f); if (!m) return; await act('ares.track_edit', { id: t.id, artwork: m.hash }); toast('Artwork set'); loadStudio(); }));
    const row = el('div', 'row-actions');
    row.append(button('Save', 'tinted', async () => {
      const creditsIn = cr.value.split(',').map((s) => s.trim()).filter(Boolean).map((s) => { const i = s.lastIndexOf(':'); return i < 0 ? null : { name: s.slice(0, i).trim(), role: s.slice(i + 1).trim() }; });
      if (creditsIn.includes(null)) throw new Error('Write credits as Name: role');
      await act('ares.track_edit', { id: t.id, title: ti.value, rights: ri.value, credits: creditsIn, visibility: cb.checked ? 'published' : 'draft' });
      toast('Saved. Publish to make it public.'); loadStudio();
    }), artBtn, button('Delete', 'danger', async () => { if (!confirm('Delete ' + t.title + ' from this device?')) return; await act('ares.track_delete', { id: t.id }); loadStudio(); }));
    box.append(head, grid, sw, row);
    return box;
  }
  $('p-save').addEventListener('click', guard(async () => {
    await act('ares.profile', { name: $('p-name').value, bio: $('p-bio').value, endpoints: $('p-endpoints').value.split('\n').map((s) => s.trim()).filter(Boolean), mirrors: $('p-mirrors').value.split('\n').map((s) => s.trim()).filter(Boolean), discoverable: $('p-discoverable').checked });
    toast('Profile saved. Publish to make it public.'); loadStudio();
  }));
  $('p-onion').addEventListener('click', guard(async () => { const r = await act('ares.onion', { listener: 'media' }); toast(r.note); }));
  $('p-onion-use').addEventListener('click', guard(async () => {
    const status = await act('ares.onion_status');
    if (status.address) {
      const endpoints = $('p-endpoints').value.split('\n').map((s) => s.trim()).filter(Boolean);
      if (!endpoints.includes(status.address)) $('p-endpoints').value = [...endpoints, status.address].join('\n');
    }
    toast(status.note);
  }));
  async function uploadArt(file) {
    const dialog = $('art-crop');
    const canvas = $('art-preview');
    const x = $('art-x'); const y = $('art-y');
    const bitmap = await createImageBitmap(file);
    try {
      const side = Math.min(bitmap.width, bitmap.height);
      const draw = () => {
        const ctx = canvas.getContext('2d');
        ctx.clearRect(0, 0, 512, 512);
        ctx.drawImage(bitmap, (bitmap.width - side) * Number(x.value) / 100, (bitmap.height - side) * Number(y.value) / 100, side, side, 0, 0, 512, 512);
      };
      x.value = y.value = '50';
      x.disabled = bitmap.width === side; y.disabled = bitmap.height === side;
      x.oninput = y.oninput = draw; draw();
      dialog.returnValue = 'cancel';
      const done = new Promise((resolve) => dialog.addEventListener('close', resolve, { once: true }));
      dialog.showModal();
      await done;
      if (dialog.returnValue === 'cancel') return null;
      if (dialog.returnValue === 'crop') {
        const crop = await new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
        if (!crop) throw new Error('Could not create a crop');
        file = new File([crop], 'cover.png', { type: 'image/png' });
      }
    } finally { x.oninput = y.oninput = null; bitmap.close(); }
    return api('/api/upload?kind=artwork&name=' + encodeURIComponent(file.name), { method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: file });
  }
  $('p-art').addEventListener('change', guard(async (e) => {
    const f = e.target.files[0]; if (!f) return;
    const m = await uploadArt(f); e.target.value = ''; if (!m) return;
    await act('ares.profile', { artwork: m.hash }); toast('Artwork set. Publish to make it public.'); loadStudio();
  }));
  $('upload').addEventListener('change', guard(async (e) => {
    for (const f of e.target.files) {
      toast('Uploading ' + f.name + '…');
      await api('/api/upload?name=' + encodeURIComponent(f.name), { method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: f });
    }
    e.target.value = ''; toast('Uploaded as a draft'); loadStudio();
  }));
  $('publish').addEventListener('click', guard(async () => { const r = await act('ares.publish'); toast('Published ' + r.tracks + ' track' + (r.tracks === 1 ? '' : 's')); loadStudio(); }));
  $('w-discovery').addEventListener('click', guard(async () => { if (!confirm('Ask indexes to stop listing you?')) return; await act('ares.withdraw', { scope: 'discovery' }); toast('Delisting sent'); loadStudio(); }));
  $('w-all').addEventListener('click', guard(async () => { if (!confirm('Withdraw your whole catalog? Followers will see it as withdrawn.')) return; await act('ares.withdraw', { scope: 'all' }); toast('Withdrawn'); loadStudio(); }));

  // Settings.
  async function loadSettings() {
    state = await api('/api/state');
    const c = state.config;
    for (const b of $('mode').children) b.setAttribute('aria-pressed', String(b.dataset.mode === c.mode));
    $('s-discovery').checked = c.discovery;
    $('s-tor').value = c.tor_socks || ''; $('s-local').checked = c.allow_local; $('s-clearnet').checked = c.allow_clearnet; $('s-cache').value = c.cache_mb;
    const box = $('s-indexes'); box.replaceChildren();
    if (!c.indexes || !c.indexes.length) box.append(el('p', 'hint', 'No indexes. Discover searches only what this device already knows; links still work.'));
    for (const ix of c.indexes || []) {
      const row = el('div', 'item'); const txt = el('div', 'txt');
      txt.append(el('div', 't1', ix.name || ix.url), el('div', 't2', ix.url + (ix.default ? ' · default' : '')));
      row.append(txt, button('Remove', 'ghost', async () => { await act('ares.index_remove', { url: ix.url }); loadSettings(); }));
      box.append(row);
    }
    const op = c.mode === 'index' || c.mode === 'both';
    $('operator').hidden = !op;
    if (op) {
      const n = await act('ares.node_info');
      $('o-info').textContent = n.info.listed + ' artists listed, ' + n.info.peers + ' peers. Index listener on ' + c.index_addr + '.';
      $('o-name').value = n.rules.name;
      for (const b of $('o-policy').children) b.setAttribute('aria-pressed', String(b.dataset.policy === n.rules.policy));
      const pb = $('o-peers'); pb.replaceChildren();
      for (const p of n.rules.peers || []) {
        const row = el('div', 'item'); const txt = el('div', 'txt');
        txt.append(el('div', 't1', p.url), el('div', 't2', p.error ? 'Error: ' + p.error : (p.last_sync && !p.last_sync.startsWith('0001') ? 'Synced ' + new Date(p.last_sync).toLocaleString() : 'Not synced yet')));
        row.append(txt, button('Remove', 'ghost', async () => { await act('ares.node_peer_remove', { url: p.url }); loadSettings(); }));
        pb.append(row);
      }
    }
    $('s-artist').textContent = 'Your artist key: ' + state.status.artist;
    $('tabs').querySelector('[data-tab="studio"]').hidden = !(c.mode === 'creator' || c.mode === 'both');
    $('discover-hint').textContent = c.discovery ? '' : 'Discover is off. Paste a link below to open an artist directly.';
    $('search-form').hidden = !c.discovery;
  }
  $('open-settings').addEventListener('click', guard(async () => { await loadSettings(); $('settings').showModal(); }));
  $('mode').addEventListener('click', guard(async (e) => { const b = e.target.closest('button'); if (!b) return; await act('ares.set', { mode: b.dataset.mode }); await loadSettings(); }));
  $('s-discovery').addEventListener('change', guard(async (e) => { await act('ares.set', { discovery: e.target.checked }); await loadSettings(); }));
  $('s-index-add').addEventListener('submit', guard(async (e) => { e.preventDefault(); const u = $('s-index-url').value.trim(); if (!u) return; await act('ares.index_add', { url: u }); $('s-index-url').value = ''; loadSettings(); }));
  $('s-index-none').addEventListener('click', guard(async () => { await act('ares.index_remove', { url: 'all' }); loadSettings(); }));
  $('s-index-defaults').addEventListener('click', guard(async () => { await act('ares.index_defaults'); loadSettings(); }));
  $('s-net-save').addEventListener('click', guard(async () => {
    await act('ares.set', { tor_socks: $('s-tor').value.trim(), allow_local: $('s-local').checked, allow_clearnet: $('s-clearnet').checked, cache_mb: Number($('s-cache').value) });
    toast('Saved'); loadSettings();
  }));
  $('o-policy').addEventListener('click', guard(async (e) => { const b = e.target.closest('button'); if (!b) return; await act('ares.node_rules', { policy: b.dataset.policy }); loadSettings(); }));
  $('o-save').addEventListener('click', guard(async () => { await act('ares.node_rules', { name: $('o-name').value }); toast('Saved'); }));
  $('o-allow').addEventListener('click', guard(async () => { await act('ares.node_rules', { allow: $('o-key').value.trim() }); toast('Allowed'); }));
  $('o-deny').addEventListener('click', guard(async () => { await act('ares.node_rules', { deny: $('o-key').value.trim() }); toast('Denied and delisted'); }));
  $('o-peer-add').addEventListener('submit', guard(async (e) => { e.preventDefault(); const u = $('o-peer-url').value.trim(); if (!u) return; await act('ares.node_peer_add', { url: u }); $('o-peer-url').value = ''; loadSettings(); }));
  $('o-sync').addEventListener('click', guard(async () => { await act('ares.node_sync'); toast('Synced'); loadSettings(); }));

  // Start.
  guard(async () => {
    await loadSettings();
    const tab = location.hash.slice(1);
    show(['discover', 'following', 'library', 'studio'].includes(tab) ? tab : 'discover');
  })();
})();
