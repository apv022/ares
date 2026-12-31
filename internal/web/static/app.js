// Ares private app. Vanilla JS; every string from the network is set with textContent.
'use strict';
(() => {
  const $ = (id) => document.getElementById(id);
  const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
  let state = null;

  // Server errors can carry Go's "sol: code:" prefix from a wrapped error; people see the words.
  const plainError = (m) => String(m || '').replace(/\bsol: [a-z_]+: /g, '');
  async function api(path, opts = {}) {
    const headers = Object.assign({ 'X-Ares': '1' }, opts.headers || {});
    const res = await fetch(path, Object.assign({ credentials: 'same-origin' }, opts, { headers }));
    if (res.status === 503 && (window.AresNative || state?.listener)) {
      throw new Error('Your Anchor isn’t answering. Check it’s on, or choose This device in Settings.');
    }
    const text = await res.text();
    let body = null;
    try { body = text ? JSON.parse(text) : null; } catch (_) { body = null; }
    if (!res.ok) throw new Error(plainError((body && body.error && body.error.message) || ('HTTP ' + res.status)));
    return body;
  }
  const act = (name, args) => api('/api/action/' + name, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(args || {}) });

  let toastTimer;
  function toast(msg, err) {
    const t = $('toast'); t.textContent = msg; t.className = 'show' + (err ? ' err' : '');
    // Shown again each time, so it is the newest thing in the top layer: above Settings or the
    // full player when they are open (a modal dialog hid toasts, and errors with them).
    try { if (t.matches(':popover-open')) t.hidePopover(); t.showPopover(); } catch (_) {}
    clearTimeout(toastTimer); toastTimer = setTimeout(() => { t.className = ''; setTimeout(() => { if (!t.className) try { t.hidePopover(); } catch (_) {} }, 250); }, err ? 6000 : 3500);
  }
  const guard = (fn) => async (...a) => { try { await fn(...a); } catch (e) { console.warn(e); toast(e.message, true); } };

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
  // The accent is kept by Ares itself and shared with your other devices (appearance.go);
  // this browser's copy only paints it before Ares answers.
  let accentSave = null;
  function storeAccent(hex, active) {
    try { if (active === 'Reset') localStorage.removeItem('ares-accent'); else localStorage.setItem('ares-accent', hex); } catch (_) {}
    tint(hex, active);
    clearTimeout(accentSave);
    accentSave = setTimeout(() => act('ares.accent_set', { accent: active === 'Reset' ? '' : hex }).catch(() => {}), 400);
  }
  function applyAppearance(a) {
    if (!a) return;
    // Never chosen on Ares yet: the colour this browser kept before becomes everyone's.
    if (!a.accent && (!a.t || a.t.startsWith('0001'))) {
      let mine = null; try { mine = localStorage.getItem('ares-accent'); } catch (_) {}
      if (mine && !applyAppearance.sent) { applyAppearance.sent = true; act('ares.accent_set', { accent: mine }).catch(() => {}); }
      return;
    }
    const hex = a.accent || accents.Iris;
    try { if (a.accent) localStorage.setItem('ares-accent', a.accent); else localStorage.removeItem('ares-accent'); } catch (_) {}
    tint(hex, a.accent ? '' : 'Reset');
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

  // Shared listener data. Library, likes, history and the session are private to this host.
  let me = '';
  let savedTracks = [];
  const lib = new Map();
  const tkey = (artist, track) => artist + '/' + track;
  // One song, one identity: a saved copy answers for its own key, for the YouTube songs
  // that play as it (its source and aliases) and for its music index song, so a heart,
  // the playing mark and duplicates agree wherever the song shows up.
  const libAlias = new Map();
  function indexLibrary() {
    lib.clear(); libAlias.clear();
    for (const it of savedTracks) {
      lib.set(tkey(it.artist, it.track), it);
      for (const src of [it.source, ...(it.aliases || [])]) if (/^youtube:[A-Za-z0-9_-]{11}$/.test(src || '')) libAlias.set('yt:' + src.slice(8), it);
      if (it.recording) libAlias.set('idx:' + it.recording, it);
    }
  }
  // Another version is another song (versions.go has the same rule): "Mr. Blue Sky (2012
  // Version)", "Love Story (Taylor's Version)", "Song - Remastered 2009". A YouTube song
  // linked to a saved copy of another version (before 0.1.55) is not that copy.
  const versionMarker = new Set('version versions remaster remastered remix remixed mix edit live acoustic demo mono stereo instrumental rerecorded recorded rerecording unplugged extended acapella cappella sped slowed reverb session sessions take rehearsal orchestral reprise stripped rework reworked redux anniversary'.split(' '));
  const versionFiller = new Set(['version', 'versions', 'original', 'album', 'the', 'a', 're']);
  const versionAlias = { remastered: 'remaster', remixed: 'remix', recorded: 'rerecorded', rerecording: 'rerecorded', acapella: 'cappella' };
  const foldWords = (t) => String(t || '').normalize('NFKD').replace(/[\u0300-\u036f]/g, '').toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const isYear = (w) => /^(19|20)\d\d$/.test(w);
  function noteVersion(note) {
    const words = foldWords(note);
    if (!words.some((w) => versionMarker.has(w) || isYear(w))) return null;
    return words.map((w) => versionAlias[w] || w).filter((w) => !versionFiller.has(w));
  }
  function songVersion(title) {
    let words = [];
    let base = String(title || '').replace(/[([]([^)\]]*)[)\]]/g, (m, inner) => { const v = noteVersion(inner); if (v) { words.push(...v); return ' '; } return m; });
    for (const d of [' - ', ' – ', ' — ']) {
      const i = base.lastIndexOf(d);
      if (i > 0) { const v = noteVersion(base.slice(i + d.length)); if (v) { words.push(...v); base = base.slice(0, i); } }
    }
    return [...new Set(words)].sort().join(' ');
  }
  const aliasFits = (e, it) => !e.title || !it || songVersion(e.title) === songVersion(it.title);
  const libItem = (e) => {
    if (!e) return undefined;
    const own = lib.get(tkey(e.artist, e.track));
    if (own) return own;
    const y = e.yt && libAlias.get('yt:' + e.yt);
    if (y && (y.source === 'youtube:' + e.yt || aliasFits(e, y))) return y;
    const x = e.idx && libAlias.get('idx:' + e.idx);
    if (x && aliasFits(e, x)) return x;
    return undefined;
  };
  // sameSong: two entries are one song (by saved copy, YouTube song or index song).
  function sameSong(a, b) {
    if (!a || !b) return false;
    if (tkey(a.artist, a.track) === tkey(b.artist, b.track)) return true;
    const la = libItem(a), lb = libItem(b);
    if (la && lb) return la === lb;
    const ya = a.yt || videoOf(a), yb = b.yt || videoOf(b);
    return !!(ya && ya === yb) || !!(a.idx && a.idx === b.idx);
  }
  // Library rows can be liked, imported files and saved Studio tracks included; an unsaved
  // Studio preview cannot.
  const likable = (e) => !!e && (e.pending ? !!(e.yt || e.idx) : (!e.draftHash || !!libItem(e)));
  const svg = (id, size = 22) => { const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg'); s.setAttribute('width', size); s.setAttribute('height', size); s.setAttribute('aria-hidden', 'true'); const u = document.createElementNS('http://www.w3.org/2000/svg', 'use'); u.setAttribute('href', '#' + id); s.append(u); return s; };
  function iconButton(id, label, fn, cls = 'icon-btn ghost') { const b = el('button', cls); b.type = 'button'; b.setAttribute('aria-label', label); b.title = label; b.append(svg(id, 20)); b.addEventListener('click', guard(fn)); return b; }
  function button(label, cls, fn) { const b = el('button', cls, label); b.type = 'button'; b.addEventListener('click', guard(fn)); return b; }

  function artURL(artist, media) {
    if (!media || !media.hash) return '';
    const hx = media.hash.replace('sha256:', '');
    return artist === me && !state?.listener ? '/api/draft/' + encodeURIComponent(hx) : '/api/art/' + encodeURIComponent(artist) + '/' + encodeURIComponent(hx);
  }
  // songArt is a song's cover wherever it is listed: its saved copy's, else (a song not
  // played yet, from search, an album or radio) the YouTube Music picture it was listed with.
  function songArt(e) {
    if (!e) return '';
    const own = artURL(e.artist, e.artwork);
    if (own) return own;
    const it = libItem(e);
    const saved = it && (it.track_record && it.track_record.artwork || it.artwork);
    if (saved) return artURL(it.artist, saved);
    if (e.thumb) return ytImg(e.thumb);
    // A YouTube song listed without a picture (radio found through yt-dlp): its video's.
    const id = e.yt || videoOf(e);
    return id ? ytImg('https://i.ytimg.com/vi/' + id + '/hqdefault.jpg') : '';
  }
  function artBox(url, cls) {
    const box = el('span', 'art ' + (cls || ''));
    const ph = el('span', 'art-ph'); ph.append(svg('i-note', 20)); box.append(ph);
    if (url) {
      // Pictures fade in as they arrive instead of popping in.
      const img = el('img'); img.alt = ''; img.loading = 'lazy'; img.decoding = 'async';
      img.onload = () => img.classList.add('in');
      img.onerror = () => img.remove();
      img.src = url; box.append(img);
    }
    return box;
  }

  // An entry is one playable track: enough to play it, show it and save it in the session.
  const entryOf = (artist, name, t, catalogArt, draftHash) => ({ artist, track: t.id, title: t.title, name,
    artwork: t.artwork || catalogArt || null, draftHash, durationMs: t.duration_ms || 0, credits: t.credits || [] });
  const entryFromView = (v) => ({ artist: v.artist, track: v.track, title: v.title || 'Unknown track', name: v.name || 'Unknown artist',
    artwork: v.artwork || null, draftHash: v.draft || undefined, durationMs: v.duration_ms || 0, credits: v.credits || [],
    available: v.available, reason: v.reason });
  const entryFromLib = (it) => Object.assign(entryOf(it.artist, it.name, it.track_record || { id: it.track, title: it.title },
    it.artwork || null, it.local_import && it.track_record ? it.track_record.media.hash : undefined), it.recording ? { idx: it.recording } : {},
    it.artist_id ? { artistId: it.artist_id } : {}, it.album_id ? { albumId: it.album_id } : {});
  const refOf = (e) => e && !e.pending ? Object.assign({ artist: e.artist, track: e.track }, e.draftHash ? { draft: e.draftHash } : {}) : undefined;
  const srcOf = (e) => e.draftHash ? (state?.listener ? '/api/owned/' : '/api/draft/') + encodeURIComponent(e.draftHash.replace(/^sha256:/, '')) :
    '/api/play/' + encodeURIComponent(e.artist) + '/' + encodeURIComponent(e.track);

  // A sync or a correction can change labels while an entry is playing.
  // Match the saved ID only. Aliases may represent another recording.
  function refreshEntryLabels(e) {
    if (!e || e.pending || !e.draftHash) return false;
    const it = lib.get(tkey(e.artist, e.track));
    if (!it?.local_file || (it.title === e.title && it.name === e.name)) return false;
    e.title = it.title; e.name = it.name;
    return true;
  }
  function refreshPlayerLabels() {
    const oldTitle = P.current?.title;
    let changed = refreshEntryLabels(P.current);
    if (changed) {
      if (P.radio && P.from === 'Radio · ' + oldTitle) P.from = 'Radio · ' + P.current.title;
      renderNow(); mediaMeta(); nativeUpdate(); refreshLyrics();
    }
    for (const e of [...P.queue, ...P.played, ...(P.unshuffled || [])]) if (refreshEntryLabels(e)) changed = true;
    if (changed) renderQueues();
  }
  async function loadLibraryData() {
    // This read takes no arguments. Sending an empty JSON object can
    // race the Anchor's response as the proxy finishes reading the body.
    savedTracks = await api('/api/action/ares.library', { method: 'POST' });
    indexLibrary();
    refreshPlayerLabels();
    refreshSaveButtons();
    if (P.suggest) P.candidates = savedTracks;
    refreshLikes(); nativeUpdate();
  }

  // Likes. Liking saves the track first; unliking keeps it saved.
  const likeOf = new WeakMap();
  function refreshLikes() { for (const b of document.querySelectorAll('[data-like]')) paintLike(b); }
  // A heart shows the song's like as it is now, from the moment it is drawn.
  function paintLike(b) {
    {
      const it = likeOf.has(b) ? libItem(likeOf.get(b)) : lib.get(b.dataset.like);
      const on = !!(it && it.liked);
      b.setAttribute('aria-pressed', String(on));
      b.setAttribute('aria-label', (on ? 'Unlike ' : 'Like ') + (b.dataset.title || 'track'));
      b.querySelector('use').setAttribute('href', on ? '#i-heart-fill' : '#i-heart');
      b.classList.toggle('on', on);
    }
  }
  async function toggleLike(e) {
    if (!likable(e)) { toast('Save this track to the Library to like it', true); return; }
    // Liking a song that isn't saved yet saves it first, so the heart belongs to one copy.
    let it = libItem(e);
    if (e.pending && !it) { toast('Saving ' + e.title + '…'); e = await resolveEntry(e); it = libItem(e); }
    const liked = !(it && it.liked);
    await act('ares.like', it ? { artist: it.artist, track: it.track, liked } : { artist: e.artist, track: e.track, liked });
    await loadLibraryData();
    toast(liked ? 'Added to Liked' : 'Removed from Liked');
    if (!$('library').hidden) renderLibrary();
  }
  function likeButton(e, size = 20) {
    const b = el('button', 'icon-btn ghost like'); b.type = 'button';
    b.dataset.like = tkey(e.artist, e.track); b.dataset.title = e.title;
    likeOf.set(b, e);
    b.append(svg('i-heart', size));
    paintLike(b);
    b.addEventListener('click', guard(async (ev) => { ev.stopPropagation(); await toggleLike(e); }));
    return b;
  }

  // A small menu next to its button (a bottom sheet on phones).
  const menu = $('menu');
  let menuFrom = null;
  function closeMenu() { if (menu.hidden) return; menu.hidden = true; menu.replaceChildren(); if (menuFrom) menuFrom.focus({ preventScroll: true }); menuFrom = null; }
  function openMenu(from, title, items) {
    closeMenu();
    menuFrom = from;
    menu.replaceChildren();
    if (title) menu.append(el('div', 'menu-title', title));
    for (const it of items) {
      if (!it) continue;
      const b = el('button', 'menu-item', it.label); b.type = 'button'; b.setAttribute('role', 'menuitem');
      if (it.icon) b.prepend(svg(it.icon, 18));
      b.disabled = !!it.disabled;
      if (it.hint) b.append(el('small', null, it.hint));
      b.addEventListener('click', guard(async () => { closeMenu(); await it.fn(); }));
      menu.append(b);
    }
    // Inside an open modal dialog the menu must live in its top layer to be clickable.
    const host = from.closest('dialog[open]') || document.body;
    if (menu.parentElement !== host) host.append(menu);
    menu.hidden = false;
    const r = from.getBoundingClientRect();
    if (innerWidth > 640) {
      const w = menu.offsetWidth, h = menu.offsetHeight;
      menu.style.left = Math.max(8, Math.min(innerWidth - w - 8, r.right - w)) + 'px';
      menu.style.top = (r.bottom + h + 8 > innerHeight ? Math.max(8, r.top - h - 6) : r.bottom + 6) + 'px';
    } else { menu.style.left = ''; menu.style.top = ''; }
    const first = menu.querySelector('.menu-item:not(:disabled)'); if (first) first.focus();
  }
  // Android delivers touch-down before it claims an edge swipe. Dismissing
  // here would let the same Back also close the queue underneath the menu.
  const outsideMenu = e => !menu.hidden && !menu.contains(e.target) && !menuFrom?.contains(e.target);
  document.addEventListener('pointerdown', e => {
    if (e.pointerType !== 'touch' && outsideMenu(e)) closeMenu();
  }, true);
  document.addEventListener('click', e => {
    if (outsideMenu(e)) {
      closeMenu();
      if (e.pointerType === 'touch') { e.preventDefault(); e.stopPropagation(); }
    }
  }, true);
  menu.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeMenu(); return; }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const items = [...menu.querySelectorAll('.menu-item:not(:disabled)')];
    const i = items.indexOf(document.activeElement);
    items[(i + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length].focus();
  });

  function qualityLabel(q) {
    if (!q) return 'Audio details unavailable';
    return [q.codec || 'Unknown codec', (q.container || 'unknown container').toUpperCase(),
      q.duration_ms ? fmt(q.duration_ms/1000) : 'Duration unknown',
      q.average_bps ? Math.round(q.average_bps/1000)+' kb/s average' : 'Bitrate unknown',
      q.sample_rate ? q.sample_rate+' Hz' : 'Sample rate unknown',
      q.channels ? q.channels+' ch' : 'Channels unknown', q.bit_depth ? q.bit_depth+' bit' : ''].filter(Boolean).join(' · ');
  }
  function trackMenuItems(e) {
    const it = libItem(e);
    const items = [
      { label: 'Play next', icon: 'i-play', fn: () => queueAdd([e], true) },
      { label: 'Add to queue', icon: 'i-queue', fn: () => queueAdd([e], false) },
      { label: 'Start radio', icon: 'i-radio', fn: () => startRadio(e) },
      { label: 'Go to artist', icon: 'i-people', fn: () => goArtist(e) },
      albumMenuItem(e),
    ];
    if (!e.draftHash && !it) items.push({ label: 'Save to Library', icon: 'i-plus', fn: async () => { await act('ares.save', { artist: e.artist, track: e.track }); await loadLibraryData(); toast('Saved'); rerenderLibraryIfOpen(); } });
    if (likable(e)) items.push({ label: it && it.liked ? 'Remove from Liked' : 'Add to Liked', icon: 'i-heart', fn: () => toggleLike(e) });
    if (it) {
      if (it.local_file) items.push({ label: 'Check track labels', fn: () => reviewLabels(it) });
      items.push({label: 'Audio details',icon:'i-note',fn:() => {
        $('quality-text').textContent=qualityLabel(it.quality);
        $('quality-dialog').showModal();
      }});
      items.push({ label: 'Add to playlist', icon: 'i-library', fn: () => openPlaylistPicker(it) });
      if (it.available && !it.verified_on_host && !it.own_source && !it.local_import)
        items.push({ label: 'Download on host', icon: 'i-download', hint: 'Verified copy on ' + savedOn(), fn: () => downloadOnHost(it) });
      // Offload and Download: songs saved in Sol Drive on a computer in a Sol.
      if (it.local_file && state && state.in_sol && !state.listener) {
        if (it.elsewhere) items.push({ label: 'Download to this device', icon: 'i-download', fn: () => bringBack([it.track], it.title) });
        else items.push({ label: 'Offload to free space', icon: 'i-download', hint: 'Keep it on your Anchor or another computer', fn: () => openOffload([it.track], it.title) });
      }
      items.push({ label: it.local_file ? 'Edit title, artist, album' : 'Edit album labels', fn: () => editLabels(it) });
      items.push({ label: 'Remove from Library', icon: 'i-x', fn: async () => { await act('ares.unsave', { artist: it.artist, track: it.track }); await loadLibraryData(); toast('Removed from Library'); rerenderLibraryIfOpen(); } });
    }
    return items;
  }
  // Offload: songs go to another device of the Sol and play from there. Sol frees each
  // copy here only after that device confirms it holds the exact file.
  let offloadPick = { ids: [], device: '' }, offloadJobId = '', offloadRev = 0;
  const mb = (b) => b >= 1e9 ? (b / 1e9).toFixed(1) + ' GB' : Math.max(0, Math.round(b / 1e6)) + ' MB';
  async function openOffload(ids, title) {
    offloadPick = { ids, device: '' };
    const n = ids.length || savedTracks.filter(t => t.local_file && !t.elsewhere).length;
    $('off-what').textContent = ids.length === 1 ? title : n + (n === 1 ? ' song' : ' songs') + (ids.length ? '' : ' (everything saved on this device)');
    $('off-pick').hidden = false; $('off-progress').hidden = true;
    $('off-start').disabled = true; $('off-start').textContent = ids.length === 1 ? 'Offload this song' : 'Offload ' + n + (n === 1 ? ' song' : ' songs');
    const list = $('off-devices'); list.replaceChildren(el('p', 'hint', 'Asking your devices…'));
    $('offload').showModal();
    let t;
    try { t = await act('ares.offload_targets'); } catch (e) { list.replaceChildren(el('p', 'hint', e.message)); return; }
    list.replaceChildren();
    if (!t.available) { list.append(el('p', 'hint', t.reason)); return; }
    if (!t.devices.length) { list.append(el('p', 'hint', 'You have no other device in Sol to keep songs on.')); return; }
    for (const d of t.devices) {
      const b = el('button', 'choice'); b.type = 'button'; b.setAttribute('aria-pressed', 'false');
      b.append(el('span', 'c1', d.name + (d.anchor ? ' (your Anchor)' : '')),
        el('span', 'c2', d.ok ? (d.free ? mb(d.free) + ' free' : 'Ready') : (d.message || 'Can’t take songs now')));
      b.disabled = !d.ok;
      b.onclick = () => { offloadPick.device = d.id; for (const x of list.children) x.setAttribute('aria-pressed', String(x === b)); $('off-start').disabled = false; };
      list.append(b);
      if (d.ok && !offloadPick.device) b.click();
    }
  }
  $('off-start').addEventListener('click', guard(async () => {
    const job = await act('ares.offload', { device: offloadPick.device, ids: offloadPick.ids });
    followOffload(job);
  }));
  async function bringBack(ids, title) {
    offloadPick = { ids, device: '' }; // Stop then stops this download, not an earlier offload
    $('off-what').textContent = title || (ids.length + ' songs');
    $('offload').showModal();
    followOffload(await act('ares.bring_back', { ids }));
  }
  $('off-cancel').addEventListener('click', guard(async () => {
    // Sol can take a moment to stop safely: say so, and take no second tap meanwhile.
    const btn = $('off-cancel');
    if (btn.disabled) return;
    const label = btn.textContent;
    btn.disabled = true; btn.textContent = 'Stopping…';
    try {
      await act('ares.offload_cancel', { ids: offloadPick.ids });
      toast('Stopped. Songs already finished stay as they are.');
    } finally { btn.disabled = false; btn.textContent = label; }
  }));
  function renderOffload(j) {
    $('off-pick').hidden = true; $('off-progress').hidden = false;
    const back = j.kind === 'bring_back';
    // A paused job waits for a device and goes on by itself: never a failed song.
    const verb = j.state === 'paused' ? 'Waiting for ' + (j.device || 'your device')
      : back ? 'Downloading' : 'Offloading to ' + (j.device || 'your device');
    $('off-state').textContent = j.finished
      ? (back ? 'Downloaded ' : 'Offloaded ') + j.done + ' of ' + j.files + (j.files === 1 ? ' song' : ' songs') + (j.freed ? ', ' + mb(j.freed) + ' freed' : '') + '.'
      : verb + ': ' + j.done + ' of ' + j.files + (j.files === 1 ? ' song' : ' songs') + ' done' + (j.freed ? ', ' + mb(j.freed) + ' freed so far' : '') + '.';
    $('off-bar').style.width = (j.bytes ? 100 * j.done_bytes / j.bytes : 0) + '%';
    $('off-msg').textContent = j.message || ''; $('off-msg').hidden = !j.message;
    $('off-cancel').hidden = !!j.finished;
    // A song waiting for a device that went away isn't one that stayed: the job goes on.
    const kept = (j.items || []).filter(i => i.state === 'kept' && !(i.reason === 'offline' && !j.finished));
    $('off-kept-head').hidden = !kept.length;
    $('off-kept-head').textContent = kept.length + (kept.length === 1 ? ' song stayed on this device' : ' songs stayed on this device');
    const list = $('off-kept'); list.replaceChildren();
    for (const i of kept) { const r = el('div', 'dev'); r.append(el('div', 'd1', i.title), el('div', 'd2', i.message || i.reason)); list.append(r); }
  }
  async function followOffload(job) {
    offloadJobId = job.id; offloadRev = job.rev;
    renderOffload(job);
    while (!job.finished && offloadJobId === job.id && $('offload').open) {
      try { job = await act('ares.offload_job', { id: job.id, after: offloadRev }); }
      catch (e) { $('off-msg').hidden = false; $('off-msg').textContent = e.message; await new Promise(r => setTimeout(r, 3000)); continue; }
      offloadRev = job.rev; renderOffload(job);
    }
    if (job.finished) { await loadLibraryData(); rerenderLibraryIfOpen(); }
  }
  async function downloadOnHost(it) {
    toast('Downloading a verified copy on ' + savedOn() + '…');
    const result = await act('ares.save', { artist: it.artist, track: it.track, offline: true });
    await loadLibraryData();
    const outcome = result.offline && result.offline[it.track];
    if (outcome !== 'ok') throw new Error(outcome || 'No verified copy was reported.');
    if (!savedTracks.some(t => t.artist === it.artist && t.track === it.track && t.verified_on_host))
      throw new Error('No verified copy remains in this host’s cache.');
    toast('Verified on ' + savedOn());
    rerenderLibraryIfOpen();
  }

  // Swipe a row sideways for its quick action (APV, Dec 25: "slide on a song... play next"):
  // the row follows the finger and, past a short distance, does what the label under it
  // says when lifted. Only a finger or pen: a mouse has the menu. Up and down stay
  // scrolling, and a swipe that starts at the screen's edge is left to Android's back
  // gesture.
  // Android owns both Back edges, even when the finger starts on a
  // draggable row or the artwork. Keep ordinary clicks at the edges.
  function backEdge(e) {
    if ('pointerType' in e && e.pointerType !== 'touch') return false;
    const css = document.documentElement.style;
    const edge = side => Math.max(28, parseFloat(css.getPropertyValue('--gesture-' + side)) || 0);
    return e.clientX < edge('left') || e.clientX > innerWidth - edge('right');
  }
  function swipeRow(row, actions) {
    row.classList.add('swipeable');
    let id = null, x0 = 0, y0 = 0, dx = 0, going = false, armed = false, hint = null, swipedAt = 0;
    const far = 72;
    const set = (x) => row.style.setProperty('--sx', x + 'px');
    const end = () => {
      const act = armed ? (dx > 0 ? actions.right : actions.left) : null;
      id = null; going = false; armed = false;
      row.classList.add('swipe-back'); set(0);
      setTimeout(() => { row.classList.remove('swipe-back', 'swiping'); if (hint) { hint.remove(); hint = null; } }, 220);
      if (act) { swipedAt = Date.now(); act.fn(); }
    };
    row.addEventListener('pointerdown', (ev) => {
      if (ev.pointerType === 'mouse' || ev.button > 0 || !ev.isPrimary || ev.target.closest('.grip, .like, [data-act], .icon-btn')) return;
      if (backEdge(ev)) return;
      id = ev.pointerId; x0 = ev.clientX; y0 = ev.clientY; dx = 0; going = false; armed = false;
    });
    row.addEventListener('pointermove', (ev) => {
      if (ev.pointerId !== id) return;
      const mx = ev.clientX - x0, my = ev.clientY - y0;
      if (!going) {
        if (Math.abs(my) > 10 && Math.abs(my) >= Math.abs(mx)) { id = null; return; }
        if (Math.abs(mx) < 12 || Math.abs(mx) < 1.6 * Math.abs(my)) return;
        if (!(mx > 0 ? actions.right : actions.left)) { id = null; return; }
        going = true;
        try { row.setPointerCapture(ev.pointerId); } catch (_) {}
        hint = el('span', 'swipe-hint'); row.prepend(hint); row.classList.add('swiping');
      }
      const act = mx > 0 ? actions.right : actions.left;
      dx = act ? (Math.abs(mx) > far ? Math.sign(mx) * (far + (Math.abs(mx) - far) * 0.35) : mx) : 0;
      set(dx);
      if (hint && act) { hint.textContent = act.label; hint.classList.toggle('left', dx < 0); }
      const now = Math.abs(mx) >= far;
      if (now !== armed) { armed = now; hint && hint.classList.toggle('armed', armed); if (armed && navigator.vibrate) navigator.vibrate(8); }
    });
    row.addEventListener('pointerup', (ev) => { if (ev.pointerId === id && going) end(); else id = null; });
    row.addEventListener('pointercancel', (ev) => { if (ev.pointerId === id) { armed = false; end(); } });
    // The lift that ended a swipe isn't also a tap on the row.
    row.addEventListener('click', (ev) => { if (Date.now() - swipedAt < 400) { ev.stopPropagation(); ev.preventDefault(); } }, true);
  }
  function songSwipes(row, e) {
    swipeRow(row, { right: { label: 'Play next', fn: () => queueAdd([e], true) }, left: { label: 'Add to queue', fn: () => queueAdd([e], false) } });
  }
  // A track row: tap to play; heart and a menu for everything else.
  function trackRow(e, opts = {}) {
    const row = el('div', 'trow');
    row.dataset.key = tkey(e.artist, e.track);
    if (e.available === false) row.classList.add('gone');
    const main = el('button', 'trow-main'); main.type = 'button';
    main.setAttribute('aria-label', 'Play ' + e.title + ' by ' + e.name);
    if (opts.number) main.append(el('span', 'trow-num', String(opts.number)));
    const art = artBox(opts.noArt ? '' : songArt(e), 'sm');
    const ov = el('span', 'art-play'); ov.append(svg('i-play', 18)); art.append(ov);
    if (!opts.number || !opts.noArt) main.append(art);
    const txt = el('span', 'txt');
    txt.append(el('span', 't1', e.title));
    const sub = [opts.hideName ? '' : e.name, opts.sub || ''].filter(Boolean).join(' · ');
    const detail = el('span', 't2', sub);
    if (opts.album) {
      detail.append(el('span', 'inline-album', ' · ' + opts.album));
      main.append(txt, el('span', 'album-column', opts.album));
    } else main.append(txt);
    txt.append(detail);
    if (e.durationMs) main.append(el('span', 'trow-dur', fmt(e.durationMs / 1000)));
    main.addEventListener('click', guard(async () => {
      if (e.available === false) { toast(opts.goneText || 'This track is no longer published', true); return; }
      await (opts.onPlay ? opts.onPlay() : playNow(e, opts.from));
    }));
    row.append(main);
    if (opts.badges) for (const b of opts.badges) row.append(el('span', 'badge ' + (b.cls || ''), b.text));
    if (likable(e) && opts.like !== false) row.append(likeButton(e));
    const more = iconButton('i-more', 'More for ' + e.title, () => openMenu(more, e.title, [...(opts.menu || []), ...trackMenuItems(e)]));
    row.append(more);
    rowSong.set(row, e);
    if (sameSong(P.current, e)) row.classList.add('playing');
    if (!opts.noSwipe && e.available !== false) songSwipes(row, e);
    return row;
  }
  const rowSong = new WeakMap();
  function markPlaying() {
    const k = P.current ? tkey(P.current.artist, P.current.track) : '';
    const fetching = !!(P.current && (P.current.pending || !P.started) && !P.current.failed);
    for (const r of document.querySelectorAll('.trow[data-key]')) {
      const on = rowSong.has(r) ? sameSong(P.current, rowSong.get(r)) : r.dataset.key === k;
      r.classList.toggle('playing', on);
      r.classList.toggle('loading', on && fetching);
    }
  }
  function card(e, opts = {}) {
    const c = el('div', 'card-tile');
    const b = el('button', 'tile-main'); b.type = 'button';
    b.setAttribute('aria-label', opts.label || ('Play ' + e.title + ' by ' + e.name));
    const art = artBox(opts.art !== undefined ? opts.art : songArt(e), 'tile' + (opts.round ? ' round' : ''));
    if (!opts.round) { const ov = el('span', 'art-play big'); ov.append(svg('i-play', 22)); art.append(ov); }
    b.append(art, el('span', 't1', opts.title || e.title), el('span', 't2', opts.sub !== undefined ? opts.sub : e.name));
    b.addEventListener('click', guard(opts.onClick || (() => playNow(e, opts.from))));
    c.append(b);
    return c;
  }
  function shelf(title, items, action) {
    const s = el('section', 'shelf');
    const h = el('div', 'shelf-head'); h.append(el('h2', null, title));
    if (action) h.append(action);
    const row = el('div', 'shelf-row'); row.append(...items);
    // Horizontal scrolling still works with a wheel, touch or Tab. On
    // desktop give mouse users an obvious way to reach the hidden cards.
    if (items.length > 1 && window.ResizeObserver) {
      const arrows = el('div', 'shelf-arrows');
      const move = dir => row.scrollBy({ left: dir * row.clientWidth * .85, behavior: stillMotion() ? 'auto' : 'smooth' });
      const back = iconButton('i-down', 'Previous in ' + title, () => move(-1));
      const forward = iconButton('i-down', 'Next in ' + title, () => move(1));
      arrows.append(back, forward);
      h.append(arrows);
      const update = () => {
        arrows.hidden = row.scrollWidth <= row.clientWidth + 1;
        back.disabled = row.scrollLeft <= 1;
        forward.disabled = row.scrollLeft + row.clientWidth >= row.scrollWidth - 1;
      };
      row.addEventListener('scroll', update, { passive: true });
      new ResizeObserver(update).observe(row);
    }
    s.append(h, row);
    return s;
  }

  // ---------- Player ----------
  const decks = [$('audio'), new Audio()], sequence = new AresSequence();
  let media = decks[0], audio = media;
  media.after(decks[1]);
  function onAudio(event, listener) {
    for (const source of [...decks, sequence]) source.addEventListener(event, e => {
      if (audio === source) listener(e);
    });
  }
  function useMedia(src, position = 0) {
    if (audio === sequence) {
      sequence.reset();
      audio = media;
    }
    pendingSeek = position;
    if (src) media.src = src;
    else { media.pause(); media.removeAttribute('src'); media.load(); }
    media.loop = P.repeat === 'one' && P.sleep?.mode !== 'track';
    media.defaultPlaybackRate = media.playbackRate = P.speed;
    if ('preservesPitch' in media) media.preservesPitch = true;
    applyVolume();
  }
  function canJoin() {
    return cfg().gapless && !cfg().crossfade_s && P.auto && P.speed === 1 &&
      P.repeat !== 'one' && P.sleep?.mode !== 'track';
  }
  function selectSaved(e, autoplay, position) {
    const url = srcOf(e);
    const fallback = () => {
      if (audio !== sequence || P.current !== e) return;
      const resume = !sequence.paused;
      useMedia(url, sequence.currentTime);
      if (resume) media.play().catch(playError);
    };
    if (autoplay && canJoin() && !(position && state?.listener) && (P.queue.length || sequence.ahead?.entry === e) &&
        sequence.accepts(e, lib.get(tkey(e.artist, e.track)), state?.listener)) {
      try {
        sequence.select(e, url, fallback);
        audio = sequence;
        if (media.hasAttribute('src')) { media.pause(); media.removeAttribute('src'); media.load(); }
        pendingSeek = 0;
        sequence.loop = false;
        if (position) sequence.currentTime = position;
        return;
      } catch (_) { sequence.reset(); }
    }
    useMedia(url, position);
  }
  function playError(err) {
    // Media errors have their own retry/status path. A rejected play()
    // must not announce failure while a retry is already in progress.
    if (err.name !== 'AbortError' && !media.error && err.name !== 'NotSupportedError') toast('Could not play: ' + err.message, true);
  }
  const P = { current: null, queue: [], played: [], shuffle: false, unshuffled: null, repeat: 'off', speed: 1,
    started: false, logged: false, from: '', auto: true, suggest: false, candidates: [], recent: [],
    sleep: null, historyEnabled: true, restoring: false, privateUntil: null };
  let pendingSeek = 0;

  function pushPlayed(e) { if (!e) return; P.played.push(e); if (P.played.length > 100) P.played.shift(); }
  function shuffleArray(a) { for (let i = a.length - 1; i > 0; i--) { const j = Math.floor(Math.random() * (i + 1)); [a[i], a[j]] = [a[j], a[i]]; } return a; }
  // A result can outlive a download, a second client's save or a refresh.
  // Resolve identity through the same version-aware aliases used by Likes.
  // Keep the saved track's ID and corrected labels, plus the row's context.
  function savedEntry(e, item = libItem(e)) {
    if (!e?.pending || !item?.available || !item.track_record || !item.local_file) return null;
    const result = entryFromLib(item);
    for (const key of ['idx', 'yt', 'thumb', 'ytArtist', 'ytAlbum', 'artistId', 'albumId', 'auto', 'reason', 'songRadio', 'from']) {
      if (e[key]) result[key] = e[key];
    }
    return result;
  }
  // An index song finds and saves its audio (yt-dlp on the host) the first time it plays.
  // Lookups run one at a time; the next song in Up next is looked up while this one plays.
  let resolveChain = Promise.resolve(), loadSerial = 0, failStreak = 0, lastFailure = '';
  // resolveEntry saves a song not saved yet and returns its saved entry. ahead marks a song
  // fetched before its turn (the next in Up next): those wait their turn one after another,
  // and the host puts them off for a song someone picks. A song being played never waits
  // behind them.
  // An index song's YouTube upload, found through YouTube Music's API in a fraction of a
  // second, so it can play while it downloads like any Songs result. Nothing found: the
  // slower index_play path finds and saves it as before.
  function findVideo(e) {
    if (!e || e.yt || !e.idx || savedEntry(e)) return Promise.resolve(null);
    if (!e.finding) e.finding = act('ares.index_find', { id: e.idx }).then((f) => {
      if (f && f.video) Object.assign(e, { yt: f.video, thumb: e.thumb || f.thumb || e.thumb });
      return f;
    }).catch(() => null);
    return e.finding;
  }
  // The first few index songs on a page get their upload looked up before they're tapped
  // (one YouTube Music request each, kept by the host for an hour), so a tap goes straight
  // to the download. A row being pressed is looked up at once.
  function prefind(entries) {
    entries.filter(e => e && e.idx && !e.yt && e.pending).slice(0, 3).forEach((e, i) => setTimeout(() => findVideo(e), 300 * i));
    prepareAhead(entries.slice(0, 2));
  }
  // Songs made ready before they're tapped (prepare.go): the host looks the song up on
  // YouTube and fetches its opening seconds, so a tap plays at once (APV, Dec 25: 8 to 9
  // seconds from a tap). Only the likeliest few: the first two results or songs of a page,
  // and a row being pressed. The host keeps its own limit on how many it looks up.
  // Only a short-lived UI hint. The serving node owns the actual opening
  // and may already have expired it on a long-lived player page.
  const prepared = new Map(), prepAsked = new Set();
  const hasOpening = id => (prepared.get(id) || 0) > Date.now();
  function prepareAhead(entries) {
    const list = (entries || []).filter(e => e && e.pending && !e.failed && (e.yt || e.idx) && !savedEntry(e));
    if (!list.length) return;
    Promise.all(list.map(e => e.yt ? e : findVideo(e).then(() => e))).then((found) => {
      const ids = found.filter(e => !savedEntry(e)).map(e => e.yt).filter(id => id && !prepAsked.has(id) && !hasOpening(id));
      if (!ids.length) return;
      ids.forEach(id => prepAsked.add(id));
      // Asked without waiting, then checked a few seconds later: a request held open would
      // take one of the few connections the page has to the host, and a search could
      // queue behind it.
      const finish = () => ids.forEach(id => prepAsked.delete(id));
      const ask = async left => {
        const waiting = ids.filter(id => !hasOpening(id) && found.some(e => e.yt === id && !savedEntry(e)));
        if (!waiting.length) return finish();
        try {
          const r = await act('ares.song_prepare', { ids: waiting, wait_ms: 0 });
          for (const id of r?.ready || []) {
            prepared.delete(id);
            prepared.set(id, Date.now() + 60 * 60 * 1000);
            if (prepared.size > 72) prepared.delete(prepared.keys().next().value);
          }
          if (left && waiting.some(id => !hasOpening(id))) return setTimeout(() => ask(left - 1), 1500);
        } catch (_) { /* optional */ }
        finish();
      };
      ask(10);
    });
  }
  let prepTimer = null;
  function prepareResultsSoon() {
    clearTimeout(prepTimer);
    prepTimer = setTimeout(() => { // once the results stop changing for a moment
      if ($('search').hidden) return;
      const rows = [...document.querySelectorAll('#results .trow.result')].map(r => rowSong.get(r)).filter(e => e && e.pending);
      prepareAhead(rows.slice(0, 2));
    }, 300);
  }
  function resolveEntry(e, ahead) {
    if (!e || !e.pending) return Promise.resolve(e);
    const known = savedEntry(e);
    if (known) return Promise.resolve(known);
    if (e.resolving) return e.resolving;
    const work = async () => {
      let ref;
      await findVideo(e);
      const saved = savedEntry(e);
      if (saved) return saved;
      if (e.yt) {
        const hint = Object.assign(ahead ? { id: e.yt, ahead: true } : { id: e.yt }, e.idx ? { recording: e.idx } : {});
        try { ref = await act('ares.song_save', hint); }
        catch (err) {
          // After a restart the host no longer remembers which results it offered: look the
          // song up again, then save it.
          if (!/search again/i.test(err.message || '')) throw err;
          if (e.upload) await act('ares.yt_uploads', { query: 'https://youtu.be/' + e.yt }).catch(() => []);
          else await act('ares.songs', { query: (e.name ? e.name + ' ' : '') + e.title }).catch(() => []);
          ref = await act('ares.song_save', hint);
        }
      } else ref = await act('ares.index_play', { id: e.idx });
      syncDrive();
      await loadLibraryData();
      const item = lib.get(tkey(ref.artist, ref.track));
      if (!item) throw new Error('Saved, but not in the Library yet. Try again.');
      return savedEntry(e, item) || entryFromLib(item);
    };
    e.resolving = ahead ? (resolveChain = resolveChain.catch(() => {}).then(work)) : work();
    e.resolving.catch(() => { e.resolving = null; });
    return e.resolving;
  }
  // Whatever plays next is made ready ahead, whoever put it there: Up next changed by Play
  // next, Add to queue or a drag gets it too, not only autoplay (APV, Dec 25). Not while the
  // song playing is itself still being found: its own download comes first, and it asks for
  // the next one once it has played.
  let prefetchTimer = null;
  function prefetchSoon() { clearTimeout(prefetchTimer); prefetchTimer = setTimeout(prefetchNext, 400); }
  function prefetchNext() {
    const epoch = queueEpoch;
    const n = P.queue[0];
    if (!n || !n.pending || n.resolving) return;
    if (!P.current || P.current.pending) return;
    resolveEntry(n, true).then((r) => {
      if (queueEpoch !== epoch) return;
      const i = P.queue.indexOf(n);
      if (i < 0) return;
      P.queue[i] = r;
      if (P.unshuffled) {
        const j = P.unshuffled.indexOf(n);
        if (j >= 0) P.unshuffled[j] = r;
      }
      renderQueues(); saveSoon();
    }).catch(() => {});
  }
  // From the tap to the player's first playing event (starttime.go).
  let startClock = null;
  const sinceTap = () => startClock ? Math.round(performance.now() - startClock.t0) : 0;
  function startReported() {
    const m = startClock; startClock = null;
    if (!m || P.restoring) return;
    act('ares.start_time', { title: m.title, video: m.video || '', find_ms: m.find || 0, ready_ms: m.ready || 0, sound_ms: Math.round(performance.now() - m.t0),
      saved: !!m.saved, ahead: !!m.ahead, nudged: !!m.nudged, through: state && state.listener ? 'anchor' : '' }).catch(() => {});
  }
  function load(e, autoplay, position = 0, overlap = null, previousStart = null) {
    if (startingMix && !sameSong(e, mixSeed)) { ++mixRequest; startingMix = false; autoplayNote = ''; }
    if (e?.pending) e = savedEntry(e) || e;
    if (!P.restoring) refreshEntryLabels(e);
    const serial = ++loadSerial;
    const warm = autoplay && !position && preparedFade?.entry === e && !preparedFade.deck.error ? preparedFade : null;
    overlap = !!warm && overlap === warm;
    if (!warm) stopFade();
    delayedSeek = null; retryCount = 0; clearTimeout(retryTimer); clearTimeout(stallTimer);
    setBuffering('');
    // Only an explicit handoff keeps the clock. Two taps can have the same title.
    startClock = autoplay && e ? previousStart || { t0: performance.now(), video: e.yt || '', saved: !e.pending } : null;
    if (startClock) { startClock.title = e.title; startClock.serial = serial; }
    pausedByPerson = !autoplay;
    if (e && e.pending) {
      flushListen(P.current);
      P.current = e; P.started = false;
      // Stop the song before: nothing of it plays (Play while finding would resume it) and
      // its position isn't shown, saved or sent to the lock screen as this song's.
      useMedia('');
      $('player').hidden = false;
      renderNow(); renderQueues(); markPlaying(); tick(); mediaMeta(); nativeLoadArt(e); nativeUpdate();
      setBuffering('Finding song…'); renderPlaying();
      $('now-sub').textContent = 'Finding ' + e.title + '…';
      const fail = (err) => {
          if (serial !== loadSerial) return;
          const m = /on YouTube: (.*?)\. Nothing/.exec(err.message);
          if (m) {
            e.miss = m[1];
            const s = lastSearch && lastSearch.index && (lastSearch.index.songs || []).find(x => x.id === e.idx);
            if (s) s.miss = m[1];
            if (lastSearch && !$('search').hidden) renderResults();
          }
          // A song that can't be found or saved says why. Ares moves on to the next one,
          // but stops once songs keep failing (two for the same reason, or three in a row),
          // so a blocked connection never turns into an endless "Finding…".
          const reason = (err.message || 'Something went wrong.').replace(/\s+/g, ' ').trim();
          console.warn('Ares: could not play ' + e.title + ': ' + reason);
          failStreak++;
          const same = reason === lastFailure; lastFailure = reason;
          e.failed = reason; startClock = null; setBuffering(''); renderPlaying(); markPlaying();
          if (!P.queue.length || failStreak >= 3 || (failStreak >= 2 && same)) {
            renderNow(); renderQueues();
            $('now-sub').textContent = 'Couldn’t play: ' + reason + (e.yt ? ' Tap for details.' : '');
            toast((failStreak > 1 ? 'Stopped: ' + failStreak + ' songs in a row wouldn’t play. ' : 'Couldn’t play ' + e.title + '. ') + reason, true);
            return;
          }
          toast('Skipped ' + e.title + '. ' + reason, true);
          next();
        };
      // A YouTube song starts playing while it downloads when the host can stream it;
      // otherwise the player waits for the saved copy, as before. An index song first gets
      // its upload (findVideo), then streams the same way.
      return findVideo(e).then(() => {
        if (serial !== loadSerial) return;
        if (startClock && e.idx) { startClock.find = sinceTap(); startClock.video = e.yt || ''; }
        const known = savedEntry(e);
        if (known) {
          if (startClock) startClock.saved = true;
          return load(known, autoplay && !pausedByPerson, position, null, startClock);
        }
        const saved = resolveEntry(e);
        const stream = e.yt && !e.noStream ? streamWhenReady(e.yt, saved, serial) : Promise.resolve(null);
        // Looked up ahead: the opening seconds are on the host already. The page asks for
        // them at the same moment as it asks the host to start (one round trip, not two);
        // if the host can't stream after all, the player moves to the saved copy.
        if (state?.listener && e.yt && !e.noStream && hasOpening(e.yt)) {
          if (startClock) { startClock.ready = sinceTap(); startClock.ahead = true; }
          return playStream(e, '/api/partial/' + e.yt, autoplay, saved, fail);
        }
        return stream.then((s) => {
          if (serial !== loadSerial) return;
          if (startClock && s && s.url) { startClock.ready = sinceTap(); startClock.ahead = !!s.ahead; }
          if (s && s.url) return playStream(e, s.url, autoplay, saved, fail);
          return saved.then((r) => { if (serial === loadSerial) return load(r, autoplay && !pausedByPerson, position, null, startClock); });
        });
      }).catch(fail);
    }
    flushListen(P.current);
    P.current = e; P.started = false; P.logged = false;
    if (warm) usePreparedDeck(warm, overlap);
    else selectSaved(e, autoplay, position);
    if (overlap) { P.started = true; startClock = null; listenAt = performance.now(); }
    else if (autoplay) setBuffering('Loading…');
    $('player').hidden = false;
    renderNow(); renderQueues(); markPlaying(); mediaMeta(); refreshLyrics(); saveSoon();
    loadGain(e);
    if (!P.restoring) maybeAutoplay();
    prefetchNext();
    nativeLoadArt(e); nativeUpdate();
    if (P.suggest) { P.recent.push(tkey(e.artist, e.track)); if (P.recent.length > 50) P.recent.shift(); }
    if (overlap) { renderPlaying(); tick(); positionState(); return Promise.resolve(); }
    if (!autoplay) return Promise.resolve();
    const selected = e;
    return audio.play().then(() => { if (P.current === selected && audio === media) P.started = true; })
      .catch((err) => { if (P.current === selected) playError(err); });
  }
  // The host bounds each readiness check to 25 seconds so a paired
  // connection can return headers in time. A cold extractor can take
  // longer. Keep waiting on the same job until it starts, saves or loses
  // its turn. A finished save never waits behind another readiness check.
  async function streamWhenReady(id, saved, serial) {
    const done = saved.then(() => null, () => null);
    while (serial === loadSerial) {
      const stream = await Promise.race([act('ares.song_stream', { id }).catch(() => null), done]);
      if (!stream?.pending) return stream;
    }
    return null;
  }
  // playStream plays a song from its download in progress. The saved copy takes over the
  // entry (likes, history, Up next) once the download is imported; the sound carries on
  // from the same file. If the stream breaks, the saved copy plays from the same point.
  function playStream(e, url, autoplay, saved, fail) {
    P.logged = false; pendingSeek = 0;
    const serial = loadSerial;
    e.stream = url;
    console.info('Ares: streaming ' + e.title);
    useMedia(url);
    renderNow(); renderQueues(); markPlaying(); mediaMeta(); saveSoon();
    nativeLoadArt(e); nativeUpdate();
    saved.then((r) => {
      if (serial !== loadSerial || P.current !== e) return;
      r.stream = url;
      P.current = r;
      // The same partial response normally plays to the end. Switch only
      // for a failed connection or a seek beyond the downloaded range.
      if (delayedSeek != null) resumeSaved(r, delayedSeek);
      else checkStreamStall();
      renderNow(); renderQueues(); markPlaying(); mediaMeta(); refreshLyrics(); saveSoon();
      loadGain(r);
      if (!P.restoring) maybeAutoplay();
      prefetchNext();
      nativeLoadArt(r); nativeUpdate();
    }, (err) => {
      if (serial !== loadSerial || P.current !== e) return;
      useMedia(''); delayedSeek = null;
      fail(err);
    });
    if (!autoplay || pausedByPerson) return Promise.resolve();
    return audio.play().then(() => { if (P.current === e) P.started = true; })
      .catch((err) => { if (P.current === e) playError(err); });
  }
  // Length of the song playing: the stream of a song still downloading may not know it.
  const songLength = () => isFinite(audio.duration) && audio.duration > 0 ? audio.duration : (P.current && P.current.durationMs / 1000) || 0;
  // The target belongs to this playback attempt, never to the entry
  // (which may be reused by Previous, repeat or another tap).
  let delayedSeek = null, retryCount = 0, retryTimer = 0, stallTimer = 0;
  // An interrupted progressive response can wait indefinitely without an
  // error. A new source gets a chance to start. Once playback has begun,
  // a depleted buffer can use the saved file on the next turn.
  function checkStreamStall() {
    const cur = P.current, serial = loadSerial;
    const stalled = () => audio === media && !media.paused && !media.seeking && !media.ended &&
      media.readyState < HTMLMediaElement.HAVE_FUTURE_DATA && media.getAttribute('src') === cur.stream;
    if (!cur?.stream || cur.pending || !stalled()) return;
    clearTimeout(stallTimer);
    stallTimer = setTimeout(() => {
      if (serial === loadSerial && cur === P.current && stalled()) resumeSaved(cur, playhead());
    }, P.started ? 0 : 700);
  }
  const wantsPlayback = () => delayedSeek != null || (P.current?.pending && !P.current.failed && !media.getAttribute('src')) ?
    !pausedByPerson : !audio.paused;
  const playhead = () => delayedSeek ?? (pendingSeek || audio.currentTime || 0);
  function setBuffering(message) {
    $('player').setAttribute('aria-busy', String(!!message));
    $('np-state').textContent = message || 'Playing from';
    $('np-pp').setAttribute('aria-busy', String(!!message));
    nativeUpdate();
  }
  function resumeSaved(entry, at) {
    delayedSeek = null;
    clearTimeout(retryTimer);
    useMedia(srcOf(entry), at);
    setBuffering(pausedByPerson ? '' : 'Buffering…');
    if (!pausedByPerson) media.play().catch(playError);
    renderPlaying(); nativeUpdate();
  }
  function waitForSaved(at) {
    delayedSeek = at;
    media.pause();
    setBuffering('Waiting for download…');
    renderPlaying(); nativeUpdate(); tick();
  }
  function seekTo(t) {
    if (!Number.isFinite(t)) return;
    stopFade();
    t = Math.max(0, t);
    const cur = P.current;
    if (audio === media && cur?.stream && media.getAttribute('src') === cur.stream) {
      for (let i = 0; !media.error && i < media.buffered.length; i++) {
        if (t < media.buffered.start(i) || t > media.buffered.end(i)) continue;
        const waiting = delayedSeek != null;
        delayedSeek = null;
        media.currentTime = t;
        if (waiting && !pausedByPerson) media.play().catch(playError);
        return;
      }
      if (!cur.pending) resumeSaved(cur, t);
      else {
        waitForSaved(t);
        toast('Jumping there as soon as the song has downloaded');
      }
      return;
    }
    if (audio === media && !media.readyState) { pendingSeek = t; return; }
    audio.currentTime = isFinite(audio.duration) ? Math.min(t, audio.duration) : t;
  }
  function playNow(e, from) {
    if (P.current && (P.started || !audio.paused)) pushPlayed(P.current);
    if (from) { P.from = from; P.radio = !!e.songRadio && from.startsWith('Radio · '); }
    return load(e, true);
  }
  function suggestedTrack() {
    if (!P.suggest || !P.current) return null;
    const excluded = new Set([...P.recent, tkey(P.current.artist, P.current.track), ...P.queue.map(t => tkey(t.artist, t.track))]);
    const choices = P.candidates.filter(t => t.available && !t.local_import && t.track_record && !excluded.has(tkey(t.artist, t.track)));
    const t = choices.find(t => t.artist !== P.current.artist) || choices[0];
    if (!t) return null;
    return Object.assign(entryFromLib(t), { reason: t.artist !== P.current.artist ? 'Saved in Library · different artist' : 'Saved in Library' });
  }
  function takeNext() {
    if (P.queue.length) { const n = P.queue.shift(); if (P.unshuffled) P.unshuffled = P.unshuffled.filter(x => x !== n); return n; }
    const s = suggestedTrack(); if (s) return s;
    if (P.repeat === 'all') {
      const loop = [...P.played, P.current].filter(Boolean);
      if (!loop.length) return null;
      P.played = [];
      const ordered = P.shuffle ? shuffleArray(loop.slice()) : loop;
      const first = ordered.shift();
      P.queue = ordered; P.unshuffled = P.shuffle ? loop.slice() : null;
      return first;
    }
    return null;
  }
  function next(overlap = null) {
    const cur = P.current;
    const n = takeNext();
    if (!n) { renderQueues(); return false; }
    if (cur && (P.started || !audio.paused)) pushPlayed(cur);
    if (P.repeat === 'all' && cur && n === cur) P.played = [];
    load(n, true, 0, overlap);
    return true;
  }
  function prev() {
    if (playhead() > 3 || !P.played.length) { seekTo(0); return; }
    if (P.queue.length >= 100) { seekTo(0); return; }
    const p = P.played.pop();
    if (P.current) { P.queue.unshift(P.current); if (P.unshuffled) P.unshuffled.unshift(P.current); }
    load(p, true);
  }
  // Explicit adds never partially insert a collection that would overflow the 100-track queue.
  function queueAdd(entries, nextUp) {
    entries = entries.filter(Boolean);
    if (!entries.length) return false;
    // A song you add replaces radio's or autoplay's copy of it, and goes ahead of their
    // picks, the way a music app keeps what you queued before what it suggested.
    const picked = (x) => x.auto && entries.some(e => sameSong(x, e));
    const keep = P.queue.filter(x => !picked(x));
    if (keep.length + entries.length > 100) { toast('Up next holds 100 tracks', true); return false; }
    P.queue = keep;
    if (P.unshuffled) P.unshuffled = P.unshuffled.filter(x => !picked(x));
    entries = entries.map(e => e.auto ? { ...e, auto: undefined } : e);
    const add = (list) => {
      if (nextUp) { list.unshift(...entries); return; }
      const at = list.findIndex(x => x.auto);
      if (at < 0) list.push(...entries); else list.splice(at, 0, ...entries);
    };
    add(P.queue); if (P.unshuffled) add(P.unshuffled);
    $('player').hidden = false;
    if (!P.current) { const first = P.queue.shift(); load(first, false); }
    renderQueues(); saveSoon();
    toast(entries.length === 1 ? (nextUp ? 'Playing next: ' : 'Added to Up next: ') + entries[0].title : entries.length + ' tracks added to Up next');
    return true;
  }
  function playCollection(entries, from) {
    entries = entries.filter(e => e && e.available !== false);
    if (!entries.length) { toast('Nothing playable here', true); return; }
    if (P.queue.length + entries.length - 1 > 100) { toast('This will not fit in Up next (100 tracks)', true); return; }
    const [first, ...rest] = entries;
    // A new list replaces autoplay's leftover picks and any queued copy of the same songs.
    const keys = new Set(entries.flatMap(e => [tkey(e.artist, e.track), e.yt || videoOf(e), songKey(e.title, e.name)]).filter(k => k && k !== '\0'));
    const keep = (x) => !x.auto && !keys.has(tkey(x.artist, x.track)) && !keys.has(x.yt || videoOf(x) || '-') && !keys.has(songKey(x.title, x.name));
    P.queue = P.queue.filter(keep); if (P.unshuffled) P.unshuffled = P.unshuffled.filter(keep);
    P.queue.unshift(...rest); if (P.unshuffled) P.unshuffled.unshift(...rest);
    playNow(first, from);
  }
  // A radio start is a replacement, including the shuffle backup and
  // any prepared audio. Explicit additions made afterwards still go first.
  let queueEpoch = 1, mixRequest = 0;
  function replaceQueue() {
    stopFade();
    // Two clients may both start from the same session. Use a clock
    // value for replacements only, never for a periodic position save.
    queueEpoch = Math.max(queueEpoch + 1, Date.now());
    ++mixRequest; startingMix = false; mixSeed = null;
    clearTimeout(prefetchTimer);
    P.queue = []; P.unshuffled = P.shuffle ? [] : null;
    autoplayFor = autoplayNote = '';
    gaplessCheck();
  }
  function beginMix(e) {
    replaceQueue();
    P.repeat = 'off'; audio.loop = false;
    P.auto = true; P.suggest = false; syncQueueOpts();
    P.from = 'Radio · ' + e.title;
    P.radio = true;
    e.songRadio = true;
  }
  // A tap in Search starts the selected song and its station without
  // covering Search. An explicit Start radio also opens Up next.
  function playSongRadio(e) {
    if (!e || e.available === false) return;
    beginMix(e);
    const started = playNow(e, P.from);
    saveNow();
    return started;
  }
  async function radioSongs(seed) {
    const list = await act('ares.song_radio', seed);
    if (list?.some(song => song.repaired)) await loadLibraryData();
    return list;
  }
  function radioEntry(song, radio) {
    const e = ytEntry(song), saved = libItem(e);
    const item = saved?.available ? Object.assign(entryFromLib(saved), { yt: e.yt }) : e;
    return Object.assign(item, radio ? { auto: 'radio' } : { reason: 'Autoplay', auto: 'autoplay' });
  }
  function setShuffle(on) {
    if (on === P.shuffle) return;
    P.shuffle = on;
    if (on) { P.unshuffled = P.queue.slice(); shuffleArray(P.queue); }
    else if (P.unshuffled) {
      const left = new Set(P.queue);
      const ordered = P.unshuffled.filter(e => left.has(e));
      P.queue = [...ordered, ...P.queue.filter(e => !ordered.includes(e))];
      P.unshuffled = null;
    }
    renderControls(); renderQueues(); saveSoon(); nativeUpdate();
    toast(on ? 'Shuffle on' : 'Shuffle off');
  }
  function cycleRepeat() {
    P.repeat = { off: 'all', all: 'one', one: 'off' }[P.repeat] || 'off';
    audio.loop = P.repeat === 'one' && P.sleep?.mode !== 'track';
    gaplessCheck();
    renderControls(); saveSoon();
    toast({ off: 'Repeat off', all: 'Repeat all', one: 'Repeat this track' }[P.repeat]);
  }
  function setSpeed(v) {
    stopFade();
    P.speed = v;
    if (audio === sequence && v !== 1) sequence.fallback();
    media.defaultPlaybackRate = media.playbackRate = v;
    $('np-speed-label').textContent = (v === 1 ? '1' : String(v)) + '×';
    saveSoon(); positionState();
  }
  let pausedByPerson = false;
  function pausePlayer() {
    pausedByPerson = true;
    stopFade();
    audio.pause();
    setBuffering(''); renderPlaying(); nativeUpdate(); saveSoon();
  }
  function resumePlayer() {
    if (!P.current) { if (P.queue.length) next(); return; }
    pausedByPerson = false;
    if (delayedSeek != null) {
      if (!P.current.pending) resumeSaved(P.current, delayedSeek);
      else { setBuffering('Waiting for download…'); renderPlaying(); nativeUpdate(); }
      return;
    }
    if (P.current.pending && !media.getAttribute('src')) {
      if (!P.current.failed) { setBuffering('Finding song…'); renderPlaying(); nativeUpdate(); return; }
      failStreak = 0; delete P.current.failed; load(P.current, true); return;
    }
    if (audio === media && media.error) { retryCount = 0; renderNow(); resumeSaved(P.current, playhead()); return; }
    // A restored session is deliberately cheap until the first real Play.
    if (audio === media && !P.started && !P.current.pending && P.queue.length && canJoin() &&
        sequence.accepts(P.current, libItem(P.current), state?.listener)) selectSaved(P.current, true, playhead());
    if (P.radio && !P.queue.length && !P.current.pending) maybeAutoplay();
    audio.play().catch(playError);
  }
  function togglePlay() {
    if (wantsPlayback()) pausePlayer(); else resumePlayer();
  }

  // Sleep timer: a number of minutes, or the end of the current track.
  let sleepTick = null;
  function setSleep(mode) {
    if (P.sleep && P.sleep.timer) clearTimeout(P.sleep.timer);
    clearInterval(sleepTick);
    P.sleep = null;
    if (sleepMul !== 1) { sleepMul = 1; applyVolume(); }
    if (mode === 'track') P.sleep = { mode };
    else if (mode > 0) {
      const until = Date.now() + mode * 60000;
      P.sleep = { mode: 'min', until, timer: setTimeout(() => { pausePlayer(); setSleep(0); toast('Sleep timer: paused'); }, mode * 60000) };
      P.sleep.fadeTimer = setTimeout(() => { const iv = setInterval(() => { if (!P.sleep || P.sleep.until !== until) { clearInterval(iv); return; } sleepFade(); }, 250); }, Math.max(0, mode * 60000 - 11000));
      sleepTick = setInterval(renderSleep, 15000);
    }
    audio.loop = P.repeat === 'one' && mode !== 'track';
    gaplessCheck();
    renderSleep();
    toast(mode === 'track' ? 'Pausing at the end of this track' : mode > 0 ? 'Pausing in ' + mode + ' minutes' : 'Sleep timer off');
  }
  function renderSleep() {
    const s = P.sleep;
    $('np-sleep-label').textContent = !s ? 'Sleep' : s.mode === 'track' ? 'End of track' : Math.max(1, Math.ceil((s.until - Date.now()) / 60000)) + ' min';
    $('np-sleep').classList.toggle('on', !!s);
  }


  // ---------- Listening log, autoplay, crossfade, gapless and leveling ----------
  const cfg = () => (state && state.config) || {};
  const isPrivate = () => !!(P.privateUntil && P.privateUntil > Date.now());
  // Seconds actually heard, counted from wall time while playing (not from seeks).
  let listenMs = 0, listenAt = 0;
  function countListen() {
    const now = performance.now();
    if (listenAt && !audio.paused) listenMs += Math.min(now - listenAt, 1500) * (audio.playbackRate || 1);
    listenAt = audio.paused ? 0 : now;
  }
  function flushListen(e, keepalive) {
    countListen();
    const secs = Math.round(listenMs / 1000);
    listenMs = 0;
    if (!e || secs < 1 || !P.historyEnabled || isPrivate()) return;
    const send = (ref) => {
      const body = JSON.stringify(Object.assign(ref, { seconds: Math.min(secs, 21600) }));
      fetch('/api/action/ares.play_log', { method: 'POST', credentials: 'same-origin', keepalive: !!keepalive,
        headers: { 'X-Ares': '1', 'Content-Type': 'application/json' }, body }).catch(() => {});
    };
    // A song heard from its download before it was saved is logged once it is saved.
    // (Logging it by its missing saved copy threw, and the tap that changed songs was lost.)
    const ref = refOf(e);
    if (ref) send(ref);
    else if (e.resolving) e.resolving.then((r) => { const rr = refOf(r); if (rr) send(rr); }, () => {});
  }
  window.addEventListener('pagehide', () => flushListen(P.current, true));

  let autoplayFor = '', autoplayNote = '';
  async function maybeAutoplay() {
    const e = P.current;
    if (startingMix) return;
    if (!e || P.suggest || P.repeat !== 'off' || !P.auto || P.queue.length > 2) return;
    // Radio refills itself as it runs low; autoplay adds related tracks when Up next ends
    // (and keeps topping up its own picks), but never mixes into a queue you built.
    const radio = !!P.radio;
    const onlyAuto = P.queue.every(x => !!x.auto);
    if (!radio && !(cfg().autoplay && onlyAuto)) return;
    if (!radio && P.queue.length && !onlyAuto) return;
    const k = tkey(e.artist, e.track);
    if (autoplayFor === k) return;
    autoplayFor = k; autoplayNote = '';
    const request = ++mixRequest;
    const stale = () => request !== mixRequest || P.repeat !== 'off' || !P.auto || P.suggest || P.queue.length > 2 || !sameSong(P.current, e);
    if (e.idx && !e.songRadio) {
      // Only songs in the music index, never the same song twice.
      try {
        const seen = [e, ...P.played.slice(-50), ...P.queue].map(x => x.idx).filter(Boolean);
        const songs = await act('ares.index_radio', { id: e.idx, exclude: seen, limit: 10 });
        if (stale()) return;
        const add = songs.slice(0, Math.min(10, 100 - P.queue.length)).map(s => Object.assign(idxEntry(s), radio ? { auto: 'radio' } : { reason: 'Autoplay', auto: 'autoplay' }));
        if (add.length) { P.queue.push(...add); if (P.unshuffled) P.unshuffled.push(...add); renderQueues(); saveSoon(); prefetchNext(); return; }
      } catch (_) { /* fall back to catalog radio */ }
    }
    // YouTube Music's own radio for the song works for anything: a search result, a saved
    // song or an index song. Saved files without a known video are looked up by name.
    if (stale()) return;
    if (e.yt || videoOf(e) || e.idx || e.draftHash || e.title) {
      try {
        const seen = new Set([e, ...P.played.slice(-80), ...P.queue].flatMap(x => [x.yt || videoOf(x), songKey(x.title, x.name)]).filter(Boolean));
        const list = await radioSongs({ video: e.yt || videoOf(e) || '', title: e.title || '', artist: e.name || '' });
        // The song may have become its saved copy while radio loaded: still the same song.
        if (stale()) return;
        const add = (list || []).filter(y => !seen.has(y.id) && !seen.has(songKey(y.title, y.artist))).slice(0, Math.min(10, 100 - P.queue.length))
          .map(y => radioEntry(y, radio)).filter(y => !P.queue.some(x => sameSong(x, y)));
        if (add.length) { P.queue.push(...add); if (P.unshuffled) P.unshuffled.push(...add); renderQueues(); saveSoon(); prefetchNext(); return; }
      } catch (err) { if (stale()) return; autoplayNote = 'Autoplay couldn’t find songs: ' + (err.message || 'no answer'); renderQueues(); }
    }
    if (stale()) return;
    try {
      const r = await act('ares.radio', { artist: e.artist, track: e.track, limit: 15 });
      if (stale()) return;
      const recent = new Set([k, ...P.played.slice(-30).map(x => tkey(x.artist, x.track)), ...P.queue.map(x => tkey(x.artist, x.track))]);
      const add = (r.tracks || []).filter(v => v.available && !recent.has(tkey(v.artist, v.track))).slice(0, Math.min(10, 100 - P.queue.length))
        .map(v => Object.assign(entryFromView(v), radio ? { auto: 'radio' } : { reason: 'Autoplay', auto: 'autoplay' }));
      if (!add.length) return;
      P.queue.push(...add); if (P.unshuffled) P.unshuffled.push(...add);
      renderQueues(); saveSoon();
    } catch (_) { /* radio needs catalog metadata; nothing to add */ }
  }

  const gainCache = new Map();
  let curGain = null, fadeMul = 1, sleepMul = 1;
  let preparedFade = null, mixing = null, fadeWake = 0;
  let userVol = 1;
  try { const v = parseFloat(localStorage.getItem('ares-volume')); if (v >= 0 && v <= 1) userVol = v; } catch (_) {}
  function volumeFor(gain, scale = fadeMul) {
    const g = cfg().normalize && gain != null ? Math.min(1, Math.max(0.05, Math.pow(10, gain / 20))) : 1;
    return Math.max(0, Math.min(1, g * scale * sleepMul * userVol));
  }
  function applyVolume() {
    if (mixing) mixing.outgoing.volume = volumeFor(mixing.db, 1 - fadeMul);
    audio.volume = volumeFor(curGain);
    if (sequence.ahead) sequence.setLevel(sequence.ahead, volumeFor(sequence.ahead.db));
  }
  // Volume lives in this browser (like a device's own volume), not on the host.
  function setVolume(v, store) {
    userVol = Math.max(0, Math.min(1, v));
    for (const id of ['vol', 'np-vol']) { const r = $(id); if (r) { r.value = String(Math.round(userVol * 100)); paintRange(r); r.setAttribute('aria-valuetext', Math.round(userVol * 100) + '%'); } }
    if (store) try { localStorage.setItem('ares-volume', String(userVol)); } catch (_) {}
    applyVolume();
  }
  for (const id of ['vol', 'np-vol']) $(id).addEventListener('input', (e) => setVolume(Number(e.target.value) / 100, true));
  setVolume(userVol, false);
  // Sleep timer fade: the last 10 seconds before it pauses get quieter.
  function sleepFade() {
    const s = P.sleep;
    let left = Infinity;
    if (s && s.mode === 'min') left = (s.until - Date.now()) / 1000;
    else if (s && s.mode === 'track' && isFinite(audio.duration)) left = (audio.duration - audio.currentTime) / (audio.playbackRate || 1);
    const m = left < 10 ? Math.max(0, left / 10) : 1;
    if (m !== sleepMul) { sleepMul = m; applyVolume(); }
  }
  async function gainFor(e) {
    if (!cfg().normalize || !e) return null;
    const k = tkey(e.artist, e.track);
    if (!gainCache.has(k)) {
      let g = null;
      try { const r = await act('ares.lyrics', refOf(e)); if (typeof r.gain_db === 'number') g = r.gain_db; } catch (_) {}
      gainCache.set(k, g);
    }
    return gainCache.get(k);
  }
  async function loadGain(e) {
    curGain = gainCache.get(tkey(e.artist, e.track)) ?? null;
    applyVolume();
    const db = await gainFor(e);
    if (P.current === e) { curGain = db; applyVolume(); }
  }

  // Keep the outgoing decoder playing. Open the *next* source on the
  // spare element and never lower the current one until its successor is
  // buffered through the overlap and play() has actually succeeded.
  function releaseDeck(deck) {
    deck.pause(); deck.removeAttribute('src'); deck.load();
  }
  function stopFade() {
    clearTimeout(fadeWake);
    if (preparedFade) { releaseDeck(preparedFade.deck); preparedFade = null; }
    if (!mixing) return;
    clearInterval(mixing.timer);
    releaseDeck(mixing.outgoing);
    mixing = null; fadeMul = 1; applyVolume();
  }
  function usePreparedDeck(slot, overlap) {
    clearTimeout(fadeWake);
    preparedFade = null;
    const outgoing = media;
    outgoing.removeAttribute('id');
    media = audio = slot.deck;
    media.id = 'audio';
    media.loop = false;
    pendingSeek = 0;
    if (!overlap) {
      releaseDeck(outgoing);
      fadeMul = 1;
    } else {
      // Complementary linear amplitudes also bound the sum for identical
      // full-scale signals. Follow media time instead of an interval count.
      mixing = { outgoing, db: curGain, length: outgoing.duration - outgoing.currentTime };
      fadeMul = 0;
      mixing.timer = setInterval(() => {
        if (outgoing.ended || outgoing.paused || outgoing.error) { stopFade(); return; }
        fadeMul = Math.min(1, Math.max(0, 1 - (outgoing.duration - outgoing.currentTime) / mixing.length));
        applyVolume();
        if (nativeBridge && !mixing.reported && !media.paused && media.currentTime > .10 &&
            media.volume > 0 && outgoing.volume > 0 && fadeMul > .1 && fadeMul < .9) {
          mixing.reported = true;
          console.info('Ares: crossfade active', mixing.length.toFixed(2), media.currentTime.toFixed(2), fadeMul.toFixed(2));
        }
      }, 20);
    }
    curGain = slot.db;
    applyVolume();
  }
  function crossfadeCheck() {
    clearTimeout(fadeWake);
    if (mixing) return;
    const cf = Number(cfg().crossfade_s) || 0;
    const e = P.queue[0];
    // Reuse the spare decoder for ordinary streamed transitions too. A
    // separate preload URL would fetch the beginning twice on My Anchor.
    const gapless = !cf && state?.listener && canJoin();
    if ((!cf && !gapless) || audio !== media || !P.auto || P.repeat === 'one' || P.sleep?.mode === 'track' ||
        !e || e.pending || !P.started || media.paused || media.ended || !isFinite(media.duration)) {
      if (preparedFade && !(media.ended && preparedFade.entry === e)) stopFade();
      return;
    }
    if (preparedFade && (preparedFade.entry !== e || preparedFade.gapless !== gapless)) stopFade();
    const left = media.duration - media.currentTime;
    const span = Math.min(cf * P.speed, media.duration / 2, e.durationMs ? e.durationMs / 2000 : Infinity);
    if (media.seeking || left > span + 8 * P.speed) {
      if (preparedFade && !media.seeking) stopFade();
      return;
    }
    if (!preparedFade) {
      const deck = decks.find(d => d !== media);
      const slot = preparedFade = { entry: e, deck, db: null, gapless };
      deck.volume = 0;
      deck.preload = gapless ? 'metadata' : 'auto';
      deck.defaultPlaybackRate = deck.playbackRate = P.speed;
      deck.src = srcOf(e);
      gainFor(e).then(db => { slot.db = db; });
    }
    const slot = preparedFade, deck = slot.deck;
    if (gapless || slot.starting || slot.failed) return;
    if (left > span + 0.01) {
      fadeWake = setTimeout(crossfadeCheck, Math.max(20, 1000 * (left - span) / P.speed));
      return;
    }
    // A late, short, refused or incomplete source gets the ordinary end
    // transition. Never fade to silence in anticipation of a network reply.
    if (left < span - .20 * P.speed || left < .1 || media.readyState < 3 ||
        deck.readyState < 3 || deck.duration < span || !deck.buffered.length ||
        deck.buffered.start(0) > .05 || deck.buffered.end(0) < span) return;
    slot.starting = true;
    deck.play().then(() => {
      if (preparedFade !== slot) return;
      if (media.paused || media.seeking || deck.paused || deck.readyState < 3 || P.queue[0] !== e ||
          media.duration - media.currentTime < span - .25 * P.speed) { stopFade(); return; }
      next(slot);
    }, () => { slot.failed = true; });
  }

  // Schedule only the first resolved entry, cancelling immediately on a
  // reorder, clear, sleep timer or radio replacement. A partial source
  // continues on its media element, even when it becomes a saved entry.
  const preloadEl = new Audio(); preloadEl.preload = 'auto'; preloadEl.muted = true;
  let preloadedFor = '';
  function gaplessCheck() {
    crossfadeCheck();
    const next = canJoin() && !P.queue[0]?.pending ? P.queue[0] : null;
    const near = next && isFinite(audio.duration) && audio.duration - audio.currentTime <= 20;
    const scheduled = near && audio === sequence && sequence.accepts(next, lib.get(tkey(next.artist, next.track)), state?.listener);
    if (audio === sequence) {
      const old = sequence.ahead;
      sequence.preload(scheduled ? next : null, scheduled ? srcOf(next) : '');
      const slot = sequence.ahead;
      if (slot && slot !== old) {
        slot.level = volumeFor(null);
        gainFor(next).then(db => {
          if (sequence.ahead === slot) { slot.db = db; sequence.setLevel(slot, volumeFor(db)); }
        });
      }
    }
    const src = near && !scheduled && !state?.listener ? srcOf(next) : '';
    if (src === preloadedFor) return;
    preloadedFor = src;
    if (src) preloadEl.src = src + '?preload=1';
    else preloadEl.removeAttribute('src');
    preloadEl.load();
  }

  // Android app: the system media session (notification, lock screen, headphone buttons) mirrors
  // this player through the app's bridge and sends its button presses back here.
  const nativeBridge = (window.AresNative && typeof window.AresNative.update === 'function') ? window.AresNative : null;
  let nativeArt = { key: '', data: '' }, nativeTimer = 0, nativeHad = false, nativeNeedsPosition = false;
  function nativeUpdate() {
    if (!nativeBridge) return;
    clearTimeout(nativeTimer);
    nativeTimer = setTimeout(nativeSend, 120);
  }
  // A delayed system action must not toggle the next track. Send an
  // opaque per-entry token, never a library ID or a private path.
  // Each node connection opens a new document. A previous notification
  // must not target the first song after a reload or a host switch.
  const heartGeneration = crypto.getRandomValues(new Uint32Array(2)).join('');
  let heartKey, heartSerial = 0;
  function heartCommand(e) {
    if (!likable(e)) return '';
    const key = tkey(e.artist, e.track) + '/' + (e.draftHash || '');
    if (heartKey !== key) { heartKey = key; ++heartSerial; }
    return (libItem(e)?.liked ? 'unlike:' : 'like:') + heartGeneration + '-' + heartSerial;
  }
  function nativeSend() {
    const e = P.current;
    try {
      if (!e) { if (nativeHad) nativeBridge.stop(); nativeHad = false; return; }
      const d = isFinite(audio.duration) && audio.duration > 0 ? audio.duration : (e.durationMs || 0) / 1000;
      const k = tkey(e.artist, e.track);
      // Keep the notification and wake lock while finding/buffering, but
      // don't let Android extrapolate elapsed time until sound has started.
      const playing = wantsPlayback(), position = Math.round(playhead() * 1000);
      const buffering = playing && (!P.started || $('player').getAttribute('aria-busy') === 'true');
      nativeNeedsPosition = playing && (buffering || !position);
      nativeBridge.update(JSON.stringify({ heart: heartCommand(e), title: e.title || '', artist: e.name || '', album: P.from || '', playing, buffering,
        position_ms: position, duration_ms: Math.round(d * 1000), rate: audio.playbackRate || 1,
        art: nativeArt.key === k ? nativeArt.data : '', can_prev: true, can_next: P.queue.length > 0 || P.repeat === 'all' || !!suggestedTrack() }));
      nativeHad = true;
    } catch (_) { /* the bridge is gone (app closing) */ }
  }
  function nativeLoadArt(e) {
    if (!nativeBridge || !e) return;
    const k = tkey(e.artist, e.track), url = songArt(e);
    if (nativeArt.key === k) return;
    nativeArt = { key: k, data: '' };
    if (!url) return;
    const img = new Image();
    img.onload = () => {
      if (nativeArt.key !== k) return;
      try {
        const c = document.createElement('canvas'); c.width = c.height = 512;
        c.getContext('2d').drawImage(img, 0, 0, 512, 512);
        nativeArt.data = c.toDataURL('image/jpeg', 0.85);
        nativeUpdate();
      } catch (_) {}
    };
    img.src = url;
  }
  window.aresNativeControl = (cmd) => {
    if (typeof cmd !== 'string') return;
    if (cmd && cmd === heartCommand(P.current)) guard(toggleLike)(P.current);
    else if (cmd === 'play') resumePlayer();
    else if (cmd === 'pause') {
      // A pause from the lock screen while a tapped song is still starting is Android's,
      // not the person's (it comes when the player's audio first opens): the song carries on.
      if (startClock && P.current && !P.started) { console.warn('Ares: a pause came from the lock screen while ' + P.current.title + ' was starting; carrying on'); return; }
      pausePlayer();
    }
    else if (cmd === 'next') next();
    else if (cmd === 'prev') prev();
    else if (cmd.startsWith('seek:')) { const ms = Number(cmd.slice(5)); if (isFinite(ms) && ms >= 0) { seekTo(ms / 1000); positionState(); } }
    nativeUpdate();
  };
  if (nativeBridge) for (const ev of ['play', 'pause', 'loadedmetadata', 'ratechange', 'seeked', 'emptied']) onAudio(ev, nativeUpdate);

  onAudio('ended', () => {
    if (P.sleep && P.sleep.mode === 'track') { setSleep(0); toast('Sleep timer: stopped at the end of the track'); return; }
    if (delayedSeek != null) return;
    if (P.current && P.auto) { if (!next()) { audio.currentTime = 0; saveSoon(); } } else saveSoon();
  });
  onAudio('loadedmetadata', () => {
    const to = pendingSeek; pendingSeek = 0;
    if (to > 0 && isFinite(audio.duration)) audio.currentTime = Math.min(to, Math.max(0, audio.duration - 0.01));
    audio.playbackRate = P.speed;
    tick();
  });
  // A tapped song that has loaded starts by itself (APV, Dec 25: a song sat loaded, at 0:00
  // with the play button showing, until the player bar was tapped). Unless the person paused
  // it, a song that can play and hasn't started a moment after it could is started.
  function nudgeSoon(why) {
    const m = startClock, cur = P.current, serial = loadSerial, source = audio;
    if (delayedSeek != null || audio !== media || !m || !cur || !audio.paused || pausedByPerson || !audio.getAttribute('src')) return;
    setTimeout(() => {
      // A completed save replaces the pending row while the same tap
      // and source are still starting. A skip or a new tap changes serial.
      if (startClock !== m || serial !== loadSerial || audio !== source || delayedSeek != null ||
          !P.current || !audio.paused || pausedByPerson || audio.readyState < 3) return;
      console.warn('Ares: ' + cur.title + ' ' + why + ' before it started; starting it');
      m.nudged = true;
      audio.play().catch((err) => console.warn('Ares: starting ' + cur.title + ': ' + err.message));
    }, 600);
  }
  onAudio('canplay', () => nudgeSoon('could play but hadn’t'));
  onAudio('pause', () => nudgeSoon('was paused, not by you,'));
  onAudio('waiting', () => {
    if (P.current && wantsPlayback()) setBuffering('Buffering…');
    checkStreamStall();
  });
  onAudio('seeked', () => { if (delayedSeek == null && audio.paused) setBuffering(''); });
  onAudio('playing', () => { setBuffering(''); if (P.current && startClock?.serial === loadSerial) startReported(); else startClock = null;
    if (P.current) console.info('Ares: playing ' + P.current.title); failStreak = 0; lastFailure = ''; if (P.current) delete P.current.failed; P.started = true; markPlaying(); });
  onAudio('play', () => { renderPlaying(); positionState(); listenAt = performance.now(); tick(); });
  onAudio('pause', () => { if (mixing) stopFade(); renderPlaying(); saveSoon(); countListen(); listenAt = 0; });
  onAudio('ratechange', positionState);
  onAudio('error', () => {
    stopFade();
    const cur = P.current, serial = loadSerial;
    if (!cur || !media.error || !media.getAttribute('src')) return;
    const at = playhead();
    if (cur.stream && media.getAttribute('src') === cur.stream) {
      if (cur.pending) waitForSaved(at);
      else resumeSaved(cur, at);
      return;
    }
    // A transient network failure may surface as an unsupported source
    // before the first frame. Retry at most twice, never after a skip.
    if (!pausedByPerson && retryCount < 2 && media.error.code !== MediaError.MEDIA_ERR_DECODE) {
      delayedSeek = at;
      setBuffering('Reconnecting…');
      clearTimeout(retryTimer);
      retryTimer = setTimeout(() => {
        if (serial === loadSerial && cur === P.current && !pausedByPerson) resumeSaved(cur, delayedSeek ?? at);
      }, ++retryCount * 800);
      return;
    }
    setBuffering('');
    delayedSeek = null;
    startClock = null;
    pausedByPerson = true;
    $('now-sub').textContent = 'Playback stopped. Press Play to retry.';
    renderPlaying(); nativeUpdate();
    toast('Couldn’t play ' + cur.title + '. Press Play to retry.', true);
  });
  let seeking = false, lastSave = 0, npOpenedAt = 0;
  // A progressive stream can be heard and skipped before it gets its
  // library ID. Preserve its place even if a newer play saves first.
  async function recordPlayback(entry) {
    const started = performance.now();
    const ref = refOf(entry.pending ? await entry.resolving : entry);
    if (!ref || !P.historyEnabled || isPrivate()) return;
    if (entry.pending) ref.delay_ms = Math.round(performance.now() - started);
    const result = await act('ares.history_add', ref);
    if (result.recorded && tabNow === 'library' && libTab === 'history') {
      await loadHistory();
      if (tabNow === 'library' && libTab === 'history') renderLibrary();
    }
  }
  function tick() {
    const d = songLength(), c = playhead();
    if (nativeNeedsPosition && c > 0 && P.started && !audio.paused && $('player').getAttribute('aria-busy') !== 'true') {
      nativeNeedsPosition = false;
      nativeUpdate();
    }
    for (const id of ['t-cur', 'np-cur']) $(id).textContent = fmt(c);
    for (const id of ['t-dur', 'np-dur']) $(id).textContent = fmt(d || (P.current && P.current.durationMs / 1000) || 0);
    const v = d ? String(Math.round(1000 * c / d)) : '0';
    if (!seeking) for (const id of ['seek', 'np-seek']) { $(id).value = v; paintRange($(id)); $(id).setAttribute('aria-valuetext', fmt(c) + ' of ' + fmt(d)); }
    $('mini-bar').style.width = d ? (100 * c / d) + '%' : '0';
    if (!P.logged && P.started && P.current && !audio.paused && !audio.seeking && delayedSeek == null && !pendingSeek && audio.currentTime > 0) {
      P.logged = true;
      if (P.historyEnabled && !isPrivate()) recordPlayback(P.current).catch(() => {});
    }
    countListen(); gaplessCheck(); sleepFade();
    if (!audio.paused && Date.now() - lastSave > 10000) saveSoon();
    syncLyrics(c);
  }
  onAudio('timeupdate', tick);
  function paintRange(input) {
    input.style.setProperty('--fill', 100 * Number(input.value) / Number(input.max) + '%');
  }
  for (const id of ['seek', 'np-seek']) {
    $(id).addEventListener('input', () => { paintRange($(id)); seeking = true; const d = songLength(); if (d) for (const t of ['t-cur', 'np-cur']) $(t).textContent = fmt(d * Number($(id).value) / 1000); });
    $(id).addEventListener('change', () => { if (id === 'np-seek' && Date.now() - npOpenedAt < 400) { seeking = false; tick(); return; } if (songLength()) seekTo(songLength() * Number($(id).value) / 1000); seeking = false; positionState(); saveSoon(); });
  }

  // The session resumes on this host after a reload, paused where it was.
  let saveTimer = null;
  function sessionBody() {
    const queued = P.queue.filter(e => !e.pending);
    return { current: refOf(P.current), queue: queued.map(refOf), queue_epoch: queueEpoch, radio: !!P.radio,
      automatic: queued.map(e => !!e.auto), played: P.played.slice(-100).map(refOf).filter(Boolean),
      position_ms: Math.round(playhead() * 1000), shuffle: P.shuffle, repeat: P.repeat, speed: P.speed };
  }
  let saving = Promise.resolve();
  function saveNow() {
    clearTimeout(saveTimer);
    if (P.restoring || switching) return;
    lastSave = Date.now();
    const epoch = queueEpoch;
    saving = saving.catch(() => {}).then(() => {
      if (!switching && epoch === queueEpoch) return act('ares.session_save', sessionBody());
    });
    saving.catch(() => {});
  }
  function saveSoon() {
    if (P.restoring) return;
    clearTimeout(saveTimer);
    saveTimer = setTimeout(saveNow, 500);
  }
  let switching = false;
  addEventListener('pagehide', () => {
    // Not when switching between My Anchor and This device: the player was handed over
    // already, and this address may now be the other Ares, which can't read these songs.
    if (!P.current || switching) return;
    try { fetch('/api/action/ares.session_save', { method: 'POST', keepalive: true, credentials: 'same-origin',
      headers: { 'X-Ares': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(sessionBody()) }); } catch (_) {}
  });
  // Switching mid-song between My Anchor and This device: the player goes with you, the same
  // song from the same place with the same Up next, playing if it was. The page about to
  // switch hands its Ares's player over (in terms both Ares understand); the new page gives
  // it to its own Ares, which keeps it only if it's newer than what that Ares already has.
  async function handoffForSwitch() {
    switching = true;
    setTimeout(() => { switching = false; }, 60 * 1000); // the switch failed and this page stayed
    try {
      if (P.current) { clearTimeout(saveTimer); await saving.catch(() => {}); await act('ares.session_save', sessionBody()); }
      const h = await act('ares.session_handoff');
      const keep = JSON.stringify({ at: Date.now(), playing: wantsPlayback() && !!P.current, h });
      if (window.AresNative?.keepHandoff) window.AresNative.keepHandoff(keep);
      else localStorage.setItem('ares-handoff', keep);
    } catch (_) {}
  }
  function takenHandoff() {
    let raw = null;
    try {
      if (window.AresNative?.takeHandoff) raw = window.AresNative.takeHandoff();
      else { raw = localStorage.getItem('ares-handoff'); localStorage.removeItem('ares-handoff'); }
      const v = raw ? JSON.parse(raw) : null;
      return v && Date.now() - v.at < 10 * 60 * 1000 ? v : null;
    } catch (_) { return null; }
  }
  async function restoreSession() {
    const before = loadSerial, epoch = queueEpoch;
    const hand = takenHandoff();
    let resume = false;
    if (hand) {
      try {
        const r = await act('ares.session_take', hand.h);
        resume = r.taken && hand.playing;
        console.info('ares handoff: ' + (r.taken ? 'taken' : 'kept own player, ' + (r.why || '')) + (hand.playing ? ', was playing' : ''));
      } catch (e) { console.info('ares handoff: failed, ' + (e && e.message || e)); }
    }
    const l = await act('ares.listening');
    P.historyEnabled = !!l.history_enabled;
    P.privateUntil = l.private_until ? Date.parse(l.private_until) : null;
    if (loadSerial !== before || queueEpoch !== epoch) return;
    const s = l.session || {};
    P.restoring = true;
    try {
      P.repeat = s.repeat || 'off'; P.speed = s.speed || 1; P.shuffle = !!s.shuffle;
      setSpeed(P.speed);
      queueEpoch = Number(s.queue_epoch) || 1;
      P.radio = !!s.radio;
      if (P.radio && s.current) P.from = 'Radio · ' + s.current.title;
      P.queue = (s.queue || []).flatMap((v, i) => {
        if (!v.available) return [];
        const e = entryFromView(v);
        if (s.automatic?.[i]) e.auto = P.radio ? 'radio' : 'autoplay';
        return [e];
      });
      P.unshuffled = P.shuffle ? P.queue.slice() : null;
      P.played = (s.played || []).filter(v => v.available).map(entryFromView);
      if (s.current && s.current.available) await load(entryFromView(s.current), false, (s.position_ms || 0) / 1000);
      else if (P.queue.length) $('player').hidden = false;
      renderControls(); renderQueues();
    } finally { P.restoring = false; }
    if (resume && P.current && audio.paused) resumePlayer();
  }

  // Rendering the player surfaces (bar, mini player and full player).
  function renderPlaying() {
    const playing = wantsPlayback();
    for (const id of ['pp', 'np-pp', 'np-panel-play']) {
      const b = $(id);
      b.querySelector('.pp-play').toggleAttribute('hidden', playing);
      b.querySelector('.pp-pause').toggleAttribute('hidden', !playing);
      b.setAttribute('aria-label', playing ? 'Pause' : 'Play');
    }
    document.body.classList.toggle('is-playing', playing);
    if ('mediaSession' in navigator) navigator.mediaSession.playbackState = playing ? 'playing' : 'paused';
  }
  function renderControls() {
    for (const id of ['p-shuffle', 'np-shuffle']) { $(id).setAttribute('aria-pressed', String(P.shuffle)); $(id).classList.toggle('on', P.shuffle); }
    for (const id of ['p-repeat', 'np-repeat']) {
      const b = $(id); b.dataset.mode = P.repeat; b.classList.toggle('on', P.repeat !== 'off');
      b.setAttribute('aria-label', 'Repeat: ' + { off: 'off', all: 'all', one: 'this track' }[P.repeat]);
    }
    const hasNext = P.queue.length > 0 || !!suggestedTrack() || (P.repeat === 'all' && (P.played.length > 0));
    for (const id of ['p-next', 'np-next', 'mini-next', 'np-panel-next']) $(id).disabled = !hasNext;
    $('queue-count').textContent = P.queue.length ? String(P.queue.length) : '';
    $('open-queue').setAttribute('aria-label', P.queue.length ? 'Up next, ' + P.queue.length + ' tracks' : 'Up next');
  }
  let coverToken = 0;
  function renderNow() {
    const e = P.current;
    if (!e) return;
    $('now-title').textContent = e.title;
    $('now-sub').classList.toggle('failure', !!e.failed && !!e.yt);
    $('now-sub').textContent = e.reason ? e.name + ' · ' + e.reason : e.name;
    $('np-title').textContent = e.title;
    $('np-song').textContent = [e.title, e.name].filter(Boolean).join(' · ');
    $('np-artist').textContent = e.name;
    $('np-from').textContent = P.from || 'Ares';
    for (const b of [$('p-like'), $('np-like')]) { b.dataset.like = tkey(e.artist, e.track); b.dataset.title = e.title; b.disabled = !likable(e); }
    refreshLikes();
    // A song still being fetched shows its YouTube cover until the saved copy has one.
    const url = songArt(e);
    for (const [id, cls] of [['p-cover', 'sm'], ['np-art', 'xl']]) {
      const holder = $(id);
      const shown = holder.querySelector('img');
      if (url && shown && shown.getAttribute('src') === url) continue; // the same cover: no new fade
      const box = artBox(url, cls);
      const img = box.querySelector('img'); if (img) img.loading = 'eager';
      holder.replaceChildren(...[...box.childNodes]);
    }
    const token = ++coverToken;
    if (url) coverColor(url).then(rgb => { if (token === coverToken) setCover(rgb); });
    else setCover(null);
    renderControls();
    document.title = e.title + ' · ' + e.name + ' — Ares';
  }
  // Colour from the cover: the average of the more saturated pixels, darkened for contrast.
  const coverCache = new Map();
  function coverColor(url) {
    if (coverCache.has(url)) return Promise.resolve(coverCache.get(url));
    return new Promise((resolve) => {
      const img = new Image();
      img.onload = () => {
        try {
          const c = document.createElement('canvas'); c.width = c.height = 24;
          const ctx = c.getContext('2d', { willReadFrequently: true });
          ctx.drawImage(img, 0, 0, 24, 24);
          const d = ctx.getImageData(0, 0, 24, 24).data;
          let r = 0, g = 0, b = 0, w = 0;
          for (let i = 0; i < d.length; i += 4) {
            const mx = Math.max(d[i], d[i + 1], d[i + 2]), mn = Math.min(d[i], d[i + 1], d[i + 2]);
            const weight = 1 + 4 * (mx - mn) / 255;
            r += d[i] * weight; g += d[i + 1] * weight; b += d[i + 2] * weight; w += weight;
          }
          const rgb = [r / w, g / w, b / w].map(v => Math.round(v));
          coverCache.set(url, rgb); resolve(rgb);
        } catch (_) { resolve(null); }
      };
      img.onerror = () => resolve(null);
      img.src = url;
    });
  }
  function setCover(rgb) {
    const root = document.documentElement.style;
    if (!rgb) { for (const c of ['r', 'g', 'b']) root.removeProperty('--cover-' + c); return; }
    // --cover and --cover-deep follow from these in app.css, and blend as they change.
    const [r, g, b] = rgb;
    root.setProperty('--cover-r', String(r)); root.setProperty('--cover-g', String(g)); root.setProperty('--cover-b', String(b));
  }

  // Device and keyboard media controls, where the browser or WebView supports them.
  function mediaMeta() {
    if (!('mediaSession' in navigator) || !P.current) return;
    const e = P.current, url = songArt(e);
    try {
      navigator.mediaSession.metadata = new MediaMetadata({ title: e.title, artist: e.name, album: P.from || 'Ares',
        artwork: url ? [{ src: new URL(url, location.href).href, sizes: '480x480' }] : [] });
    } catch (_) {}
  }
  function positionState() {
    if (!('mediaSession' in navigator) || !navigator.mediaSession.setPositionState) return;
    const d = audio.duration;
    if (!isFinite(d) || d <= 0) return;
    try { navigator.mediaSession.setPositionState({ duration: d, playbackRate: audio.playbackRate || 1, position: Math.min(audio.currentTime, d) }); } catch (_) {}
  }
  if ('mediaSession' in navigator) {
    for (const [action, handler] of Object.entries({
      play: resumePlayer, pause: pausePlayer, stop: pausePlayer,
      previoustrack: prev, nexttrack: () => next(),
      seekto: d => { seekTo(d.seekTime); positionState(); },
      seekbackward: d => { seekTo(audio.currentTime - (d.seekOffset || 10)); positionState(); },
      seekforward: d => { seekTo(Math.min(songLength(), audio.currentTime + (d.seekOffset || 10))); positionState(); },
    })) {
      try { navigator.mediaSession.setActionHandler(action, handler); } catch (_) { /* Some WebViews expose only a subset. */ }
    }
  }
  document.addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || !P.current) return;
    const t = e.target;
    if (t.closest && t.closest('input, textarea, select, [contenteditable], button, a, [role="menu"]')) return;
    const modal = document.querySelector('dialog[open]');
    if (modal && modal.id !== 'now-playing') return;
    if (e.key === ' ' || e.key === 'k') { e.preventDefault(); togglePlay(); }
    else if (e.key === 'ArrowRight' && e.shiftKey) { e.preventDefault(); next(); }
    else if (e.key === 'ArrowLeft' && e.shiftKey) { e.preventDefault(); prev(); }
    else if (e.key === 'ArrowRight') { e.preventDefault(); seekTo(Math.min(songLength(), audio.currentTime + 5)); }
    else if (e.key === 'ArrowLeft') { e.preventDefault(); seekTo(audio.currentTime - 5); }
  });

  // Swipe left or right to skip, tap to open, swipe down to close. Pointer events cover touch,
  // pen and mouse; buttons inside keep their own taps.
  function swipe(target, { onTap, onDown, move } = {}) {
    let x0 = 0, y0 = 0, id = null, dx = 0, dy = 0, t0 = 0;
    const mover = move || target;
    target.addEventListener('pointerdown', (e) => {
      tapPending = false;
      if (e.button || !e.isPrimary || backEdge(e) || e.target.closest('button:not(.p-art), input')) return;
      id = e.pointerId; x0 = e.clientX; y0 = e.clientY; dx = dy = 0; t0 = Date.now();
      mover.style.transition = 'none';
    });
    target.addEventListener('pointermove', (e) => {
      if (e.pointerId !== id) return;
      dx = e.clientX - x0; dy = e.clientY - y0;
      if (Math.abs(dx) > 8 && Math.abs(dx) > Math.abs(dy)) {
        try { target.setPointerCapture(id); } catch (_) {}
        mover.style.transform = 'translateX(' + dx + 'px)'; mover.style.opacity = String(1 - Math.min(0.6, Math.abs(dx) / 300));
      } else if (onDown && dy > 8 && dy > Math.abs(dx)) {
        try { target.setPointerCapture(id); } catch (_) {}
        mover.style.transform = 'translateY(' + dy + 'px)';
      }
    });
    const end = (e) => {
      if (e.pointerId !== id) return;
      id = null;
      if (e.type === 'pointercancel') {
        mover.style.transition = mover.style.transform = mover.style.opacity = '';
        return;
      }
      if (Math.abs(dx) > 56 && Math.abs(dx) > Math.abs(dy) && P.repeat !== 'one') {
        // The cover carries on the way the finger threw it, and the next one comes in
        // from the other side.
        const dir = dx < 0 ? -1 : 1;
        slide(mover, dir, () => { if (dir < 0) { if (!next()) toast('Nothing up next'); } else prev(); });
        return;
      }
      mover.style.transition = ''; mover.style.transform = ''; mover.style.opacity = '';
      if (onDown && dy > 80 && dy > Math.abs(dx)) onDown();
      // A tap acts on the click that follows, not on pointerup: anything opened at pointerup
      // sits under the finger when that click lands (the full player's seek bar did).
      else if (onTap && Math.abs(dx) < 8 && Math.abs(dy) < 8 && Date.now() - t0 < 500 && e.type === 'pointerup') tapPending = true;
    };
    let tapPending = false;
    target.addEventListener('click', (e) => { if (tapPending) { tapPending = false; onTap(e); } });
    target.addEventListener('pointerup', end);
    target.addEventListener('pointercancel', end);
  }
  const mobile = () => matchMedia('(max-width: 760px)').matches;
  const stillMotion = () => matchMedia('(prefers-reduced-motion: reduce)').matches;
  // Springy settle: a touch of overshoot, like a sheet coming to rest.
  const SPRING = 'cubic-bezier(.2,.9,.25,1.06)';
  function slide(el, dir, then) {
    if (stillMotion()) { el.style.transition = el.style.transform = el.style.opacity = ''; then(); return; }
    el.style.transition = 'transform .16s ease-in, opacity .16s ease-in';
    el.style.transform = 'translateX(' + (dir * 110) + '%)'; el.style.opacity = '0';
    setTimeout(() => {
      then();
      el.style.transition = 'none';
      el.style.transform = 'translateX(' + (-dir * 40) + 'px)'; el.style.opacity = '0';
      void el.offsetWidth;
      el.style.transition = 'transform .34s ' + SPRING + ', opacity .24s ease-out';
      el.style.transform = ''; el.style.opacity = '';
    }, 160);
  }
  swipe($('p-left'), { onTap: (e) => { if (mobile() && !e.target.closest('.like, #now-sub')) openPlayer(); }, move: $('p-left') });
  swipe($('np-stage'), {});

  // The full player as a sheet: it follows a finger down and closes, or springs back; on a
  // phone the mini player follows a finger up into it. Taps on controls, the seek bar and
  // scrolling lists inside keep working as they were.
  const npSheet = $('now-playing');
  function sheetAt(y, ms) {
    npSheet.style.transition = ms ? 'transform ' + ms + 'ms ' + SPRING : 'none';
    npSheet.style.transform = y ? 'translateY(' + y + 'px)' : '';
    npSheet.classList.toggle('moving', !!y || !!ms);
  }
  let playerCloseTimer = 0;
  function resetPlayerMotion() {
    clearTimeout(playerCloseTimer);
    playerCloseTimer = 0;
    npSheet.classList.remove('drag', 'moving');
    npSheet.style.transform = npSheet.style.transition = '';
  }
  function closePlayer() {
    if (!npSheet.open || playerCloseTimer) return;
    if (stillMotion()) { npSheet.close(); return; }
    npSheet.classList.add('drag');
    sheetAt(innerHeight, 260);
    playerCloseTimer = setTimeout(() => npSheet.close(), 260);
  }
  // drag: follows one pointer on el; onMove(dy) while dragging vertically, onEnd(dy, v) when
  // lifted (v in px/ms, + is down). Horizontal drags are left to swipe().
  function verticalDrag(el, { ok, onStart, onMove, onEnd }) {
    let id = null, y0 = 0, x0 = 0, dy = 0, going = false, lastY = 0, lastT = 0, v = 0;
    el.addEventListener('pointerdown', (e) => {
      if (e.button || !e.isPrimary || backEdge(e) || !ok(e)) return;
      id = e.pointerId; y0 = lastY = e.clientY; x0 = e.clientX; lastT = e.timeStamp; dy = 0; v = 0; going = false;
    });
    el.addEventListener('pointermove', (e) => {
      if (e.pointerId !== id) return;
      const ddy = e.clientY - y0, ddx = e.clientX - x0;
      if (!going) {
        if (Math.abs(ddy) < 10 || Math.abs(ddy) < Math.abs(ddx)) return;
        if (onStart && onStart(ddy) === false) { id = null; return; }
        going = true;
        try { el.setPointerCapture(id); } catch (_) {}
      }
      const dt = Math.max(1, e.timeStamp - lastT);
      v = 0.8 * ((e.clientY - lastY) / dt) + 0.2 * v; lastY = e.clientY; lastT = e.timeStamp;
      dy = ddy; onMove(dy);
    });
    const up = (e) => {
      if (e.pointerId !== id) return;
      id = null;
      if (going) { going = false; if (e.type === 'pointercancel') onEnd(0, 0); else onEnd(dy, v); }
      setTimeout(() => { dy = 0; }, 80); // only the click this drag ends in is swallowed
    };
    el.addEventListener('pointerup', up);
    el.addEventListener('pointercancel', up);
    // A drag must not also count as a tap on whatever it started over.
    el.addEventListener('click', (e) => { if (Math.abs(dy) > 10 && e.isTrusted) { e.stopPropagation(); e.preventDefault(); dy = 0; } }, true);
  }
  verticalDrag(npSheet, {
    ok: (e) => (e.pointerType === 'mouse' || e.target.closest('.np-head')) && !e.target.closest('input, .np-sheet, button'),
    onStart: (ddy) => ddy > 0,
    onMove: (dy) => sheetAt(Math.max(0, dy), 0),
    onEnd: (dy, v) => { if (dy > innerHeight * 0.22 || v > 0.6) closePlayer(); else { sheetAt(0, 320); setTimeout(() => npSheet.classList.remove('moving'), 320); } },
  });
  verticalDrag($('player'), {
    ok: (e) => mobile() && !!P.current && !e.target.closest('input, #pp, #mini-next, .like, #now-sub'),
    onStart: (ddy) => {
      if (ddy > 0) return false;
      openPlayer();
      npSheet.classList.add('drag'); sheetAt(innerHeight, 0);
    },
    onMove: (dy) => sheetAt(Math.max(0, innerHeight + dy), 0),
    onEnd: (dy, v) => {
      // .drag stays until the player closes: taking it off would replay the opening animation.
      if (-dy > innerHeight * 0.18 || v < -0.5) { sheetAt(0, 340); setTimeout(() => npSheet.classList.remove('moving'), 340); }
      else closePlayer();
    },
  });
  $('p-cover').addEventListener('click', () => { if (!np.open) openPlayer(); });

  // Full player.
  const np = $('now-playing');
  let npPanel = '';
  function openPlayer(panel) {
    if (!P.current) return;
    // The dialog can reopen before the previous close event runs. Never
    // inherit its offscreen transform or a pending dismissal.
    if (!np.open || playerCloseTimer) resetPlayerMotion();
    if (!np.open) { npOpenedAt = Date.now(); np.showModal(); }
    showNpPanel(panel || '');
  }
  // Native scrolling works for fingers, wheels and keyboards alike. The
  // second page defaults to lyrics on every descent from the cover. Only
  // mount its list when visible, so a closed panel never animates lyrics.
  const npScroll = $('np-scroll'), npBox = $('np-panel');
  const panelButtons = np.querySelectorAll('.np-sheet-tabs button');
  function mountPanel(name) {
    if (npPanel === name) return;
    npPanel = name;
    np.querySelector('.np-sheet').inert = !name;
    for (const id of ['queue', 'lyrics']) $('np-' + id).setAttribute('aria-pressed', String(name === id));
    for (const b of panelButtons) b.setAttribute('aria-pressed', String(b.dataset.panel === (name || 'lyrics')));
    npBox.replaceChildren();
    npBox.scrollTop = 0;
    if (!name) return;
    npBox.setAttribute('aria-label', name === 'queue' ? 'Up next' : 'Lyrics');
    if (name === 'queue') { npBox.append(queuePanel()); renderQueues(); }
    else { npBox.append(lyricsPanel()); refreshLyrics(); }
  }
  function showNpPanel(name) {
    const from = npPanel;
    mountPanel(name);
    npScroll.scrollTo({ top: name ? npScroll.clientHeight : 0, behavior: 'instant' });
    if (name) np.querySelector('[data-panel="' + name + '"]').focus({ preventScroll: true });
    else {
      if (from) $('np-' + from).focus({ preventScroll: true });
      refreshLyrics();
    }
  }
  npScroll.addEventListener('scroll', () => {
    if (!np.open) return;
    if (npScroll.scrollTop < 1) mountPanel('');
    else if (!npPanel) mountPanel('lyrics');
  }, { passive: true });
  // A downward pull from the very top minimizes the player. Leave
  // vertical scrolling within the lyrics and queue to the browser.
  let pull = null;
  npScroll.addEventListener('touchstart', e => {
    pull = !npScroll.scrollTop && e.touches.length === 1 && !backEdge(e.touches[0]) && !e.target.closest('button,input,.np-sheet') ? e.touches[0] : null;
  }, { passive: true });
  npScroll.addEventListener('touchend', e => {
    const end = e.changedTouches[0], start = pull;
    pull = null;
    if (!start || end.identifier !== start.identifier) return;
    const dy = end.clientY - start.clientY, dx = Math.abs(end.clientX - start.clientX);
    if (Math.abs(dy) < Math.max(72, dx * 1.5)) return;
    if (dy > 0) {
      if (!npScroll.scrollTop) closePlayer();
      return;
    }
    // A slow pull across the cover can release short of halfway. Native
    // snap then rolls it back even though the gesture was clearly vertical.
    // Finish that scroll after the browser has processed the release.
    requestAnimationFrame(() => {
      if (np.open && npPanel !== 'queue' && npScroll.scrollTop < npScroll.clientHeight / 2) {
        npScroll.scrollTo({ top: npScroll.clientHeight, behavior: stillMotion() ? 'instant' : 'smooth' });
      }
    });
  }, { passive: true });
  npScroll.addEventListener('touchcancel', () => { pull = null; }, { passive: true });
  np.addEventListener('keydown', e => {
    if (e.defaultPrevented || e.target.closest('input,textarea,select,[role=menu]')) return;
    if (e.key === 'PageDown' && !npPanel) { e.preventDefault(); showNpPanel('lyrics'); }
    else if (e.key === 'PageUp' && npPanel && !npBox.scrollTop) { e.preventDefault(); showNpPanel(''); }
  });
  np.addEventListener('cancel', e => {
    if (!menu.hidden) { e.preventDefault(); closeMenu(); }
    else if (npPanel) { e.preventDefault(); showNpPanel(''); }
  });
  np.addEventListener('close', () => {
    if (np.open) return;
    mountPanel('');
    resetPlayerMotion();
  });
  $('np-close').addEventListener('click', closePlayer);
  $('np-return').addEventListener('click', () => showNpPanel(''));
  for (const b of panelButtons) b.addEventListener('click', () => showNpPanel(b.dataset.panel));
  for (const id of ['queue', 'lyrics']) $('np-' + id).addEventListener('click', () => showNpPanel(id));
  $('np-radio').addEventListener('click', guard(async () => { if (P.current) await startRadio(P.current); }));
  $('np-sleep').addEventListener('click', () => openMenu($('np-sleep'), 'Sleep timer', [
    { label: 'Off', fn: () => setSleep(0), disabled: !P.sleep },
    ...[5, 15, 30, 45, 60].map(m => ({ label: m + ' minutes', fn: () => setSleep(m) })),
    { label: 'End of this track', fn: () => setSleep('track') },
  ]));
  $('np-speed').addEventListener('click', () => openMenu($('np-speed'), 'Playback speed', [0.5, 0.75, 1, 1.25, 1.5, 2].map(v =>
    ({ label: (v === 1 ? 'Normal (1×)' : v + '×') + (P.speed === v ? '  ✓' : ''), fn: () => setSpeed(v) }))));
  $('np-more').addEventListener('click', () => { if (P.current) openMenu($('np-more'), P.current.title, trackMenuItems(P.current)); });
  $('np-artist').addEventListener('click', guard(async () => { if (P.current) await goArtist(P.current); }));
  $('now-sub').addEventListener('click', guard(async (e) => {
    e.stopPropagation();
    if (P.current && P.current.failed && P.current.yt) return showSongReport(P.current.yt);
    if (P.current) await goArtist(P.current);
  }));
  // Download details: what yt-dlp tried for a song and how each try ended, to screenshot
  // or copy when a song won't play. The host leaves out links and tokens.
  async function showSongReport(id) {
    const r = await act('ares.song_report', { id: id || '' });
    $('dl-report-text').textContent = r.text;
    $('dl-report').showModal();
  }
  $('dl-report-copy').addEventListener('click', async () => {
    try { await navigator.clipboard.writeText($('dl-report-text').textContent); toast('Copied'); }
    catch (_) { toast('Select the text and copy it', true); }
  });
  $('s-dl-report').addEventListener('click', guard(() => showSongReport('')));
  for (const id of ['pp', 'np-pp', 'np-panel-play']) $(id).addEventListener('click', togglePlay);
  for (const id of ['p-next', 'np-next', 'mini-next', 'np-panel-next']) $(id).addEventListener('click', (e) => { e.stopPropagation(); next(); });
  for (const id of ['p-prev', 'np-prev']) $(id).addEventListener('click', prev);
  for (const id of ['p-shuffle', 'np-shuffle']) $(id).addEventListener('click', () => setShuffle(!P.shuffle));
  for (const id of ['p-repeat', 'np-repeat']) $(id).addEventListener('click', cycleRepeat);
  for (const id of ['p-like', 'np-like']) $(id).addEventListener('click', guard(async (e) => { e.stopPropagation(); await toggleLike(P.current); }));
  $('p-expand').addEventListener('click', () => openPlayer());

  // Desktop side panel; on phones the same panels open inside the full player.
  const side = $('side');
  let sideTab = 'queue';
  function openSide(tab) {
    if (mobile() || innerWidth < 1000) { openPlayer(tab); return; }
    if (!side.hidden && sideTab === tab) { side.hidden = true; document.body.classList.remove('side-open'); return; }
    sideTab = tab;
    side.hidden = false; document.body.classList.add('side-open');
    for (const b of $('side-tabs').children) b.setAttribute('aria-pressed', String(b.dataset.side === tab));
    $('side-body').replaceChildren(tab === 'queue' ? queuePanel() : lyricsPanel());
    renderQueues(); refreshLyrics();
  }
  $('side-tabs').addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) { sideTab = ''; openSide(b.dataset.side); } });
  $('side-close').addEventListener('click', () => { side.hidden = true; document.body.classList.remove('side-open'); });
  $('open-queue').addEventListener('click', () => openSide('queue'));
  $('p-lyrics').addEventListener('click', () => openSide('lyrics'));

  // Up next. Every mounted panel renders the same queue.
  function queuePanel() {
    const root = $('queue-tpl').content.firstElementChild.cloneNode(true);
    root.querySelector('.q-auto').checked = P.auto;
    root.querySelector('.q-auto').addEventListener('change', (e) => { P.auto = e.target.checked; gaplessCheck(); syncQueueOpts(); });
    root.querySelector('.q-suggest').checked = P.suggest;
    root.querySelector('.q-suggest').addEventListener('change', guard(async (e) => {
      if (!e.target.checked) { P.suggest = false; P.recent.length = 0; P.candidates = []; syncQueueOpts(); renderQueues(); return; }
      const epoch = queueEpoch;
      await loadLibraryData();
      if (epoch !== queueEpoch || !e.target.checked) return;
      P.candidates = savedTracks; P.suggest = true;
      if (P.current) P.recent.push(tkey(P.current.artist, P.current.track));
      syncQueueOpts(); renderQueues();
    }));
    root.querySelector('.q-clear').addEventListener('click', () => { replaceQueue(); P.radio = false; startingMix = false; renderQueues(); saveNow(); });
    root.querySelector('.q-save').addEventListener('submit', guard(async (e) => {
      e.preventDefault();
      const status = root.querySelector('.q-save-status');
      try {
        await act('ares.playlist_save', { name: root.querySelector('.q-name').value, tracks: P.queue.map(({ artist, track }) => ({ artist, track })) });
        root.querySelector('.q-name').value = '';
        status.textContent = 'Saved privately on this host.';
        await loadPlaylists();
      } catch (err) { status.textContent = err.message; }
    }));
    return root;
  }
  function syncQueueOpts() {
    for (const c of document.querySelectorAll('.q-auto')) c.checked = P.auto;
    for (const c of document.querySelectorAll('.q-suggest')) c.checked = P.suggest;
  }

  // Drag a queue row by its grip (mouse or touch); the buttons stay for keyboard and screen readers.
  function dragRow(ev, row, box, from, root) {
    if (ev.button > 0 || !ev.isPrimary || backEdge(ev)) return;
    ev.preventDefault();
    const rows = [...box.querySelectorAll('.qrow')];
    const h = row.getBoundingClientRect().height || 56;
    const y0 = ev.clientY;
    let to = from;
    try { ev.target.setPointerCapture(ev.pointerId); } catch (_) {}
    row.classList.add('dragging');
    for (const r of rows) if (r !== row) r.classList.add('drop-gap');
    const move = (e) => {
      if (e.pointerId !== ev.pointerId) return;
      const dy = e.clientY - y0;
      row.style.transform = 'translateY(' + dy + 'px)';
      to = Math.max(0, Math.min(rows.length - 1, from + Math.round(dy / h)));
      rows.forEach((r, j) => {
        if (r === row) return;
        const shift = from < to && j > from && j <= to ? -h : from > to && j < from && j >= to ? h : 0;
        r.style.transform = shift ? 'translateY(' + shift + 'px)' : '';
      });
    };
    const up = (e) => {
      if (e.pointerId !== ev.pointerId) return;
      document.removeEventListener('pointermove', move);
      document.removeEventListener('pointerup', up);
      document.removeEventListener('pointercancel', up);
      for (const r of rows) { r.style.transform = ''; r.classList.remove('drop-gap', 'dragging'); }
      if (e.type === 'pointercancel' || to === from || !row.isConnected) return;
      const [m] = P.queue.splice(from, 1);
      P.queue.splice(to, 0, m);
      renderQueues(); saveSoon();
      const change = root.querySelector('.q-change');
      if (change) change.textContent = m.title + ' moved to position ' + (to + 1) + '.';
    };
    document.addEventListener('pointermove', move);
    document.addEventListener('pointerup', up);
    document.addEventListener('pointercancel', up);
  }
  function renderQueues() {
    gaplessCheck();
    nativeUpdate();
    if (!P.restoring) prefetchSoon();
    renderControls();
    for (const root of document.querySelectorAll('.queue-panel')) renderQueue(root);
  }
  function renderQueue(root) {
    const now = root.querySelector('.q-now'); now.replaceChildren();
    if (P.current) {
      now.append(el('h3', null, 'Now playing'));
      const r = trackRow(P.current, { like: true, noSwipe: true, onPlay: () => togglePlay() });
      r.classList.add('playing'); now.append(r);
      if (P.from) now.append(el('p', 'hint', 'Playing from ' + P.from));
    }
    const box = root.querySelector('.q-list');
    box.replaceChildren();
    const suggestion = P.queue.length ? null : suggestedTrack();
    root.querySelector('.q-suggestion').textContent = suggestion ? 'Next from your Library: ' + suggestion.title + ' · ' + suggestion.name + ' — ' + suggestion.reason : '';
    root.querySelector('.q-clear').disabled = !P.queue.length;
    root.querySelector('.q-save-btn').disabled = !P.queue.length;
    root.querySelector('.q-head h3').textContent = 'Up next' + (P.queue.length ? ' · ' + P.queue.length : '') + (P.shuffle ? ' · shuffled' : '');
    if (!P.queue.length) box.append(el('li', 'empty-note', P.repeat === 'all' && P.played.length ? 'Repeat all starts the played tracks again.' : autoplayNote || 'Nothing queued. Use Play next or Add to queue on any track.'));
    P.queue.forEach((t, i) => {
      const row = el('li', 'qrow' + (t.auto ? ' auto' : '')); row.dataset.index = String(i);
      const txt = el('button', 'txt linkish'); txt.type = 'button';
      txt.setAttribute('aria-label', 'Play now: ' + t.title + ' by ' + t.name);
      txt.append(el('span', 't1', t.title), el('span', 't2', t.name + (t.reason ? ' · ' + t.reason : '')));
      txt.addEventListener('click', () => row.querySelector('[data-act="Play now"]').click());
      const grip = el('span', 'grip'); grip.setAttribute('aria-hidden', 'true'); grip.title = 'Drag to reorder';
      grip.addEventListener('pointerdown', (ev) => dragRow(ev, row, box, i, root));
      row.append(grip, artBox(songArt(t), 'xs'), txt);
      const change = root.querySelector('.q-change');
      const control = (icon, label, fn, disabled) => {
        const b = iconButton(icon, label + ': ' + t.title, fn); b.dataset.act = label; b.disabled = !!disabled; row.append(b); return b;
      };
      const move = (delta) => {
        [P.queue[i + delta], P.queue[i]] = [P.queue[i], P.queue[i + delta]];
        renderQueues(); saveSoon();
        const dest = box.children[i + delta];
        const same = dest && dest.querySelector('[data-act="' + (delta < 0 ? 'Earlier' : 'Later') + '"]');
        (same && !same.disabled ? same : dest.querySelector('[data-act="' + (delta < 0 ? 'Later' : 'Earlier') + '"]')).focus();
        change.textContent = t.title + ' moved to position ' + (i + delta + 1) + '.';
      };
      control('i-expand', 'Earlier', () => move(-1), i === 0);
      control('i-down', 'Later', () => move(1), i === P.queue.length - 1);
      control('i-play', 'Play now', () => {
        P.queue.splice(i, 1);
        if (P.unshuffled) P.unshuffled = P.unshuffled.filter(x => x !== t);
        playNow(t);
        const neighbor = box.children[Math.min(i, P.queue.length - 1)];
        const target = neighbor && neighbor.querySelector('[data-act="Play now"]');
        (target || root.querySelector('.q-clear')).focus();
        change.textContent = t.title + ' selected.';
      });
      control('i-x', 'Remove', () => {
        P.queue.splice(i, 1);
        if (P.unshuffled) P.unshuffled = P.unshuffled.filter(x => x !== t);
        renderQueues(); saveSoon();
        const neighbor = box.children[Math.min(i, P.queue.length - 1)];
        const target = neighbor && neighbor.querySelector('[data-act="Remove"]');
        (target || root.querySelector('.q-clear')).focus();
        change.textContent = t.title + ' removed from Up next.';
      });
      // Swipe right: play it next; left: take it out of Up next.
      swipeRow(row, {
        right: i > 0 ? { label: 'Play next', fn: () => { P.queue.splice(i, 1); P.queue.unshift(t); renderQueues(); saveSoon(); change.textContent = t.title + ' plays next.'; } } : null,
        left: { label: 'Remove', fn: () => { P.queue.splice(i, 1); if (P.unshuffled) P.unshuffled = P.unshuffled.filter(x => x !== t); renderQueues(); saveSoon(); change.textContent = t.title + ' removed from Up next.'; } },
      });
      box.append(row);
    });
  }

  let startingMix = false, mixSeed;
  async function startRadio(seed) {
    if (!seed || seed.available === false) return;
    const current = sameSong(P.current, seed);
    const target = current ? P.current : seed;
    beginMix(target);
    const request = ++mixRequest;
    startingMix = true; mixSeed = target;
    const stale = () => request !== mixRequest || !sameSong(P.current, target);
    autoplayNote = 'Finding songs for this station…';
    if (!current) playNow(target, P.from);
    else { renderNow(); renderQueues(); mediaMeta(); }
    openPlayer('queue');
    saveNow();
    let add = [], why = '';
    try {
      const seen = new Set([target, ...P.played.slice(-80)].flatMap(x => [x.yt || videoOf(x), songKey(x.title, x.name)]).filter(Boolean));
      const list = await radioSongs({ video: target.yt || videoOf(target) || '', title: target.title || '', artist: target.name || '' });
      if (stale()) return;
      add = (list || []).filter(y => !seen.has(y.id) && !seen.has(songKey(y.title, y.artist))).map(y => radioEntry(y, true));
    } catch (err) { why = err.message || 'no answer'; }
    if (stale()) return;
    if (!add.length) {
      // Catalog radio remains available when the song has no online mix.
      try {
        const r = await act('ares.radio', { artist: target.artist, track: target.track, limit: 40 });
        add = (r.tracks || []).filter(v => v.available !== false).map(v => Object.assign(entryFromView(v), { auto: 'radio' }));
      } catch (_) { /* no mix */ }
    }
    if (stale()) return;
    startingMix = false;
    autoplayNote = '';
    autoplayFor = tkey(P.current.artist, P.current.track);
    add = add.filter(e => !sameSong(e, target) && !P.queue.some(x => sameSong(x, e))).slice(0, Math.min(25, 100 - P.queue.length));
    if (!add.length) {
      autoplayNote = 'Couldn’t find a radio mix for “' + target.title + '”' + (why ? ': ' + why : '. Try again in a moment.');
      renderQueues(); toast(autoplayNote, true); return;
    }
    P.queue.push(...add); if (P.unshuffled) P.unshuffled.push(...add);
    renderQueues(); saveNow(); prefetchNext();
    toast('Radio: ' + add.length + ' songs like “' + target.title + '”');
  }

  // Lyrics, when the artist embedded them in the signed file.
  const lyricsCache = new Map();
  let lyricLines = [], lyricIndex = -1, lyricFor = '';
  // The line being sung, above the full player's seek bar; it fades from one line to the next.
  function setLyricLine(text) {
    const line = $('np-line');
    if (line.textContent === text) return;
    line.classList.remove('in'); void line.offsetWidth;
    line.textContent = text;
    // Two rows fit; a line that needs more gets the smaller size.
    line.classList.remove('small');
    if (text && line.scrollHeight > parseFloat(getComputedStyle(line).lineHeight) * 2 + 2) line.classList.add('small');
    if (text) line.classList.add('in');
  }
  function lyricsPanel() { const p = el('div', 'lyrics-panel'); p.setAttribute('aria-live', 'polite'); return p; }
  // Lyrics that move with the song, karaoke style. Word-timed lyrics (from LRCLIB's word-synced
  // entries) light up word by word as each is sung; line-timed lyrics sweep across the line from
  // its start toward the next line, which is close but not exact, and the lyrics view says which
  // kind it is. The line being sung is big and bright and glows in the cover's colour; the others
  // dim and blur the further they are, without blur while the person scrolls by hand. Three dots
  // fill a break of 3 seconds or more. It moves every frame (requestAnimationFrame), only while
  // lyrics are on screen and the song plays; reduced motion keeps the words but drops the motion.
  const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)');
  let lyricRAF = 0, lyricManualUntil = 0, lyricRows = [], lyricGaps = [];
  // The timing fix for the song's lyrics (positive: earlier). A saved song keeps it in its own
  // lyrics file on the device that holds it, so it lasts and follows the song to the person's
  // other devices; other songs keep it in this browser. 0.1.56 kept it in the browser only, in
  // half seconds: such a fix moves into the song's file the first time its lyrics open.
  let lyricShift = 0, lyricShiftSaved = false, lyricShiftTimer = 0;
  const offsetKey = () => 'ares.lyricOffset.' + lyricFor;
  const lyricOffset = () => lyricShift;
  async function refreshLyrics() {
    const panels = document.querySelectorAll('.lyrics-panel');
    // The full player shows the current line above the seek bar, so it loads lyrics too.
    if ((!panels.length && !$('now-playing').open) || !P.current) return;
    const e = P.current, k = tkey(e.artist, e.track);
    if (lyricFor !== k) { lyricFor = k; lyricLines = []; lyricIndex = -1; setLyricLine(''); }
    for (const p of panels) p.replaceChildren(el('p', 'hint', 'Looking for lyrics…'));
    let res = lyricsCache.get(k);
    if (!res?.synced?.length) {
      try { res = await act('ares.lyrics', refOf(e)); } catch (err) { res = { available: false, reason: err.message }; }
      // Untimed lyrics are asked for again next time: timed ones may have arrived since.
      const cached = lyricsCache.get(k);
      if (cached && (!res.available || cached.synced?.length)) res = cached;
      else if (res.available) lyricsCache.set(k, res);
    }
    if (!P.current || tkey(P.current.artist, P.current.track) !== k) return;
    lyricLines = res.synced || []; lyricIndex = -1;
    lyricShiftSaved = !!res.offset_saved;
    const local = Number(localStorage.getItem(offsetKey()) || 0) || 0;
    lyricShift = lyricShiftSaved ? (res.offset_ms || 0) : (res.offset_ms || 0) + local;
    if (lyricShiftSaved && local && !res.offset_ms) {
      lyricShift = local; localStorage.removeItem(offsetKey());
      act('ares.lyrics_offset', { track: e.track, ms: local }).then((r) => { res.offset_ms = r.offset_ms; }).catch(() => {});
    }
    for (const p of document.querySelectorAll('.lyrics-panel')) {
      p.replaceChildren(); p.classList.toggle('karaoke', !!lyricLines.length);
      if (!res.available) {
        const empty = el('div', 'empty'); empty.append(svg('i-lyrics', 36), el('h3', null, 'No lyrics'), el('p', null, res.reason));
        p.append(empty); continue;
      }
      if (lyricLines.length) { p.append(offsetControls(res)); buildKaraoke(p); }
      else p.append(el('div', 'lyrics-plain', res.text));
      const foot = el('div', 'lyric-foot');
      foot.append(el('p', 'hint lyric-src', res.source));
      p.append(foot);
      if (!p.dataset.manual) {
        p.dataset.manual = '1';
        const hand = () => { lyricManualUntil = performance.now() + 3000; for (const q of document.querySelectorAll('.lyrics-panel')) q.classList.add('manual'); };
        for (const ev of ['wheel', 'touchmove']) p.addEventListener(ev, hand, { passive: true });
      }
    }
    lyricRows = [...document.querySelectorAll('.lyrics-panel .lyric[data-i]')];
    lyricGaps = [...document.querySelectorAll('.lyrics-panel .lyric-gap')];
    syncLyrics(audio.currentTime, true);
    lyricLoop();
  }
  // buildKaraoke lays out the timed lines in a panel: each word (or the whole line) as a span that
  // knows when it starts and ends, and dots where the song has a long break.
  function buildKaraoke(p) {
    const L = lyricLines;
    const end = (i) => L[i].end_ms || (L[i].words && L[i].words.length ? L[i].words[L[i].words.length - 1].ms + 600 : 0);
    const gap = (from, to) => {
      const g = el('div', 'lyric-gap'); g.dataset.s = from; g.dataset.e = to; g.setAttribute('aria-hidden', 'true');
      for (let d = 0; d < 3; d++) g.append(el('span', 'dot'));
      p.append(g);
    };
    if (L.length && L[0].ms >= 3000) gap(0, L[0].ms);
    L.forEach((l, i) => {
      const next = i + 1 < L.length ? L[i + 1].ms : l.ms + 6000;
      if (!l.text) { // an empty timed line is a break
        if (next - l.ms >= 3000) gap(l.ms, next);
        const b = el('span', 'lyric blank'); b.dataset.i = String(i); p.append(b);
        return;
      }
      const b = el('button', 'lyric'); b.type = 'button'; b.dataset.i = String(i);
      if (l.words && l.words.length) {
        b.classList.add('by-word');
        l.words.forEach((w, j) => {
          const s = el('span', 'w', w.text); s.dataset.s = w.ms;
          s.dataset.e = j + 1 < l.words.length ? l.words[j + 1].ms : (end(i) || Math.min(next, w.ms + 900));
          if (s.dataset.e - w.ms >= 1000) s.classList.add('long');
          b.append(s);
        });
      } else {
        // Line times only: one sweep from the line's start, ending before the next line or when a
        // line of this length is usually sung (about 70 ms a letter), whichever is first.
        const s = el('span', 'w', l.text); s.dataset.s = l.ms;
        s.dataset.e = Math.min(next - 150, l.ms + Math.max(1200, l.text.length * 70));
        b.append(s);
      }
      b.addEventListener('click', () => { seekTo(Math.max(0, (l.ms - lyricOffset()) / 1000)); lyricManualUntil = 0; });
      p.append(b);
      const e = end(i);
      if (e && next - e >= 3000) gap(e, next);
    });
  }
  // offsetControls is the small timing row that stays at the top of the lyrics (APV, Dec 25:
  // "move the lyrics up 0.3 seconds, back 0.3 seconds"): Later, the fix (a tap resets it), Earlier.
  function offsetControls(res) {
    const box = el('div', 'lyric-offset'); box.setAttribute('role', 'group'); box.setAttribute('aria-label', 'Lyrics timing');
    const mid = button('', 'ghost small lyric-shift', () => setShift(0));
    const later = button('Later', 'ghost small', () => setShift(lyricShift - 300));
    later.prepend(svg('i-prev', 14)); later.setAttribute('aria-label', 'Lyrics 0.3 seconds later');
    const earlier = button('Earlier', 'ghost small', () => setShift(lyricShift + 300));
    earlier.append(svg('i-next', 14)); earlier.setAttribute('aria-label', 'Lyrics 0.3 seconds earlier');
    box.append(later, mid, earlier);
    function setShift(ms) {
      lyricShift = Math.max(-10000, Math.min(10000, Math.round(ms / 10) * 10));
      showShift(); lyricIndex = -1; syncLyrics(audio.currentTime, true);
      clearTimeout(lyricShiftTimer);
      const e = P.current;
      lyricShiftTimer = setTimeout(() => {
        if (lyricShiftSaved && e) {
          act('ares.lyrics_offset', { track: e.track, ms: lyricShift }).then((r) => { res.offset_ms = r.offset_ms; }).catch((err) => toast(err.message, true));
        } else {
          const own = lyricShift - (res.offset_ms || 0);
          if (own) localStorage.setItem(offsetKey(), String(own)); else localStorage.removeItem(offsetKey());
        }
      }, 500);
    }
    showShift(mid);
    return box;
  }
  function showShift(extra) {
    const o = lyricShift, txt = o ? (Math.abs(o) / 1000).toFixed(o % 100 ? 2 : 1) + ' s ' + (o > 0 ? 'earlier' : 'later') : 'In time';
    for (const b of new Set([...document.querySelectorAll('.lyric-shift'), ...(extra ? [extra] : [])])) {
      b.textContent = txt; b.classList.toggle('moved', !!o);
      b.setAttribute('aria-label', o ? 'Lyrics ' + txt + '. Reset timing' : 'Lyrics timing as found');
    }
  }
  function lyricsOnScreen() {
    if (!lyricRows.length) return false;
    const np = $('now-playing');
    return !!document.querySelector('.lyrics-panel.karaoke') && (np.open || !!document.querySelector('#side-body .lyrics-panel'));
  }
  function lyricLoop() {
    if (lyricRAF || audio.paused || !lyricsOnScreen()) return;
    const frame = () => {
      lyricRAF = 0;
      if (audio.paused || !lyricsOnScreen()) return;
      syncLyrics(audio.currentTime);
      lyricRAF = requestAnimationFrame(frame);
    };
    lyricRAF = requestAnimationFrame(frame);
  }
  onAudio('play', lyricLoop);
  for (const ev of ['pause', 'seeked', 'ratechange']) onAudio(ev, () => syncLyrics(audio.currentTime, true));
  reduceMotion.addEventListener?.('change', () => syncLyrics(audio.currentTime, true));
  // holdLine keeps the line being sung about 30% down its panel. The first lines start right
  // under the tabs and the highlight moves down them; once it reaches that spot the lyrics scroll
  // to hold it there (APV, Dec 25: the empty space above the lyrics was "abysmal").
  function holdLine(p, line, still) {
    let box = p.parentElement;
    while (box && box !== document.body && !/(auto|scroll)/.test(getComputedStyle(box).overflowY)) box = box.parentElement;
    if (!box || box === document.body) return;
    const top = line ? box.scrollTop + line.getBoundingClientRect().top - box.getBoundingClientRect().top - box.clientHeight * 0.3 : 0;
    box.scrollTo({ top: Math.max(0, Math.round(top)), behavior: still ? 'auto' : 'smooth' });
  }
  const pct = (t, s, e) => e > s ? Math.max(0, Math.min(1, (t - s) / (e - s))) : (t >= s ? 1 : 0);
  function syncLyrics(t, force) {
    if (!lyricLines.length) return;
    const ms = t * 1000 + lyricOffset();
    let i = -1;
    for (let j = 0; j < lyricLines.length; j++) if (lyricLines[j].ms <= ms + 120) i = j;
    const still = reduceMotion.matches;
    if (lyricManualUntil && performance.now() > lyricManualUntil) {
      lyricManualUntil = 0;
      for (const q of document.querySelectorAll('.lyrics-panel')) q.classList.remove('manual');
      force = true;
    }
    if (i !== lyricIndex || force) {
      const changed = i !== lyricIndex;
      lyricIndex = i;
      // With timed lyrics the line keeps its place (a note between lines), so nothing jumps.
      setLyricLine(i >= 0 ? (lyricLines[i].text || '♪') : '♪');
      for (const b of lyricRows) {
        const j = Number(b.dataset.i), d = i < 0 ? Math.min(6, j + 1) : Math.min(6, Math.abs(j - i));
        b.dataset.d = String(d);
        b.classList.toggle('on', j === i);
        b.classList.toggle('past', j < i);
        if (j !== i) for (const w of b.children) { w.style.removeProperty('--p'); w.classList.remove('now'); }
      }
      if ((changed || force) && !lyricManualUntil) {
        for (const p of document.querySelectorAll('.lyrics-panel')) holdLine(p, p.querySelector('.lyric.on'), still);
      }
    }
    // The line being sung: each word fills as it's sung (a word held a second or more glows).
    if (i >= 0) {
      for (const b of lyricRows) {
        if (Number(b.dataset.i) !== i) continue;
        for (const w of b.children) {
          const s = Number(w.dataset.s), e = Number(w.dataset.e);
          let f = pct(ms, s, e);
          if (still) f = ms >= s ? 1 : 0;
          w.style.setProperty('--p', (f * 112 - 6).toFixed(1) + '%');
          w.classList.toggle('now', ms >= s && ms < e);
        }
      }
    }
    for (const g of lyricGaps) {
      const s = Number(g.dataset.s), e = Number(g.dataset.e), on = ms >= s && ms < e;
      g.classList.toggle('on', on);
      const f = on ? pct(ms, s, e) : 0;
      [...g.children].forEach((d, k) => d.style.setProperty('--f', String(Math.max(0, Math.min(1, f * 3 - k)))));
    }
  }

  // ---------- Navigation ----------
  let tabNow = 'home', tabBefore = 'home';
  // Back: every screen change is a history entry, so the browser's back button and Android's
  // back gesture return to the page before. Open sheets and dialogs close first.
  const navDepth = () => (history.state && history.state.depth) || 0;
  history.scrollRestoration = 'manual';
  // Per-entry view state stays in this page, never in the URL or saved
  // history. Capture before a navigation replaces or hides the old list.
  const views = new Map();
  let route = location.hash || '#home', navigation = 0;
  function rememberView(e) {
    const depth = navDepth(), filter = $('library-filter');
    if (document.querySelector('dialog[open]') && views.get(depth)?.hash === route) return;
    const from = e.target.closest?.('main button[aria-label]');
    const view = { hash: route, top: $('main').scrollTop, y: scrollY, tabBefore,
      focus: from?.getAttribute('aria-label'), kind: document.querySelector('.disco-filter [aria-pressed=true]')?.dataset.kind };
    if (tabNow === 'library') Object.assign(view, { libTab, text: filter.value, destination: filter.dataset.destination,
      sort: $('library-sort').value, host: $('host-only').checked });
    if (tabNow === 'search') Object.assign(view, { text: $('q').value, searchFilter, lastSearch });
    views.set(depth, view);
    if (views.size > 24) views.delete(views.keys().next().value);
  }
  document.addEventListener('click', rememberView, true);
  const dialogs = [];
  function updateBackTarget() {
    window.AresNative?.setBackEnabled?.(navDepth() > 0 || !menu.hidden || !!document.querySelector('dialog[open]'));
  }
  // The most recently opened dialog is on top, regardless of DOM order.
  const layers = new MutationObserver(changes => {
    for (const { target } of changes) {
      if (target === menu) continue;
      const at = dialogs.indexOf(target);
      if (at !== -1) dialogs.splice(at, 1);
      if (target.open) dialogs.push(target);
    }
    updateBackTarget();
  });
  for (const d of document.querySelectorAll('dialog')) layers.observe(d, { attributes: true, attributeFilter: ['open'] });
  layers.observe(menu, { attributes: true, attributeFilter: ['hidden'] });
  function navTo(hash, drill = false) {
    ++navigation;
    if (location.hash === hash && !drill) history.replaceState({ depth: navDepth() }, '', hash);
    else {
      history.pushState({ depth: navDepth() + 1 }, '', hash);
      views.delete(navDepth());
    }
    route = hash;
    updateBackTarget();
  }
  function closeTopOverlay() {
    if (!menu.hidden) { closeMenu(); return true; }
    const top = [...dialogs].reverse().find(d => d.open) || document.activeElement?.closest('dialog[open]') || document.querySelector('dialog[open]');
    if (!top) return false;
    if (top === np && npPanel) showNpPanel('');
    else top.close();
    return true;
  }
  window.aresBack = () => {
    if (closeTopOverlay()) return true;
    if (navDepth() > 0) { history.back(); return true; }
    return false;
  };
  window.addEventListener('popstate', guard(async () => {
    if (closeTopOverlay()) { history.pushState({ depth: navDepth() + 1 }, '', route); return; }
    const serial = ++navigation;
    route = location.hash;
    updateBackTarget();
    const tab = decodeURIComponent(route.slice(1));
    const saved = views.get(navDepth());
    const v = saved?.hash === route ? saved : null;
    if (v) tabBefore = v.tabBefore;
    if (tab === 'library' && v?.libTab) {
      selectLibraryTab(v.libTab);
      const filter = $('library-filter');
      filter.value = v.text;
      if (v.destination) filter.dataset.destination = v.destination;
      else delete filter.dataset.destination;
      $('library-sort').value = v.sort;
      $('host-only').checked = v.host;
    }
    if (tab === 'search' && v?.searchFilter) {
      $('q').value = v.text;
      if (lastSearch !== v.lastSearch) {
        ++searchSerial;
        lastSearch = v.lastSearch;
        $('results').replaceChildren();
      }
      setFilter(v.searchFilter);
    }
    if (tab.startsWith('artist/')) await openArtist(tab.slice(7), true);
    else if (tab.startsWith('idx-artist/')) await openIndexArtist(tab.slice(11), true);
    else if (tab.startsWith('idx-album/')) await openIndexAlbum(tab.slice(10), true);
    else if (tab.startsWith('yt-artist/')) await openYTArtist(tab.slice(10), true);
    else if (tab.startsWith('yt-album/')) await openYTAlbum(tab.slice(9), true);
    else if (tab.startsWith('yt-disco/')) await openYTDiscography(tab.slice(9), true, v?.kind);
    else await show(['home', 'search', 'following', 'library', 'studio'].includes(tab) ? tab : 'home', true);
    if (!v || serial !== navigation) return;
    const focus = v.focus && $(tabNow)?.querySelector('button[aria-label="' + CSS.escape(v.focus) + '"]');
    (focus || $('main')).focus({ preventScroll: true });
    $('main').scrollTo({top: v.top, behavior:'instant'});
    scrollTo({top: v.y, behavior:'instant'});
  }));
  // Screen changes cross-fade where the browser supports view transitions; a cover tapped in
  // a list grows into the page it opens (see coverTransition). The player and the tabs stay.
  let viewMorph = null, painted = false;
  // Only after the first screen has painted (a transition started while loading can stall).
  addEventListener('load', () => requestAnimationFrame(() => requestAnimationFrame(() => { painted = true; })));
  function show(tab, keepHash) {
    const morph = viewMorph; viewMorph = null;
    // Only a cover growing into its page uses a view transition (which holds taps until it
    // ends); other screen changes fade in with CSS and never hold a tap.
    if (morph && document.startViewTransition && painted && !stillMotion() && !document.hidden) {
      const from = morph && morph.from;
      if (from) from.style.viewTransitionName = 'cover';
      try {
        const t = document.startViewTransition(() => {
          if (from) from.style.viewTransitionName = '';
          showNow(tab, keepHash);
          if (morph) morph.build();
        });
        // A transition holds the page still until it ends: never let one hang.
        const guardT = setTimeout(() => { try { t.skipTransition(); } catch (_) {} }, 900);
        t.finished.finally(() => { clearTimeout(guardT); });
        t.finished.finally(() => { for (const x of document.querySelectorAll('.vt-cover')) { x.style.viewTransitionName = ''; x.classList.remove('vt-cover'); } }).catch(() => {});
        return;
      } catch (_) { if (from) from.style.viewTransitionName = ''; }
    }
    const loaded = showNow(tab, keepHash);
    if (morph) morph.build();
    return loaded;
  }
  function showNow(tab, keepHash) {
    if (tab === 'studio' && !(state && ['creator', 'both'].includes(state.config.mode))) { tab = 'home'; keepHash = false; }
    if (tab !== 'artist') tabBefore = tab;
    tabNow = tab;
    document.querySelector('.top .brand span').textContent = ({library:'Library', following:'Following', studio:'Studio'})[tab] || 'Ares';
    if (tab !== 'studio') stopFetchPoll();
    for (const b of document.querySelectorAll('[data-tab]')) b.setAttribute('aria-current', String(b.dataset.tab === tab || (tab === 'artist' && b.dataset.tab === tabBefore)));
    for (const v of document.querySelectorAll('.view')) v.hidden = v.id !== tab;
    const load = { home: renderHome, following: loadFollows, library: loadLibrary, studio: loadStudio }[tab];
    const loaded = load && guard(load)();
    if (tab === 'search') setTimeout(() => { if (!$('q').value) $('q').focus({ preventScroll: true }); }, 0);
    if (!keepHash) navTo('#' + tab);
    $('main').scrollTop = 0; scrollTo(0, 0);
    return loaded;
  }
  for (const nav of [$('tabs'), $('bottom-nav')]) nav.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-tab]');
    if (!b) return;
    if (b.dataset.tab === 'library') {
      selectLibraryTab('history');
      $('library-tabs').scrollLeft = 0;
    }
    show(b.dataset.tab);
  });
  // The cover of the row or tile last tapped, for its page to grow out of.
  let tapped = { art: null, at: 0 };
  document.addEventListener('click', (e) => {
    const art = e.target.closest('.tile-main, .trow-main, .top-card')?.querySelector('.art');
    if (art) tapped = { art, at: Date.now() };
  }, true);
  document.addEventListener('click', (e) => { const b = e.target.closest('[data-go]'); if (b) show(b.dataset.go); });
  // Studio and publishing live in Settings > Advanced (APV, Dec 23: peers and Studio under
  // Advanced); #studio still opens it.
  const studioOn = () => !!state && ['creator', 'both'].includes(state.config.mode);
  $('start-hosting').addEventListener('click', guard(async () => {
    if (!studioOn()) {
      await act('ares.set', { mode: state.config.mode === 'index' ? 'both' : 'creator' });
      await loadSettings();
    }
    if ($('settings').open) $('settings').close();
    show('studio');
  }));
  $('s-open-studio').addEventListener('click', () => { if ($('settings').open) $('settings').close(); show('studio'); });

  document.addEventListener('click', e => {
    const b = e.target.closest('[data-shortcut]');
    if (!b) return;
    if (tabNow === 'library') navTo('#library', true);
    else show('library');
    $('library-tabs').querySelector('[data-lib="' + b.dataset.shortcut + '"]').click();
  });
  $('choose-host').onclick = () => window.AresNative?.chooseHost();
  // Phone-only mode: saved songs are copied to the folder picked here (normally Sol's).
  $('phone-drive-pick').onclick = () => window.AresNative?.chooseDriveFolder?.();
  window.aresDriveChanged = () => { if (window.AresNative?.driveFolder) $('phone-drive-name').textContent = window.AresNative.driveFolder() || 'No folder chosen'; };
  const syncDrive = () => { if (!state?.listener) try { window.AresNative?.syncDrive?.(); } catch (_) {} };
  // The phone (This device) copied new changes from Sol Drive: Home shows them at once.
  window.aresSynced = () => { if (tabNow === 'home') guard(renderHome)(); };
  // ---------- Home ----------
  async function renderHome() {
    checkOneLibrary();
    // This device on a phone: pick up what the other devices played, liked and saved first
    // (Sol Drive's copies arrive through the app), so Recents and likes match them.
    if (window.AresNative?.syncDrive && state && !state.in_sol && !state.listener) await act('ares.sync_status').catch(() => {});
    const [hist, follows, lists] = await Promise.all([act('ares.history', { limit: 12 }), act('ares.follows'), act('ares.playlists'), loadYTFollows()]);
    await loadLibraryData();
    const box = $('home-shelves'); box.replaceChildren();
    let st = null;
    try {
      st = await act('ares.stats', { period: 'month', tz_offset_min: tzOffset() });
      if (st.plays || st.minutes) {
        const b = el('button', 'home-stats'); b.type = 'button'; b.id = 'home-stats';
        const t = el('div', 'txt');
        const top = st.top_tracks[0];
        t.append(el('div', 't1', 'Your listening, last 30 days'), el('div', 't2', [top ? 'Top track: ' + top.title : '', st.listening_oclock ? 'most at ' + st.listening_oclock : ''].filter(Boolean).join(' · ')));
        b.append(el('div', 'big', num(st.minutes) + ' min'), t);
        b.addEventListener('click', () => { libTab = 'stats'; for (const x of $('library-tabs').children) x.setAttribute('aria-pressed', String(x.dataset.lib === 'stats')); show('library'); });
        box.append(b);
      }
    } catch (_) { /* stats are optional on Home */ }
    const recent = (hist.tracks || []).filter(v => v.available).map(entryFromView);
    if (recent.length) {
      const picks = el('section','quick-picks');
      picks.append(el('span','eyebrow','Recently played'), el('h2',null,'Listen again'));
      for (const e of recent.slice(0,4)) picks.append(trackRow(e,{from:'Listen again',like:false}));
      box.append(picks);
    }
    // Most played this month: what you actually listen to, after what you just played.
    const top = ((st && st.top_tracks) || []).filter(v => v.available && v.plays > 1).map(entryFromView);
    if (top.length >= 3) box.append(shelf('Most played', top.slice(0, 10).map(e => card(e, { from: 'Most played' })),
      button('Play all', 'plain', () => playCollection(top, 'Most played'))));
    // Artists and albums from your listening (shared history, so the same on every device);
    // the music index's opened ones when there is no listening yet.
    let heard = { artists: [], albums: [] }, ix = { artists: [], albums: [] };
    try { heard = await act('ares.home_listening'); } catch (_) { /* older Anchor */ }
    try { ix = await act('ares.index_home'); } catch (_) { /* the music index is optional on Home */ }
    const heardArtists = heard.artists.map(a => listenedArtistTile(a));
    const shown = new Set(heard.artists.map(a => fold(a.name)));
    const moreArtists = ix.artists.filter(a => !shown.has(fold(a.name)));
    const artistTiles = [...heardArtists, ...decorateTiles(moreArtists.map(artistTile), moreArtists.map(a => a.name))].slice(0, 16);
    if (artistTiles.length) box.append(shelf('Artists', artistTiles, button('Find more', 'plain', () => show('search'))));
    if (heard.pictures_pending) pictureLater(1);
    const albumTiles = [];
    const shownAlbums = new Set();
    for (const al of heard.albums) {
      const songs = savedTracks.filter(it => it.available && (it.album || '').toLowerCase() === al.title.toLowerCase() && fold(albumBy(it)) === fold(al.artist));
      if (!songs.length) continue;
      const entries = songs.map(entryFromLib);
      shownAlbums.add(fold(al.title));
      albumTiles.push(card(entries[0], { title: al.title, sub: al.artist, label: 'Play ' + al.title, onClick: () => playCollection(entries, al.title) }));
    }
    for (const a of ix.albums) if (!shownAlbums.has(fold(a.title)) && albumTiles.length < 16) albumTiles.push(albumTile(a));
    if (albumTiles.length) box.append(shelf('Albums', albumTiles));
    // Newly saved songs, so a library that came over from another device (or was just
    // filled) shows on Home before anything has been played.
    const added = savedTracks.filter(it => it.available).sort((a, b) => (b.added || '').localeCompare(a.added || '')).slice(0, 12).map(entryFromLib);
    if (added.length) box.append(shelf('Recently added', added.map(e => card(e, { from: 'Recently added' })),
      button('Play all', 'plain', () => playCollection(added, 'Recently added'))));
    const liked = savedTracks.filter(it => it.liked && it.available).sort((a, b) => (b.liked_at || '').localeCompare(a.liked_at || '')).map(entryFromLib);
    if (liked.length) box.append(shelf('Liked tracks', liked.slice(0, 12).map(e => card(e, { from: 'Liked tracks' })),
      button('Play all', 'plain', () => playCollection(liked, 'Liked tracks'))));
    const fresh = [];
    for (const f of follows) {
      if (!f.catalog) continue;
      const ts = f.catalog.tracks.slice(-4).reverse();
      for (const t of ts) fresh.push(entryOf(f.artist, f.catalog.name, t, f.catalog.artwork));
    }
    if ((ytFollowCache.fresh || []).length) box.append(shelf('New from artists you follow', ytFollowCache.fresh.slice(0, 16).map(freshTile)));
    if (fresh.length) box.append(shelf('From artists you follow', fresh.slice(0, 16).map(e => card(e, { from: 'Following' }))));
    const yours = [...(ytFollowCache.artists || []).map(ytArtistTile), ...follows.filter(f => f.catalog).map(f => card({ artist: f.artist, title: f.catalog.name, name: '' },
      { round: true, art: artURL(f.artist, f.catalog.artwork), sub: f.catalog.tracks.length + ' tracks', label: 'Open ' + f.catalog.name, onClick: () => openArtist(f.artist) }))];
    if (yours.length) box.append(shelf('Your artists', yours));
    const byKey = new Map(savedTracks.filter(it => it.available && it.track_record).map(it => [tkey(it.artist, it.track), it]));
    const pls = lists.map(p => {
      const entries = p.tracks.map(r => byKey.get(tkey(r.artist, r.track))).filter(Boolean).map(entryFromLib);
      const first = entries[0];
      return card(first || { artist: '', title: p.name, name: '' }, { title: p.name, sub: entries.length + ' playable of ' + p.tracks.length,
        art: first ? songArt(first) : '', label: 'Play playlist ' + p.name, onClick: () => playCollection(entries, p.name) });
    });
    if (pls.length) box.append(shelf('Your playlists', pls));
    if ($('home-stats')) box.append($('home-stats'));
    $('home-empty').hidden = box.children.length > 0;
  }

  // ---------- Search ----------
  let searchSerial = 0, lastSearch = null, searchFilter = 'all';
  $('search-filter').addEventListener('click', (e) => {
    const b = e.target.closest('button'); if (!b) return;
    setFilter(b.dataset.filter);
  });
  // ---------- All of YouTube ----------
  // The YouTube pill searches every upload (APV: obscure albums the catalogs don't have), only
  // when it is tapped or a search is sent with it chosen. What plays from it is saved under the
  // upload's own title and channel, with no matching to an artist or album.
  const isYouTubeLink = (q) => /^(https?:\/\/)?((www|m|music)\.)?(youtu\.be\/|youtube\.com\/(watch|shorts\/|live\/|embed\/))/i.test(q.trim());
  function uploadEntry(u) {
    return { artist: 'yt', track: 'yt:' + u.id, yt: u.id, upload: true, pending: true, title: u.title || 'YouTube video', name: u.channel || '',
      album: '', artwork: null, durationMs: u.duration_ms || 0, credits: [], from: 'YouTube', thumb: u.thumb || '' };
  }
  async function loadUploads() {
    const r = lastSearch;
    if (!r || r.uploads || r.uploadsLoading) return;
    r.uploadsLoading = true; r.uploadsError = '';
    renderResults();
    try { r.uploads = await act('ares.yt_uploads', { query: r.query }); }
    catch (err) { r.uploadsError = err.message || 'YouTube didn’t answer.'; }
    r.uploadsLoading = false;
    if (r === lastSearch) renderResults();
  }
  function drawUploads(box, r) {
    if (r.uploadsLoading || (!r.uploads && !r.uploadsError)) { for (let i = 0; i < 6; i++) box.append(el('div', 'skeleton-row')); return; }
    if (r.uploadsError) { box.append(el('p', 'empty-note', 'YouTube search didn’t work this time. ' + r.uploadsError)); return; }
    if (!r.uploads.length) { box.append(el('p', 'empty-note', 'Nothing on YouTube for “' + r.query + '”.')); return; }
    box.append(el('p', 'hint', 'Everything on YouTube. What you play is saved under the upload’s own name.'));
    const ok = r.uploads.filter(u => !u.note).map(uploadEntry);
    for (const u of r.uploads) {
      if (u.note) { box.append(resultRow({ art: idxArt(u.title, 'sm', ytImg(u.thumb)), title: u.title || 'YouTube video', sub: [u.channel, u.note].filter(Boolean).join(' · '), onTap: () => toast(u.note, true) })); continue; }
      const i = ok.findIndex(e => e.yt === u.id);
      box.append(songRow(ok[i], ok, i, 'YouTube'));
    }
  }
  function youTubeOffer(box, q) {
    const p = el('p', 'hint center yt-offer');
    const b = button('Search all of YouTube', 'tinted small', () => setFilter('youtube')); b.prepend(svg('i-search', 16));
    p.append(document.createTextNode('Not the one? '), b);
    box.append(p);
  }

  // Search history (this browser only) and suggestions from what this host already knows.
  const searchesKey = 'ares-searches';
  function recentSearches() { try { const a = JSON.parse(localStorage.getItem(searchesKey) || '[]'); return Array.isArray(a) ? a.filter(x => typeof x === 'string').slice(0, 8) : []; } catch (_) { return []; } }
  function rememberSearch(q) {
    const list = [q, ...recentSearches().filter(x => x.toLocaleLowerCase() !== q.toLocaleLowerCase())].slice(0, 8);
    try { localStorage.setItem(searchesKey, JSON.stringify(list)); } catch (_) {}
  }
  function runSearch(q) { $('q').value = q; $('search-suggest').hidden = true; $('search-form').requestSubmit(); }
  // Songs from the music index on this device, while typing: no request leaves the device
  // (live:false), so typing never asks MusicBrainz or YouTube. A tap plays the song; pressing
  // search still asks the services for anything the index doesn't have. Answers to older
  // keystrokes are dropped.
  let suggestSeq = 0, suggestTimer = 0;
  function suggestFromIndex(q) {
    clearTimeout(suggestTimer);
    const seq = ++suggestSeq;
    suggestTimer = setTimeout(async () => {
      let r; try { r = await act('ares.index_search', { query: q, live: false }); } catch (_) { return; }
      // Only while typing: a search sent meanwhile drops these (no box over its results).
      if (seq !== suggestSeq || document.activeElement !== $('q') || $('q').value.trim().toLocaleLowerCase() !== q) return;
      const box = $('search-suggest');
      box.querySelectorAll('.sugg.song').forEach(x => x.remove());
      const songs = (r.songs || []).slice(0, 5);
      for (const s of songs) {
        const b = el('button', 'sugg song'); b.type = 'button';
        b.append(svg('i-play', 16), el('span', null, s.title + ' · ' + s.artist), el('span', 'kind', 'Song'));
        b.addEventListener('mousedown', (e) => e.preventDefault());
        b.addEventListener('click', guard(async () => { box.hidden = true; $('q').blur(); playNow(idxEntry(s), 'Search'); }));
        box.append(b);
      }
      // Anything the index lacks is one tap away: this asks MusicBrainz and YouTube.
      box.querySelector('.sugg.online')?.remove();
      const more = el('button', 'sugg online'); more.type = 'button';
      more.append(svg('i-search', 16), el('span', null, 'Search online for “' + $('q').value.trim() + '”'), el('span', 'kind', 'YouTube'));
      more.addEventListener('mousedown', (e) => e.preventDefault());
      more.addEventListener('click', () => runSearch($('q').value.trim()));
      box.append(more);
      box.hidden = false;
    }, 120);
  }

  function renderSuggest() {
    const box = $('search-suggest');
    const q = $('q').value.trim().toLocaleLowerCase();
    box.replaceChildren();
    if (!q) {
      const recent = recentSearches();
      if (!recent.length) { box.hidden = true; return; }
      const head = el('div', 'head'); head.append(el('span', null, 'Recent searches'));
      head.append(button('Clear', 'plain small', () => { try { localStorage.removeItem(searchesKey); } catch (_) {} renderSuggest(); }));
      const chips = el('div', 'chips');
      for (const r of recent) { const b = el('button', null, r); b.type = 'button'; b.addEventListener('click', () => runSearch(r)); chips.append(b); }
      box.append(head, chips); box.hidden = false; return;
    }
    if (q.length < 2) { box.hidden = true; return; }
    const seen = new Set(), out = [];
    const add = (text, kind) => {
      if (!text || out.length >= 6) return;
      const k = text.toLocaleLowerCase();
      if (seen.has(k) || !k.includes(q)) return;
      seen.add(k); out.push([text, kind]);
    };
    for (const r of recentSearches()) add(r, 'Recent');
    for (const f of followCache || []) if (f.catalog) add(f.catalog.name, 'Artist');
    for (const it of savedTracks || []) { add(it.name, 'Artist'); add(it.title, 'Track'); add(it.album, 'Album'); }
    suggestFromIndex(q);
    if (!out.length) { box.hidden = true; return; }
    for (const [text, kind] of out) {
      const b = el('button', 'sugg'); b.type = 'button';
      b.append(svg(kind === 'Recent' ? 'i-queue' : 'i-search', 16), el('span', null, text), el('span', 'kind', kind));
      b.addEventListener('mousedown', (e) => e.preventDefault());
      b.addEventListener('click', () => runSearch(text));
      box.append(b);
    }
    box.hidden = false;
  }
  function clearSongs() {}
  $('q').addEventListener('input', renderSuggest);
  $('q').addEventListener('focus', () => { if (!followCache.length) act('ares.follows').then(f => { followCache = f; }).catch(() => {}); renderSuggest(); });
  $('q').addEventListener('blur', () => setTimeout(() => { if (document.activeElement && $('search-suggest').contains(document.activeElement)) return; $('search-suggest').hidden = true; }, 150));
  // Search: the music index (MusicBrainz songs, artists and albums) leads, with saved music and
  // Ares artists alongside. Index songs play through yt-dlp; nothing else needs setting up.
  $('search-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault();
    const q = $('q').value.trim(); if (!q) return;
    clearTimeout(suggestTimer); suggestSeq++;
    clearSongs();
    rememberSearch(q); $('search-suggest').hidden = true;
    // On a phone, put the keyboard away so the results get the whole screen.
    if (matchMedia('(pointer: coarse)').matches) $('q').blur();
    const serial = ++searchSerial;
    lastSearch = { query: q, peer: null, index: null, live: false, loading: true, yt: null, ytError: '', indexError: '', uploads: null };
    // A pasted YouTube link opens that upload.
    if (isYouTubeLink(q)) { lastSearch.loading = false; setFilter('youtube'); return; }
    if (searchFilter === 'youtube') loadUploads();
    renderResults();
    const keep = (r) => serial === searchSerial ? r : Promise.reject(new Error('stale'));
    const peer = act('ares.search', { query: q }).then(keep).then(async (r) => { await loadLibraryData(); if (serial !== searchSerial) return; lastSearch.peer = r; renderResults(); }).catch(() => {});
    const local = act('ares.index_search', { query: q }).then(keep).then((r) => { if (!lastSearch.live) { lastSearch.index = r; renderResults(); } }).catch(() => {});
    // YouTube Music through yt-dlp runs every time, so a quiet or unreachable index never
    // leaves the page empty. Songs that match the index play as the index song.
    const yt = act('ares.yt_search', { query: q }).then(keep).then((r) => {
      lastSearch.yt = r.songs || []; lastSearch.ytAlbums = r.albums || []; lastSearch.ytArtists = r.artists || [];
      if (r.error && !lastSearch.yt.length) lastSearch.ytError = r.error;
      renderResults();
    })
      .catch((err) => { if (serial === searchSerial) { lastSearch.ytError = err.message; lastSearch.yt = []; } });
    try {
      const r = await act('ares.index_search', { query: q, live: true });
      if (serial !== searchSerial) return;
      lastSearch.index = r; lastSearch.live = true;
      if (r.error) lastSearch.indexError = r.error;
      renderResults();
    } catch (err) { if (serial === searchSerial) lastSearch.indexError = err.message; }
    await Promise.all([peer, local, yt]);
    if (serial !== searchSerial) return;
    lastSearch.loading = false;
    renderResults();
  }));

  // Index songs become player entries that find their audio when they come up.
  const idxNames = new Map(); // index artist id -> name, for an artist page opened by id
  function idxEntry(s) {
    const saved = s.local && savedTracks.find(it => it.local_file && it.track === s.local && it.available);
    if (saved) return Object.assign(entryFromLib(saved), { idx: s.id, artistId: s.artist_id, albumId: s.album_id });
    if (s.artist_id && s.artist) idxNames.set(s.artist_id, s.artist);
    return { artist: 'idx', track: s.id, idx: s.id, pending: true, miss: s.miss || '', title: s.title, name: s.artist, artistId: s.artist_id,
      albumId: s.album_id, album: s.album, artwork: null, durationMs: s.length_ms || 0, credits: [] };
  }
  // A YouTube Music result that the index doesn't know: saved through yt-dlp when played.
  function ytEntry(song) {
    return { artist: 'yt', track: 'yt:' + song.id, yt: song.id, pending: true, title: song.title, name: song.artist || '',
      album: song.album || '', artwork: null, durationMs: song.duration_ms || 0, credits: [], from: 'Search',
      thumb: song.thumb || '', ytArtist: song.artist_id || '', ytAlbum: song.album_id || '' };
  }
  const ytImg = (u) => u ? '/api/ytimg?v=2&u=' + encodeURIComponent(u) : ''; // v=2: pictures without video bars
  // One song across sources: notes such as "(Official Video)" don't count, but a version
  // does ("(2012 Version)", "(Ana's Version)", "- Remastered 2009"): a search result for one
  // version never stands in for a saved copy or index song of another.
  const songKey = (title, artist) => {
    const v = songVersion(title);
    let base = (title || '').replace(/\s*[([][^)\]]*[)\]]/g, '');
    if (v) for (const d of [' - ', ' – ', ' — ']) { const i = base.lastIndexOf(d); if (i > 0 && noteVersion(base.slice(i + d.length))) base = base.slice(0, i); }
    return fold(base) + (v ? '\u0001' + v : '') + '\0' + fold(artist);
  };
  const hue = (name) => { let h = 0; for (const c of name || '') h = (h * 31 + c.codePointAt(0)) % 360; return h; };
  // Index entries have no cover until saved: a coloured tile with the initials stands in.
  function idxArt(name, cls, url) {
    const box = artBox(url || '', cls);
    {
      // The tile stays behind a cover, so a missing cover shows the tile.
      box.classList.add('art-initials');
      box.style.setProperty('--h', String(hue(name)));
      box.querySelector('.art-ph').replaceChildren(el('span', 'ini', (name || '?').split(/\s+/).filter(Boolean).slice(0, 2).map(w => [...w][0]).join('').toUpperCase()));
    }
    return box;
  }
  const coverURL = (albumId) => albumId && !(state && state.config && state.config.no_covers) ? '/api/cover/' + encodeURIComponent(albumId) : '';
  function entryArt(e, cls) {
    // An index song not saved yet has its album's cover; anything else, the song's own.
    if (e.pending && !e.yt && !e.thumb && e.albumId && !libItem(e)) return idxArt(e.album || e.title, cls, coverURL(e.albumId));
    return e.pending ? idxArt(e.album || e.title, cls, songArt(e)) : artBox(songArt(e), cls);
  }
  // A search row: artwork, title, what it is, and a menu, like a music app.
  function resultRow({ art, title, sub, onTap, menu, label, key, like, song }) {
    const row = el('div', 'trow result');
    if (key) row.dataset.key = key;
    const main = el('button', 'trow-main'); main.type = 'button';
    main.setAttribute('aria-label', label || title);
    main.append(art);
    const txt = el('span', 'txt'); txt.append(el('span', 't1', title), el('span', 't2', sub)); main.append(txt);
    main.addEventListener('click', guard(onTap));
    row.append(main);
    if (like) row.append(like);
    if (menu) { const more = iconButton('i-more', 'More for ' + title, () => openMenu(more, title, menu())); row.append(more); }
    if (song) { rowSong.set(row, song); songSwipes(row, song); }
    if (song ? sameSong(P.current, song) : key && P.current && tkey(P.current.artist, P.current.track) === key) row.classList.add('playing');
    return row;
  }
  // The YouTube video behind a song, when Ares knows it.
  function videoOf(e) {
    if (e.yt) return e.yt;
    const it = !e.pending && lib.get(tkey(e.artist, e.track));
    return it && /^youtube:[A-Za-z0-9_-]{11}$/.test(it.source || '') ? it.source.slice(8) : '';
  }
  function openYouTube(id) {
    const a = document.createElement('a');
    a.href = 'https://music.youtube.com/watch?v=' + encodeURIComponent(id);
    a.rel = 'noreferrer noopener'; a.target = '_blank'; a.referrerPolicy = 'no-referrer';
    document.body.append(a); a.click(); a.remove();
  }
  function songRow(e, list, i, from) {
    const sub = e.miss ? 'Not matched on YouTube: ' + e.miss : [e.name, e.durationMs ? fmt(e.durationMs / 1000) : ''].filter(Boolean).join(' · ');
    const row = resultRow({ art: entryArt(e, 'sm'), title: e.title, sub, key: tkey(e.artist, e.track), label: 'Play ' + e.title + (e.name ? ' by ' + e.name : ''),
      like: likable(e) ? likeButton(e) : null, song: e,
      // A search result plays at once, and its radio fills Up next with similar songs.
      // An album, playlist or list plays in its own order.
      onTap: () => from ? playCollection(list.slice(i), from) : playSongRadio(e),
      menu: () => [
        { label: 'Play next', icon: 'i-play', fn: () => queueAdd([e], true) },
        { label: 'Add to queue', icon: 'i-queue', fn: () => queueAdd([e], false) },
        e.pending ? { label: 'Start radio', icon: 'i-radio', fn: () => startRadio(e) } : null,
        e.ytArtist ? { label: 'Go to artist', icon: 'i-people', fn: () => openYTArtist(e.ytArtist) } : e.artistId ? { label: 'Go to artist', icon: 'i-people', fn: () => openIndexArtist(e.artistId, false, e.name) } : null,
        albumMenuItem(e),
        videoOf(e) ? { label: 'Open in YouTube', icon: 'i-play', fn: () => openYouTube(videoOf(e)) } : null,
        ...(e.pending ? [] : trackMenuItems(e).filter(x => x && !['Play next', 'Add to queue', 'Go to artist', 'Go to album', 'Go to single'].includes(x.label))),
      ] });
    if (e.yt) row.dataset.source = 'yt';
    if (e.pending && (e.idx || e.yt)) row.addEventListener('pointerdown', () => prepareAhead([e]), { passive: true });
    return row;
  }
  function artistTile(a) {
    if (a.yt) {
      const c = card({ artist: '', title: a.name, name: '' }, { round: true, art: '', sub: 'Artist', label: 'Open ' + a.name, onClick: () => openYTArtist(a.id) });
      c.querySelector('.art').replaceWith(idxArt(a.name, 'tile round', ytImg(a.thumb)));
      return c;
    }
    const meta = [a.type === 'Person' ? 'Artist' : a.type || 'Artist', a.country].filter(Boolean).join(' · ');
    const c = card({ artist: '', title: a.name, name: '' }, { round: true, art: '', sub: meta, label: 'Open ' + a.name, onClick: () => openIndexArtist(a.id, false, a.name) });
    // The index has no pictures; Home brings YouTube Music's (initials until it arrives).
    if (a.thumb) c.querySelector('.art').replaceWith(idxArt(a.name, 'tile round', ytImg(a.thumb)));
    return c;
  }
  function albumTile(a, showArtist = true) {
    if (a.yt || (a.id || '').startsWith('MPRE')) {
      const c = card({ artist: '', title: a.title, name: '' }, { title: a.title, sub: [a.type || 'Album', showArtist ? a.artist : '', a.year].filter(Boolean).join(' · '), art: '',
        label: 'Open ' + a.title, onClick: () => openYTAlbum(a.id) });
      c.querySelector('.art').replaceWith(idxArt(a.title, 'tile', ytImg(a.thumb)));
      return c;
    }
    const c = card({ artist: '', title: a.title, name: '' }, { title: a.title, sub: [a.type || 'Album', showArtist ? a.artist : '', a.year].filter(Boolean).join(' · '), art: '',
      label: 'Open ' + a.title, onClick: () => openIndexAlbum(a.id) });
    const old = c.querySelector('.art'); old.replaceWith(idxArt(a.title, 'tile', coverURL(a.id)));
    return c;
  }
  // An artist from your listening: its YouTube Music picture and page, else the index's page.
  function listenedArtistTile(a) {
    const open = a.yt_id ? () => openYTArtist(a.yt_id) : a.index_id ? () => openIndexArtist(a.index_id, false, a.name) : () => { show('search'); runSearch(a.name); };
    const c = card({ artist: '', title: a.name, name: '' }, { round: true, art: '', sub: 'Artist', label: 'Open ' + a.name, onClick: open });
    c.querySelector('.art').replaceWith(idxArt(a.name, 'tile round', a.thumb ? ytImg(a.thumb) : ''));
    c.dataset.artist = fold(a.name);
    if (!a.thumb) c.dataset.noPicture = '1';
    return c;
  }
  // Pictures still being looked up arrive in the tiles already shown, a moment later,
  // without drawing Home again.
  function pictureLater(round) {
    setTimeout(async () => {
      if ($('home').hidden || !document.querySelector('#home [data-no-picture]')) return;
      let heard; try { heard = await act('ares.home_listening'); } catch (_) { return; }
      for (const a of heard.artists || []) {
        if (!a.thumb) continue;
        const tile = document.querySelector('#home [data-no-picture][data-artist="' + CSS.escape(fold(a.name)) + '"]');
        if (!tile) continue;
        tile.querySelector('.art').replaceWith(idxArt(a.name, 'tile round', ytImg(a.thumb)));
        delete tile.dataset.noPicture;
        if (a.yt_id) { const b = tile.querySelector('.tile-main'); const nb = b.cloneNode(true); nb.addEventListener('click', guard(() => openYTArtist(a.yt_id))); b.replaceWith(nb); }
      }
      if (heard.pictures_pending && round < 4) pictureLater(round + 1);
    }, 1500 * round);
  }
  function decorateTiles(tiles, names) { tiles.forEach((t, i) => { const a = t.querySelector('.art'); if (a && !a.querySelector('img')) a.replaceWith(idxArt(names[i], a.className.replace('art ', ''))); }); return tiles; }
  // nameLike: the query is the name, give or take a typo or two ("radiohed" for Radiohead).
  const fold = (s) => (s || '').normalize('NFKD').replace(/[\u0300-\u036f]/g, '').toLocaleLowerCase().replace(/[^\p{L}\p{N}]+/gu, '');
  function nameLike(q, name) {
    const a = fold(q), b = fold(name);
    if (!a || !b) return false;
    if (a === b || (a.length >= 4 && b.startsWith(a) && a.length >= b.length - 3)) return true;
    if (Math.abs(a.length - b.length) > 2 || b.length < 5) return false;
    let prev = Array.from({ length: b.length + 1 }, (_, i) => i);
    for (let i = 1; i <= a.length; i++) {
      const cur = [i];
      for (let j = 1; j <= b.length; j++) cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
      prev = cur;
    }
    return prev[b.length] <= (b.length >= 8 ? 2 : 1);
  }
  function setFilter(f) { searchFilter = f; for (const x of $('search-filter').children) x.setAttribute('aria-pressed', String(x.dataset.filter === f)); if (f === 'youtube') loadUploads(); renderResults(); }
  // Results arrive from several sources a moment apart. A tap must never be lost to that:
  // while a finger or button is down on the list, updates wait until it lifts (and its click
  // has landed), and an update that would draw the same rows leaves the rows in place.
  let resultsHeld = false, resultsWaiting = false;
  {
    const box = $('results');
    box.addEventListener('pointerdown', () => { resultsHeld = true; });
    const release = () => {
      if (!resultsHeld) return;
      setTimeout(() => { resultsHeld = false; if (resultsWaiting) { resultsWaiting = false; renderResults(); } }, 350);
    };
    for (const ev of ['pointerup', 'pointercancel']) box.addEventListener(ev, release);
    document.addEventListener('pointerup', release, true);
  }
  function renderResults() {
    if (resultsHeld) { resultsWaiting = true; return; }
    const shown = $('results');
    const r = lastSearch;
    if (!r) return;
    const box = el('div');
    drawResults(box, r);
    shown.dataset.loading = r.loading ? '1' : '';
    prepareResultsSoon();
    if (box.innerHTML === shown.innerHTML) return;
    shown.replaceChildren(...box.childNodes);
  }
  function drawResults(box, r) {
    const ix = r.index || { songs: [], artists: [], albums: [] };
    const peer = r.peer || { hits: [], library: [] };
    const q = r.query;
    if (searchFilter === 'youtube') { drawUploads(box, r); return; }
    // Songs: what is saved first, then the index, one row per song.
    const saved = (peer.library || []).map(it => Object.assign(entryFromLib(it), it.recording ? { idx: it.recording } : {}));
    const savedIdx = new Set(saved.map(e => e.idx).filter(Boolean));
    const savedKeys = new Set(saved.map(e => (e.title + '\0' + e.name).toLocaleLowerCase()));
    const songs = [...saved];
    for (const s of ix.songs || []) {
      if (savedIdx.has(s.id) || savedKeys.has((s.title + '\0' + s.artist).toLocaleLowerCase())) continue;
      songs.push(idxEntry(s));
    }
    for (const h of peer.hits || []) if (h.track) songs.push(Object.assign(entryOf(h.artist, h.name, h.track, h.artwork), { following: h.following }));
    // Song order follows YouTube Music, which knows what people play; a result that
    // matches an index or saved song plays as that song, so its links stay.
    if ((r.yt || []).length) {
      const byKey = new Map();
      for (const e of songs) { const k = songKey(e.title, e.name); if (!byKey.has(k)) byKey.set(k, e); }
      const used = new Set(), ordered = [];
      for (const y of r.yt) {
        const hit = byKey.get(songKey(y.title, y.artist));
        if (hit) { if (!used.has(hit)) { used.add(hit); ordered.push(hit); } continue; }
        ordered.push(ytEntry(y));
      }
      // Saved songs that YouTube didn't list stay on top; other index songs follow.
      const savedLeft = songs.filter(e => !used.has(e) && !e.pending);
      // Index songs YouTube didn't list are left out, so one search shows one source.
      songs.splice(0, songs.length, ...savedLeft, ...ordered);
    }
    // YouTube Music leads; the music index fills in only when YouTube Music has nothing.
    const ytArtists = (r.ytArtists || []).map(a => ({ id: a.id, name: a.name, thumb: a.thumb, yt: true }));
    const ytAlbums = (r.ytAlbums || []).map(a => Object.assign({ yt: true }, a));
    const artists = ytArtists.length ? ytArtists : ix.artists || [];
    const peerArtists = [...new Map((peer.hits || []).map(h => [h.artist, h])).values()];
    const albums = ytAlbums.length ? ytAlbums : ix.albums || [];
    if (r.loading && !songs.length && !artists.length && !albums.length && (!r.indexError || r.yt === null)) {
      for (let i = 0; i < 6; i++) box.append(el('div', 'skeleton-row'));
      return;
    }
    if (!songs.length && !artists.length && !albums.length && !peerArtists.length) {
      const why = plainError([r.indexError, r.ytError ? 'YouTube: ' + r.ytError : ''].filter(Boolean).join(' '));
      box.append(el('p', 'empty-note', r.loading ? 'Searching…' : why ? 'Search didn’t work this time. ' + why : 'Nothing found for “' + q + '”. Check the spelling or try the artist’s name.'));
      if (!r.loading) youTubeOffer(box, q);
      return;
    }
    const sec = (title, filter, count) => {
      const s = el('section', 'result-sec');
      const h = el('div', 'shelf-head'); h.append(el('h2', null, title));
      if (filter && count) h.append(button('Show all', 'plain small', () => setFilter(filter)));
      s.append(h); return s;
    };
    if (searchFilter === 'all') {
      // Top result: an artist whose name is the query, else the first song.
      // YouTube Music ranks its own artists well: its first one wins when the query starts
      // its name ("xxx" finds XXXTENTACION rather than an artist called XXX).
      const squash = (x) => fold(x).replace(/[^\p{L}\p{N}]+/gu, '');
      const firstYT = ytArtists.length && squash(q) && squash(ytArtists[0].name).startsWith(squash(q)) ? ytArtists[0] : null;
      const topArtist = firstYT || artists.find(a => nameLike(q, a.name)) || (artists[0] && !songs.length ? artists[0] : null);
      const tc = el('section', 'top-result'); tc.append(el('h2', null, 'Top result'));
      const inner = el('div', 'top-card');
      if (topArtist) {
        inner.append(idxArt(topArtist.name, 'lg round', ytImg(topArtist.thumb)));
        const t = el('div', 'top-txt'); t.append(el('div', 'top-title', topArtist.name), el('div', 't2', ['Artist', topArtist.country].filter(Boolean).join(' · ')));
        const acts = el('div', 'row-actions'); acts.append(button('Open', 'primary', () => topArtist.yt ? openYTArtist(topArtist.id) : openIndexArtist(topArtist.id, false, topArtist.name)));
        t.append(acts); inner.append(t);
      } else if (songs.length) {
        const e = songs[0];
        inner.append(entryArt(e, 'lg'));
        const t = el('div', 'top-txt'); t.append(el('div', 'top-title', e.title), el('div', 't2', ['Song', e.name].join(' · ')));
        const acts = el('div', 'row-actions'); acts.append(button('Play', 'primary', () => playSongRadio(e)));
        if (e.ytArtist) acts.append(button('Artist', 'plain', () => openYTArtist(e.ytArtist)));
        else if (e.artistId) acts.append(button('Artist', 'plain', () => openIndexArtist(e.artistId, false, e.name)));
        t.append(acts); inner.append(t);
      }
      if (inner.children.length) { tc.append(inner); box.append(tc); }
      if (songs.length) {
        const s = sec('Songs', 'songs', songs.length > 5);
        songs.slice(0, 5).forEach((e, i) => s.append(songRow(e, songs, i)));
        box.append(s);
      }
      if (artists.length || peerArtists.length) {
        const tiles = [...artists.map(artistTile), ...peerArtists.map(h => card({ artist: h.artist, title: h.name, name: '' }, { round: true, art: artURL(h.artist, h.artwork), sub: 'On Ares', label: 'Open ' + h.name, onClick: () => openArtist(h.artist) }))];
        decorateTiles(tiles, [...artists.map(a => a.name), ...peerArtists.map(h => h.name)]);
        box.append(shelf('Artists', tiles));
      }
      if (albums.length) box.append(shelf('Albums', albums.map(a => albumTile(a))));
    } else if (searchFilter === 'songs') {
      if (!songs.length) box.append(el('p', 'empty-note', r.loading ? 'Searching…' : (ix.songs_error || r.ytError) ? 'The song lookup didn’t work this time. ' + [ix.songs_error, r.ytError ? 'YouTube: ' + r.ytError : ''].filter(Boolean).join(' ') : 'No songs match.'));
      songs.forEach((e, i) => box.append(songRow(e, songs, i)));
    } else if (searchFilter === 'artists') {
      if (!artists.length && !peerArtists.length) box.append(el('p', 'empty-note', 'No artists match.'));
      for (const a of artists) box.append(resultRow({ art: idxArt(a.name, 'sm round', ytImg(a.thumb)), title: a.name, sub: ['Artist', a.country, a.disambiguation].filter(Boolean).join(' · '), onTap: () => a.yt ? openYTArtist(a.id) : openIndexArtist(a.id, false, a.name) }));
      for (const h of peerArtists) box.append(resultRow({ art: artBox(artURL(h.artist, h.artwork), 'sm round'), title: h.name, sub: 'Artist · On Ares', onTap: () => openArtist(h.artist) }));
    } else if (searchFilter === 'albums') {
      if (!albums.length) box.append(el('p', 'empty-note', 'No albums match.'));
      for (const a of albums) box.append(resultRow({ art: idxArt(a.title, 'sm', a.yt ? ytImg(a.thumb) : coverURL(a.id)), title: a.title, sub: [a.type || 'Album', a.artist, a.year].filter(Boolean).join(' · '), onTap: () => a.yt ? openYTAlbum(a.id) : openIndexAlbum(a.id) }));
    }
    if (r.loading) box.append(el('p', 'hint center', 'Looking up more…'));
    else if (searchFilter === 'all' || searchFilter === 'songs') youTubeOffer(box, q);
  }

  // ---------- Index artist and album pages ----------
  // Any track's artist opens a page: the index page when the track is linked to the index, the
  // Ares catalog for published tracks, else the index artist with that name.
  // Go to album, or Go to single when the song is its own release (APV, Dec 25), from any
  // song's menu: its YouTube Music or index album when known, else found by name.
  function albumOf(e) { const it = libItem(e); return (e.album || (it && it.album) || '').trim(); }
  function albumMenuItem(e) {
    if (!e || (!e.ytAlbum && !e.albumId && !e.title)) return null;
    const a = albumOf(e);
    const single = !e.ytAlbum && !e.albumId && (!a || fold(a) === fold(e.title) || / - single$/i.test(a));
    return { label: single ? 'Go to single' : 'Go to album', icon: 'i-library', fn: () => goAlbum(e) };
  }
  function leavePlayer() {
    if (np.open) np.close();
    $('main').focus({ preventScroll: true });
  }
  async function goAlbum(e) {
    if (!e) return;
    leavePlayer();
    if (e.ytAlbum) return openYTAlbum(e.ytAlbum);
    if (e.albumId) return openIndexAlbum(e.albumId);
    const saved = libItem(e);
    if (saved?.album) return showSaved(saved, 'albums');
    const a = albumOf(e).replace(/ - single$/i, '') || e.title;
    const y = await act('ares.yt_search', { query: [e.name, a].filter(Boolean).join(' ') }).catch(() => null);
    const albums = (y && y.albums) || [];
    const byArtist = (x) => !e.name || nameLike(e.name, x.artist || '') || fold(x.artist || '').includes(fold(e.name));
    const hit = albums.find(x => fold(x.title) === fold(a) && byArtist(x)) || albums.find(x => fold(x.title).startsWith(fold(a)) && byArtist(x));
    if (hit) return openYTAlbum(hit.id);
    // A song YouTube Music lists on its own: its song search gives the release it's on.
    const song = ((y && y.songs) || []).find(x => fold(x.title) === fold(e.title) && x.album_id);
    if (song) return openYTAlbum(song.album_id);
    toast('No album page for ' + e.title + ' yet', true);
  }
  async function goArtist(e) {
    if (!e) return;
    leavePlayer();
    if (e.ytArtist) return openYTArtist(e.ytArtist);
    if (e.artistId) return openIndexArtist(e.artistId, false, e.name);
    if (!e.draftHash && e.artist && e.artist !== 'idx' && e.artist !== 'yt') return openArtist(e.artist);
    const saved = libItem(e);
    if (saved?.local_file && !videoOf(e)) return showSaved(saved, 'saved');
    const y = await act('ares.yt_search', { query: e.name }).catch(() => null);
    const hit = y && (y.artists || []).find(x => nameLike(e.name, x.name));
    if (hit) return openYTArtist(hit.id);
    const r = await act('ares.index_search', { query: e.name, live: true }).catch(() => ({}));
    const name = (e.name || '').toLocaleLowerCase();
    const a = (r.artists || []).find(x => x.name.toLocaleLowerCase() === name);
    if (a) return openIndexArtist(a.id, false, a.name);
    if (saved) return showSaved(saved, 'saved');
    toast('No artist page for ' + e.name + ' yet', true);
  }
  // The YouTube Music artist with this name, looked up once per name.
  const ytArtistIds = new Map();
  function ytArtistFor(name) {
    if (!name) return Promise.resolve(null);
    const k = fold(name);
    if (!ytArtistIds.has(k)) ytArtistIds.set(k, act('ares.yt_artist_find', { name }).then((y) => (y && y.id ? y : null)).catch(() => { ytArtistIds.delete(k); return null; }));
    return ytArtistIds.get(k);
  }
  // An index artist's page opens from whichever answers first (Dec 25: Dion's page waited
  // on the music index, then showed one song and a letter). The index has a few seconds;
  // when it is slow, down or has only part of the page, the same artist's YouTube Music
  // page opens instead, with its picture, songs and every release. YouTube Music is asked
  // alongside, so a page the index fills still gets the artist's picture.
  async function openIndexArtist(id, fromHistory, name) {
    const box = $('artist'), hash = '#idx-artist/' + id;
    box.replaceChildren(el('div', 'skeleton-row'), el('div', 'skeleton-row'));
    show('artist', true);
    if (fromHistory) history.replaceState({ depth: navDepth() }, '', hash); else navTo(hash);
    name = name || idxNames.get(id) || '';
    const idx = act('ares.index_artist', { id }).then((v) => ({ v }), (err) => ({ err }));
    let yt = ytArtistFor(name);
    const first = await Promise.race([idx, new Promise((ok) => setTimeout(() => ok(null), 2500))]);
    if (location.hash !== hash) return;
    const full = (r) => r && r.v && !r.v.error && (r.v.albums || []).length;
    if (!full(first)) {
      if (!name) { const r = await idx; name = (r.v && r.v.artist && r.v.artist.name) || ''; yt = ytArtistFor(name); }
      const y = await yt;
      if (location.hash !== hash) return;
      if (y) { console.info('Ares: ' + name + ': the music index was slow or partial, opening YouTube Music\'s page'); return openYTArtist(y.id, true); }
    }
    const got = await idx;
    if (location.hash !== hash) return;
    if (got.err) {
      box.replaceChildren(backButton(), el('p', 'empty-note', got.err.message), button('Try again', 'primary', () => openIndexArtist(id, true, name)));
      return;
    }
    const v = got.v;
    yt.then((y) => { // the index has no pictures: YouTube Music's, when it comes
      const hero = box.querySelector('.artist-hero .art.hero');
      if (y && y.thumb && hero && location.hash === hash) hero.replaceWith(idxArt(v.artist.name, 'hero round', ytImg(y.thumb)));
    });
    if (v.refreshing) setTimeout(() => { if (location.hash === hash) openIndexArtist(id, true, name); }, 8000);
    box.replaceChildren();
    const back = button('Back', 'plain back', () => { if (navDepth() > 0) history.back(); else show(tabBefore); }); back.prepend(svg('i-down', 18));
    const a = v.artist;
    const hero = el('header', 'artist-hero');
    hero.append(idxArt(a.name, 'hero round'));
    const info = el('div', 'hero-txt');
    const years = a.begin ? a.begin + (a.end ? '–' + a.end : '') : '';
    info.append(el('span', 'eyebrow', 'Artist'), el('h1', null, a.name), el('p', 't2', [a.type, a.country, years, a.disambiguation].filter(Boolean).join(' · ')));
    const songs = (v.songs || []).map(idxEntry);
    prefind(songs);
    const acts = el('div', 'row-actions');
    if (songs.length) acts.append(button('Play', 'primary', () => playCollection(songs, a.name)), button('Shuffle', 'plain', () => playCollection(shuffleArray(songs.slice()), a.name)));
    info.append(acts); hero.append(info);
    box.append(back, hero);
    if (v.error && !(v.albums || []).length) {
      const note = el('p', 'hint', v.refreshing ? 'The music index is slow right now, so albums come in when it answers. ' : 'The music index didn’t answer just now, so some albums may be missing. ');
      note.append(button('Try again', 'link-btn', () => openIndexArtist(id, true, name)));
      box.append(note);
    }
    if (!songs.length) {
      // Nothing saved from the index yet: fill the page from YouTube Music.
      const s = el('section', 'result-sec'); s.append(el('h2', null, 'Songs'), el('div', 'skeleton-row'));
      box.append(s);
      act('ares.songs', { query: a.name }).then((list) => {
        if (location.hash !== '#idx-artist/' + id) return;
        const mine = (list || []).filter(y => !y.artist || nameLike(a.name, y.artist) || fold(y.artist).includes(fold(a.name)));
        const ys = (mine.length ? mine : list || []).slice(0, 10).map(ytEntry);
        s.replaceChildren(el('h2', null, 'Songs'));
        if (!ys.length) { s.append(el('p', 'hint', 'No songs found yet.')); return; }
        ys.forEach((e, i) => s.append(songRow(e, ys, i, a.name)));
      }).catch((err) => { if (location.hash === '#idx-artist/' + id) s.replaceChildren(el('h2', null, 'Songs'), el('p', 'hint', err.message)); });
    }
    if (songs.length) {
      const s = el('section', 'result-sec'); s.append(el('h2', null, 'Songs'));
      songs.slice(0, 10).forEach((e, i) => s.append(songRow(e, songs, i, a.name)));
      box.append(s);
    }
    const groups = { Album: [], EP: [], Single: [], Other: [] };
    for (const al of v.albums || []) (groups[al.type] || groups.Other).push(al);
    for (const [k, title] of [['Album', 'Albums'], ['EP', 'EPs'], ['Single', 'Singles'], ['Other', 'More']]) {
      if (groups[k].length) box.append(shelf(title, groups[k].map(al => albumTile(al, false))));
    }

  }
  // YouTube Music artist and album pages.
  function ytPageStart(hash, fromHistory) {
    const box = $('artist');
    const art = !fromHistory && Date.now() - tapped.at < 1500 && tapped.art && tapped.art.isConnected ? tapped.art : null;
    const img = art && art.querySelector('img');
    const album = /album/.test(hash);
    const build = () => {
      box.replaceChildren();
      if (img) {
        // A shell of the page with the tapped cover where the page's cover will be, so the
        // cover can grow into place while the rest loads.
        const hero = el('header', 'artist-hero shell' + (album ? ' album' : ''));
        const cover = artBox(img.src, 'hero' + (album ? '' : ' round'));
        cover.classList.add('vt-cover'); cover.style.viewTransitionName = 'cover';
        hero.append(cover, el('div', 'hero-txt'));
        box.append(backButton(), hero);
      }
      box.append(el('div', 'skeleton-row'), el('div', 'skeleton-row'));
    };
    if (img) viewMorph = { from: art, build };
    else build();
    show('artist', true);
    if (fromHistory) history.replaceState({ depth: navDepth() }, '', hash); else navTo(hash);
    return box;
  }
  function backButton() { const b = button('Back', 'plain back', () => { if (navDepth() > 0) history.back(); else show(tabBefore); }); b.prepend(svg('i-down', 18)); return b; }
  async function openYTArtist(id, fromHistory) {
    const hash = '#yt-artist/' + id, box = ytPageStart(hash, fromHistory);
    let v;
    try { v = await act('ares.yt_artist', { id }); }
    catch (err) { if (location.hash === hash) box.replaceChildren(backButton(), el('p', 'empty-note', err.message)); return; }
    if (location.hash !== hash) return;
    box.replaceChildren();
    const a = v.artist, songs = (v.songs || []).map(ytEntry);
    const hero = el('header', 'artist-hero');
    hero.append(idxArt(a.name, 'hero round', ytImg(a.thumb)));
    const info = el('div', 'hero-txt');
    info.append(el('span', 'eyebrow', 'Artist'), el('h1', null, a.name));
    const acts = el('div', 'row-actions');
    if (songs.length) acts.append(button('Play', 'primary', () => playCollection(songs, a.name)), button('Shuffle', 'plain', () => playCollection(shuffleArray(songs.slice()), a.name)));
    if (!ytFollowCache.artists.length) await loadYTFollows();
    acts.append(followButton(a));
    info.append(acts); hero.append(info);
    box.append(backButton(), hero);
    if (songs.length) {
      const s = el('section', 'result-sec'); s.append(el('h2', null, 'Songs'));
      songs.slice(0, 10).forEach((e, i) => s.append(songRow(e, songs, i, a.name)));
      box.append(s);
    }
    // Every release is a scroll away (APV, Dec 25): "See full discography" sits at the top
    // of the releases and as the last tile of each row, where the artist page's short list
    // ends.
    const groups = { Album: [], EP: [], Single: [] };
    for (const al of v.albums || []) (groups[al.type] || groups.Album).push(Object.assign({ yt: true }, al));
    let first = true;
    for (const [k, title] of [['Album', 'Albums'], ['EP', 'EPs'], ['Single', 'Singles']]) {
      if (!groups[k].length) continue;
      const link = first ? button('See full discography', 'plain', () => openYTDiscography(id)) : null;
      first = false;
      box.append(shelf(title, [...groups[k].map(al => albumTile(al, false)), discoTile(id)], link));
    }
    if (!songs.length && !(v.albums || []).length) box.append(el('p', 'empty-note', 'Nothing is listed for this artist yet.'));
  }
  // The last tile of an artist's row of releases: every one of them, by year.
  function discoTile(id) {
    const c = card({ artist: '', title: 'See full discography', name: '' }, { title: 'See full discography', sub: 'Every release, by year', art: '',
      label: 'See the full discography', onClick: () => openYTDiscography(id) });
    const a = c.querySelector('.art'); const more = el('span', 'art tile disco-more'); more.append(svg('i-library', 32)); a.replaceWith(more);
    return c;
  }
  // Every album, EP and single, by year, newest first. The full list loads only when this
  // opens, and the host keeps it for a day; if it can't be read, the artist page's short list
  // shows.
  async function openYTDiscography(id, fromHistory, kind = 'all') {
    const hash = '#yt-disco/' + id, box = ytPageStart(hash, fromHistory);
    let v;
    try { v = await act('ares.yt_discography', { id }); }
    catch (err) {
      if (location.hash !== hash) return;
      const page = await act('ares.yt_artist', { id }).catch(() => null);
      v = { artist: page ? page.artist : { id, name: '' }, albums: page ? page.albums || [] : [], error: 'Couldn’t load the full list (' + err.message + '). These are the releases on the artist’s page.' };
    }
    if (location.hash !== hash) return;
    const draw = () => {
      box.replaceChildren(backButton());
      const head = el('header', 'disco-head');
      head.append(el('span', 'eyebrow', 'Discography'), el('h1', null, v.artist.name || 'Artist'));
      box.append(head);
      const counts = { Album: 0, EP: 0, Single: 0 };
      for (const al of v.albums || []) counts[al.type] = (counts[al.type] || 0) + 1;
      const chips = el('div', 'chips disco-filter'); chips.setAttribute('role', 'group'); chips.setAttribute('aria-label', 'Show');
      for (const [k, label] of [['all', 'All'], ['Album', 'Albums'], ['EP', 'EPs'], ['Single', 'Singles']]) {
        if (k !== 'all' && !counts[k]) continue;
        const b = button(label + (k === 'all' ? '' : ' ' + counts[k]), '', () => { kind = k; draw(); });
        b.dataset.kind = k; b.setAttribute('aria-pressed', String(kind === k)); chips.append(b);
      }
      box.append(chips);
      if (v.error) box.append(el('p', 'hint', v.error));
      const shown = (v.albums || []).filter(al => kind === 'all' || al.type === kind);
      const total = el('p', 'hint'); total.textContent = shown.length + (shown.length === 1 ? ' release' : ' releases'); box.append(total);
      // One heading a year, newest first; the year's albums before its EPs and singles.
      const byYear = new Map();
      for (const al of shown) { const y = /^\d{4}$/.test(al.year || '') ? al.year : ''; if (!byYear.has(y)) byYear.set(y, []); byYear.get(y).push(al); }
      const order = { Album: 0, EP: 1, Single: 2 };
      const years = [...byYear.keys()].sort((a, b) => (b || '0').localeCompare(a || '0'));
      for (const y of years) {
        const sec = el('section', 'result-sec disco-year');
        sec.append(el('h2', null, y || 'Year not listed'));
        const grid = el('div', 'disco-grid');
        for (const al of byYear.get(y).sort((a, b) => (order[a.type] ?? 0) - (order[b.type] ?? 0))) grid.append(albumTile(Object.assign({ yt: true }, al, { year: '' }), false));
        sec.append(grid); box.append(sec);
      }
      if (!shown.length) box.append(el('p', 'empty-note', 'Nothing is listed for this artist yet.'));
    };
    draw();
  }
  async function openYTAlbum(id, fromHistory) {
    const hash = '#yt-album/' + id, box = ytPageStart(hash, fromHistory);
    let v;
    try { v = await act('ares.yt_album', { id }); }
    catch (err) { if (location.hash === hash) box.replaceChildren(backButton(), el('p', 'empty-note', err.message)); return; }
    if (location.hash !== hash) return;
    box.replaceChildren();
    const al = v.album, songs = (v.songs || []).map(ytEntry);
    const hero = el('header', 'artist-hero album');
    hero.append(idxArt(al.title, 'hero', ytImg(al.thumb)));
    const info = el('div', 'hero-txt');
    const total = songs.reduce((t, e) => t + (e.durationMs || 0), 0);
    const meta = el('p', 't2');
    if (al.artist) {
      const by = el('button', 'link-btn', al.artist); by.type = 'button';
      if (al.artist_id) by.addEventListener('click', guard(() => openYTArtist(al.artist_id)));
      meta.append(by, document.createTextNode(' · '));
    }
    meta.append(document.createTextNode([al.type || 'Album', al.year, songs.length ? songs.length + ' songs' : '', total ? Math.round(total / 60000) + ' min' : ''].filter(Boolean).join(' · ')));
    info.append(el('span', 'eyebrow', al.type || 'Album'), el('h1', null, al.title), meta);
    const acts = el('div', 'row-actions');
    if (songs.length) acts.append(button('Play', 'primary', () => playCollection(songs, al.title)), button('Shuffle', 'plain', () => playCollection(shuffleArray(songs.slice()), al.title)),
      saveAllButton([al.title, al.artist].filter(Boolean).join(' · '), songs, 'Save ' + (al.type || 'album').toLowerCase()));
    info.append(acts); hero.append(info);
    box.append(backButton(), hero);
    const list = el('section', 'result-sec');
    songs.forEach((e, i) => {
      const row = songRow(e, songs, i, al.title);
      row.querySelector('.art').replaceWith(el('span', 'trow-num', String(i + 1)));
      list.append(row);
    });
    if (!songs.length) list.append(el('p', 'empty-note', 'No tracks are listed for this release.'));
    box.append(list);
  }
  // ---------- Saving whole albums ----------
  // One tap saves every song of an album, EP or list on the host, one after another, so it goes
  // on with the app closed. The Library shows how far it got, and failed songs can be retried.
  let saveRuns = [], saveWatch = null, saveSerial = 0;
  const savedOn = () => state?.listener ? 'My Anchor' : 'this device';
  const copied = new Map(), saveEntries = new WeakMap(), offlineEntries = new WeakMap();
  const onNode = e => {
    const it = libItem(e);
    return it?.available && it.local_file && !it.elsewhere ? it.track_record?.media?.hash : null;
  };
  function offlineButton(entries) {
    if (!state?.listener || !window.AresNative?.downloadAlbum) return null;
    const b = button('Download to this phone', 'plain small', () => {
      const ids = [...new Set(entries.map(onNode))];
      if (ids.length && !ids.includes(null)) window.AresNative.downloadAlbum(JSON.stringify(ids));
    });
    b.dataset.offline = '';
    offlineEntries.set(b, entries);
    paintOfflineButton(b);
    return b;
  }
  function paintOfflineButton(b) {
    const ids = offlineEntries.get(b).map(onNode);
    b.hidden = !ids.length || ids.some(h => !h) || ids.length > 300;
    const ready = ids.every(h => copied.get(h) === 'ready');
    const busy = [...copied.values()].includes('copying');
    b.disabled = ready || busy;
    b.textContent = ready ? 'Available offline on this phone' :
      ids.some(h => copied.get(h) === 'copying') ? 'Downloading to this phone…' : 'Download to this phone';
  }
  window.aresOfflineState = (hashes, status) => {
    for (const hash of hashes) copied.set(hash, status);
    document.querySelectorAll('[data-offline]').forEach(paintOfflineButton);
  };
  function saveAllButton(title, entries, label = 'Save album') {
    const where = savedOn();
    const b = button(label + ' to ' + where, 'plain', async () => {
      const songs = entries.filter(e => e?.pending && (e.yt || e.idx) && !onNode(e))
        .map(e => ({ video: e.yt || '', recording: e.idx || '', title: e.title || '', artist: e.name || '' }));
      if (!songs.length) { paintSaveButton(b); return; }
      b.disabled = true;
      try {
        const run = await act('ares.save_all', { title, songs });
        saveRuns = [run, ...saveRuns.filter(x => x.id !== run.id)];
        watchSaves();
      } finally { paintSaveButton(b); }
    });
    b.prepend(svg('i-download', 16)); b.dataset.saveTitle = title; b.dataset.saveLabel = b.textContent;
    b.setAttribute('aria-live', 'polite');
    saveEntries.set(b, entries);
    paintSaveButton(b);
    const actions = document.createDocumentFragment();
    actions.append(b);
    const offline = offlineButton(entries);
    if (offline) actions.append(offline);
    return actions;
  }
  function paintSaveButton(b) {
    // A title or a previous completed run alone does not prove that all
    // tracks of this edition still exist on the selected node.
    const entries = saveEntries.get(b);
    const run = saveRuns.find(x => x.running && x.title === b.dataset.saveTitle);
    const complete = entries.every(onNode);
    const missing = entries.some(e => e?.pending && !onNode(e));
    b.disabled = complete || !!run || !missing;
    b.querySelector('use').setAttribute('href', complete ? '#i-check' : '#i-download');
    const label = complete ? 'Saved on ' + savedOn() : run ?
      'Saving ' + (run.saved + run.failed.length) + ' of ' + run.total + ' on ' + savedOn() :
      missing ? b.dataset.saveLabel : 'Online only';
    if (b.lastChild.textContent !== label) b.lastChild.textContent = label;
  }
  function refreshSaveButtons() {
    document.querySelectorAll('[data-save-title]').forEach(paintSaveButton);
    document.querySelectorAll('[data-offline]').forEach(paintOfflineButton);
  }
  function renderSaveRuns() {
    const box = $('save-runs');
    box.replaceChildren();
    const shown = saveRuns.filter(r => r.running || r.failed.length);
    box.hidden = !shown.length;
    for (const r of shown) {
      const card = el('div', 'save-run');
      const done = r.saved + r.failed.length;
      const head = el('div', 'save-run-head');
      head.append(el('strong', null, (r.title || 'Saving songs') + ' · ' + savedOn()), el('span', 't2', r.running ? done + ' of ' + r.total : r.saved + ' of ' + r.total + ' saved'));
      const bar = el('progress'); bar.max = r.total; bar.value = done;
      card.append(head, bar);
      if (r.running && r.current) card.append(el('p', 't2', 'Now: ' + r.current));
      if (r.failed.length) {
        const why = r.failed.slice(0, 3).map(f => (f.title || 'A song') + ': ' + f.reason).join(' · ');
        card.append(el('p', 't2 save-miss', r.failed.length + (r.failed.length === 1 ? ' song didn’t save. ' : ' songs didn’t save. ') + why));
      }
      const acts = el('div', 'row-actions');
      if (r.failed.length) acts.append(button('Try again', 'tinted small', async () => { await act('ares.save_retry', { id: r.id }); watchSaves(); }));
      if (r.running) acts.append(button('Stop', 'plain small', async () => { await act('ares.save_stop', { id: r.id }); watchSaves(); }));
      else acts.append(button('Dismiss', 'plain small', () => { saveRuns = saveRuns.filter(x => x !== r); renderSaveRuns(); }));
      card.append(acts);
      box.append(card);
    }
    refreshSaveButtons();
  }
  async function watchSaves() {
    clearTimeout(saveWatch);
    const serial = ++saveSerial;
    let runs;
    try { runs = await act('ares.save_runs'); } catch { return; }
    if (serial !== saveSerial) return;
    const before = new Map(saveRuns.map(r => [r.id, r.saved]));
    saveRuns = runs || [];
    // New songs saved: show them in the Library.
    if (saveRuns.some(r => r.saved !== (before.get(r.id) ?? 0))) { await loadLibraryData().catch(() => {}); if (!$('library').hidden) renderLibrary(); }
    if (serial !== saveSerial) return;
    renderSaveRuns();
    if (saveRuns.some(r => r.running)) saveWatch = setTimeout(watchSaves, 3000);
  }
  setTimeout(watchSaves, 1500);

  async function openIndexAlbum(id, fromHistory) {
    const box = $('artist');
    box.replaceChildren(el('div', 'skeleton-row'), el('div', 'skeleton-row'));
    show('artist', true);
    if (fromHistory) history.replaceState({ depth: navDepth() }, '', '#idx-album/' + id); else navTo('#idx-album/' + id);
    const v = await act('ares.index_album', { id });
    if (location.hash !== '#idx-album/' + id) return;
    box.replaceChildren();
    const back = button('Back', 'plain back', () => { if (navDepth() > 0) history.back(); else show(tabBefore); }); back.prepend(svg('i-down', 18));
    const al = v.album;
    const songs = (v.songs || []).map(idxEntry);
    prefind(songs);
    const hero = el('header', 'artist-hero album');
    const savedArt = songs.find(e => !e.pending && e.artwork);
    hero.append(savedArt ? artBox(artURL(savedArt.artist, savedArt.artwork), 'hero') : idxArt(al.title, 'hero', coverURL(al.id)));
    const info = el('div', 'hero-txt');
    const total = songs.reduce((t, e) => t + (e.durationMs || 0), 0);
    const by = el('button', 'link-btn', al.artist); by.type = 'button'; by.addEventListener('click', guard(() => openIndexArtist(al.artist_id, false, al.artist)));
    const meta = el('p', 't2'); meta.append(by, document.createTextNode(' · ' + [al.type || 'Album', al.year, songs.length ? songs.length + ' songs' : '', total ? Math.round(total / 60000) + ' min' : ''].filter(Boolean).join(' · ')));
    info.append(el('span', 'eyebrow', al.type || 'Album'), el('h1', null, al.title), meta);
    const acts = el('div', 'row-actions');
    if (songs.length) acts.append(button('Play', 'primary', () => playCollection(songs, al.title)), button('Shuffle', 'plain', () => playCollection(shuffleArray(songs.slice()), al.title)),
      saveAllButton([al.title, al.artist].filter(Boolean).join(' · '), songs, 'Save ' + (al.type || 'album').toLowerCase()));
    info.append(acts); hero.append(info);
    box.append(back, hero);
    const list = el('section', 'result-sec');
    songs.forEach((e, i) => {
      const row = songRow(e, songs, i, al.title);
      row.querySelector('.art').replaceWith(el('span', 'trow-num', String(i + 1)));
      list.append(row);
    });
    if (!songs.length) list.append(el('p', 'empty-note', 'The music index has no track list for this release yet.'));
    box.append(list);
  }
  $('open-form').addEventListener('submit', guard(async (e) => { e.preventDefault(); const l = $('link').value.trim(); if (l) await openArtist(l); }));

  // ---------- Artist page ----------
  async function openArtist(link, fromHistory) {
    const serial = navigation;
    const v = await act('ares.open', { link });
    if (navigation !== serial) return;
    renderArtist(v);
    show('artist', true);
    if (fromHistory) history.replaceState({ depth: navDepth() }, '', '#artist/' + v.artist);
    else navTo('#artist/' + v.artist);
  }
  function renderArtist(v) {
    const box = $('artist'); box.replaceChildren();
    const back = button('Back', 'plain back', () => { if (navDepth() > 0) history.back(); else show(tabBefore); }); back.prepend(svg('i-down', 18));
    box.append(back);
    if (!v.catalog) { const e = el('div', 'empty'); e.append(el('h3', null, 'Withdrawn'), el('p', null, 'The artist withdrew this catalog.')); box.append(e); return; }
    const c = v.catalog;
    const head = el('header', 'artist-hero');
    const url = artURL(v.artist, c.artwork);
    head.append(artBox(url, 'hero'));
    const info = el('div', 'artist-info');
    info.append(el('p', 'eyebrow', 'ARTIST'), el('h1', null, c.name));
    if (c.bio) info.append(el('p', 'bio', c.bio));
    info.append(el('p', 'hint', c.tracks.length + (c.tracks.length === 1 ? ' track' : ' tracks') + ' · signed catalog'));
    const entries = c.tracks.map(t => entryOf(v.artist, c.name, t, c.artwork));
    const acts = el('div', 'row-actions');
    const playAll = button('Play', 'primary', () => playCollection(entries, c.name)); playAll.prepend(svg('i-play', 18));
    const shuf = button('Shuffle', 'tinted', () => { const s = shuffleArray(entries.slice()); playCollection(s, c.name + ' (shuffled)'); }); shuf.prepend(svg('i-shuffle', 18));
    const radio = button('Radio', 'plain', () => startRadio(entries[0])); radio.prepend(svg('i-radio', 18));
    for (const b of [playAll, shuf, radio]) b.disabled = !entries.length;
    acts.append(playAll, shuf, radio);
    if (v.artist !== me) acts.append(v.following ? button('Following', 'plain following', async () => {
      if (!confirm('Stop following ' + c.name + '?')) return;
      await act('ares.unfollow', { artist: v.artist }); v.following = false; renderArtist(v); toast('Unfollowed');
    }) : button('Follow', 'tinted', async () => { await act('ares.follow', { link: v.artist }); v.following = true; renderArtist(v); toast('Following ' + c.name); }));
    info.append(acts); head.append(info); box.append(head);
    if (url) coverColor(url).then(rgb => { if (rgb) head.style.setProperty('--hero', rgb.join(' ')); });
    const list = el('div', 'tracks numbered');
    entries.forEach((e, i) => list.append(trackRow(e, { number: i + 1, hideName: true, from: c.name,
      sub: (e.credits || []).map(x => x.name + ' (' + x.role + ')').join(', ') })));
    if (!entries.length) list.append(el('p', 'empty-note', 'No tracks yet.'));
    box.append(list, el('p', 'hint mono', 'Artist key ' + v.artist));
  }

  // ---------- Following ----------
  // ---------- Following YouTube Music artists ----------
  // Follow any artist from its page; the list is the same on every device. New releases since
  // the follow show on Home (the host checks each artist twice a day).
  let ytFollowCache = { artists: [], fresh: [] };
  async function loadYTFollows() { try { ytFollowCache = await act('ares.yt_follows'); } catch (_) {} return ytFollowCache; }
  const isFollowedYT = (id) => (ytFollowCache.artists || []).some(a => a.id === id);
  function followButton(a) {
    const b = button('', 'plain', async () => {
      const now = !isFollowedYT(a.id);
      const r = await act('ares.yt_follow', { id: a.id, name: a.name, thumb: a.thumb || '', follow: now });
      ytFollowCache.artists = r || [];
      paint(); toast(now ? 'Following ' + a.name : 'Unfollowed ' + a.name);
    });
    const paint = () => { const on = isFollowedYT(a.id); b.textContent = on ? 'Following' : 'Follow'; b.setAttribute('aria-pressed', String(on)); b.classList.toggle('tinted', on); };
    b.dataset.follow = a.id; paint();
    return b;
  }
  function ytArtistTile(a) { return artistTile({ id: a.id, name: a.name, thumb: a.thumb, yt: true }); }
  function freshTile(al) { return albumTile(Object.assign({ yt: true }, al), true); }
  async function loadFollows() {
    const [list] = await Promise.all([act('ares.follows'), loadYTFollows()]);
    const yt = $('yt-follows'); yt.replaceChildren();
    if ((ytFollowCache.fresh || []).length) yt.append(shelf('New releases', ytFollowCache.fresh.slice(0, 16).map(freshTile)));
    const grid = el('div', 'artist-grid');
    for (const a of ytFollowCache.artists || []) {
      const c = ytArtistTile(a);
      const more = iconButton('i-more', 'More for ' + a.name, () => openMenu(more, a.name, [
        { label: 'Open artist', fn: () => openYTArtist(a.id) },
        { label: 'Discography', fn: () => openYTDiscography(a.id) },
        { label: 'Unfollow', icon: 'i-x', fn: async () => { ytFollowCache.artists = await act('ares.yt_follow', { id: a.id, name: a.name, follow: false }); toast('Unfollowed ' + a.name); loadFollows(); } },
      ]));
      more.classList.add('tile-more'); c.append(more); grid.append(c);
    }
    if (!grid.children.length) grid.append(el('p', 'empty-note', 'Tap Follow on any artist’s page. Their new releases show up on Home.'));
    yt.append(grid);
    renderArtistGrid($('follows'), list, '');
    $('ares-follows').hidden = !list.length;
  }
  function renderArtistGrid(box, list, emptyText) {
    box.replaceChildren();
    if (!list.length) { box.append(el('p', 'empty-note', emptyText)); return; }
    for (const f of list) {
      const name = f.catalog ? f.catalog.name : (f.name || 'Artist');
      const c = card({ artist: f.artist, title: name, name: '' }, { round: true, art: f.catalog ? artURL(f.artist, f.catalog.artwork) : '',
        sub: f.withdrawn ? 'Withdrawn' : f.catalog ? f.catalog.tracks.length + (f.catalog.tracks.length === 1 ? ' track' : ' tracks') : 'Not loaded',
        label: 'Open ' + name, onClick: () => openArtist(f.artist) });
      if (f.error) c.append(el('span', 'badge warn', 'Offline'));
      const more = iconButton('i-more', 'More for ' + name, () => openMenu(more, name, [
        { label: 'Open artist', fn: () => openArtist(f.artist) },
        { label: 'Check for new music', fn: async () => { await act('ares.refresh', { artist: f.artist }); toast('Up to date'); await loadFollows(); } },
        { label: 'Unfollow', icon: 'i-x', fn: async () => { await act('ares.unfollow', { artist: f.artist }); toast('Unfollowed ' + name); await loadFollows(); if (libTab === 'artists') { await loadArtistsTab(); renderLibrary(); } } },
      ]));
      more.classList.add('tile-more');
      c.append(more);
      box.append(c);
    }
  }
  $('follow-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault(); const l = $('follow-link').value.trim(); if (!l) return;
    const f = await act('ares.follow', { link: l }); $('follow-link').value = ''; toast('Following ' + (f.name || 'artist')); loadFollows();
  }));
  $('refresh-all').addEventListener('click', guard(async () => { await act('ares.refresh', {}); await loadFollows(); toast('Up to date'); }));


  async function reviewLabels(it) {
    const { artist, track } = it;
    // The host's one-track reply suffices even if a full library fetch fails.
    function showLabels(row) {
      const saved = lib.get(tkey(artist, track));
      if (!saved?.local_file) return;
      saved.name = row.artist; saved.title = row.title;
      if (saved.track_record) saved.track_record.title = row.title;
      refreshPlayerLabels();
      rerenderLibraryIfOpen();
    }
    const r = await act('ares.song_labels', { track });
    showLabels(r);
    $('label-current').textContent = r.artist + ' · ' + r.title;
    $('label-source').textContent = (state.listener ? 'Anchor' : 'This device') + ' · File tags ' + r.tags +
      (r.edited ? ' · Edited' : r.upload ? ' · Upload' : '');
    $('label-choice').textContent = r.file_title
      ? 'Use ' + r.file_artist + ' · ' + r.file_title + ' in this library? The audio file and lyrics stay unchanged.'
      : 'No clear filename correction found.';
    const apply = $('label-apply');
    apply.hidden = !r.file_title;
    apply.onclick = guard(async () => {
      apply.disabled = true;
      try {
        const updated = await act('ares.song_labels', { track, artist: r.file_artist, title: r.file_title });
        $('label-review').close();
        showLabels(updated);
        await loadLibraryData().catch(() => {});
        toast('Track labels updated');
      } finally { apply.disabled = false; }
    });
    $('label-review').showModal();
  }

  // Library labels.
  let editingLabel = null;
  function editLabels(it, tags = {}) {
    editingLabel = { artist: it.artist, track: it.track };
    // A saved file's title and artist can change too (written into the file as well).
    const file = !!it.local_file;
    $('library-song-title-row').hidden = $('library-artist-row').hidden = !file;
    $('library-song-title').value = it.title || ''; $('library-artist').value = it.name || '';
    editingLabel.file = file ? { title: it.title || '', artist: it.name || '' } : null;
    $('library-album').setCustomValidity('');
    $('library-album').value = it.album || tags.album || '';
    $('library-track-number').value = it.track_number || tags.track_number || '';
    $('library-editor').showModal();
  }
  $('library-editor-close').addEventListener('click', () => $('library-editor').close());
  $('library-editor').addEventListener('close', () => { editingLabel = null; });
  $('library-editor-form').addEventListener('submit', guard(async e => {
    e.preventDefault();
    if (!editingLabel) return;
    const submit = e.submitter;
    if (submit) submit.disabled = true;
    try {
      const f = editingLabel.file, title = $('library-song-title').value.trim(), artist = $('library-artist').value.trim();
      if (f && title && (title !== f.title || artist !== f.artist)) await act('ares.song_rename', { track: editingLabel.track, title, artist });
      await act('ares.library_edit', { artist: editingLabel.artist, track: editingLabel.track, album: $('library-album').value,
        track_number: Number($('library-track-number').value || 0) });
      $('library-editor').close();
      await loadLibrary();
    } catch (err) {
      // The global toast sits behind the modal; keep a correction in the form.
      $('library-album').setCustomValidity(err.message);
      $('library-album').reportValidity();
    } finally { if (submit) submit.disabled = false; }
  }));
  $('library-editor-form').addEventListener('input', () => $('library-album').setCustomValidity(''));
  $('library-export').addEventListener('click', () => {
    const tracks = savedTracks.map(({ artist, track, name, title, album, track_number }) =>
      ({ artist, track, name, title, album: album || '', track_number: track_number || 0 }));
    const url = URL.createObjectURL(new Blob([JSON.stringify({ version: 1, tracks }, null, 2)],
      { type: 'application/json' }));
    const a = el('a'); a.href = url; a.download = 'ares-library-labels.json'; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  });
  let playlistPick = null;
  function pickerMode() {
    const create = $('playlist-picker-list').value === 'new';
    $('playlist-new').hidden = !create;
    $('playlist-new-name').disabled = !create;
    $('playlist-picker-add').textContent = create ? 'Create playlist' : 'Add track';
    $('playlist-picker-status').textContent = '';
  }
  $('playlist-picker-list').addEventListener('change', pickerMode);
  async function openPlaylistPicker(it) {
    const lists = await act('ares.playlists');
    const options = $('playlist-picker-list');
    options.replaceChildren();
    for (const p of lists) {
      const option = el('option', null, p.name);
      option.value = p.id;
      options.append(option);
    }
    playlistPick = { artist: it.artist, track: it.track, lists };
    if (lists.length < 50) {
      const option = el('option', null, 'Create new playlist…');
      option.value = 'new';
      options.append(option);
    }
    $('playlist-new-name').value = '';
    $('playlist-picker-add').disabled = false;
    pickerMode();
    $('playlist-picker').showModal();
  }
  $('playlist-picker-close').addEventListener('click', () => $('playlist-picker').close());
  $('playlist-picker').addEventListener('close', () => { playlistPick = null; });
  $('playlist-picker-form').addEventListener('submit', guard(async e => {
    e.preventDefault();
    const pick = playlistPick;
    const selection = pick?.lists.find(p => p.id === $('playlist-picker-list').value);
    const add = $('playlist-picker-add');
    const create = $('playlist-picker-list').value === 'new';
    if (!pick || (!selection && !create) || add.disabled) return;
    add.disabled = true;
    try {
      const ref = { artist: pick.artist, track: pick.track };
      if (create) {
        await act('ares.playlist_save', { name: $('playlist-new-name').value, tracks: [ref] });
      } else {
        await act('ares.playlist_append', { id: selection.id, revision: selection.revision || 0, ...ref });
      }
      if (playlistPick === pick) $('playlist-picker').close();
      await loadPlaylists();
      toast('Added to private playlist');
    } catch (err) {
      if (playlistPick === pick) $('playlist-picker-status').textContent = err.message;
    } finally {
      if (playlistPick === pick) add.disabled = false;
    }
  }));
  let playlistDraft = null;
  function openPlaylistEditor(p) {
    playlistDraft = { ...p, tracks: [...p.tracks] };
    $('playlist-editor-name').value = p.name;
    $('playlist-editor-status').textContent = '';
    renderPlaylistEditor();
    $('playlist-editor').showModal();
  }
  function renderPlaylistEditor() {
    const box = $('playlist-editor-tracks'); box.replaceChildren();
    const byTrack = new Map(savedTracks.map(t => [trackKey(t.artist, t.track), t]));
    playlistDraft.tracks.forEach((ref, i) => {
      const t = byTrack.get(trackKey(ref.artist, ref.track));
      const row = el('li', 'item queue-item');
      row.append(el('div', 'txt', t ? t.title + ' · ' + t.name + (t.available ? '' : ' · unavailable') : 'No longer saved'));
      function step(label, delta) {
        const control = button(label, 'ghost', () => {
          const next = i + delta;
          const refs = playlistDraft.tracks;
          [refs[i], refs[next]] = [refs[next], refs[i]];
          renderPlaylistEditor();
          box.children[next].querySelector('button:not(:disabled)').focus();
        });
        control.disabled = i + delta < 0 || i + delta >= playlistDraft.tracks.length;
        return control;
      }
      row.append(step('Earlier', -1), step('Later', 1), button('Remove', 'ghost', () => {
        playlistDraft.tracks.splice(i, 1);
        renderPlaylistEditor();
        (box.children[Math.min(i, box.children.length - 1)]?.querySelector('button:not(:disabled)') || $('playlist-editor-name')).focus();
      }));
      box.append(row);
    });
  }
  $('playlist-editor-cancel').addEventListener('click', () => $('playlist-editor').close());
  $('playlist-editor').addEventListener('close', () => { playlistDraft = null; });
  $('playlist-editor-form').addEventListener('submit', guard(async e => {
    e.preventDefault();
    if (!playlistDraft) return;
    const submit = $('playlist-editor-form').querySelector('button[type="submit"]');
    if (submit.disabled) return;
    const draft = playlistDraft;
    submit.disabled = true;
    try {
      await act('ares.playlist_edit', { id: draft.id, revision: draft.revision || 0,
        name: $('playlist-editor-name').value, tracks: draft.tracks });
      if (playlistDraft === draft) $('playlist-editor').close();
      await loadPlaylists();
    } catch (err) {
      if (playlistDraft === draft) $('playlist-editor-status').textContent = err.message;
    } finally { submit.disabled = false; }
  }));

  // ---------- Library ----------
  let libTab = 'history', savedPlaylists = [], historyCache = null;
  let historyRequest = 0;
  async function loadHistory() {
    const request = ++historyRequest;
    const result = await act('ares.history', { limit: 200 });
    if (request === historyRequest) historyCache = result;
  }
  $('library-tabs').addEventListener('click', guard(async (e) => {
    const b = e.target.closest('button'); if (!b) return;
    selectLibraryTab(b.dataset.lib);
    if (libTab === 'history') await loadHistory();
    if (libTab === 'artists' || libTab === 'saved') await loadArtistsTab();
    renderLibrary();
  }));
  function selectLibraryTab(name) {
    if (libTab !== name && $('library-filter').dataset.destination) {
      $('library-filter').value = '';
      delete $('library-filter').dataset.destination;
    }
    libTab = name;
    for (const x of $('library-tabs').children) x.setAttribute('aria-pressed', String(x.dataset.lib === name));
  }
  // Prefer the actual saved album over a name search for another release.
  // Keep other same-name albums distinct, including compilation credits.
  function showSaved(item, tab) {
    selectLibraryTab(tab);
    $('library-filter').value = tab === 'albums' ? item.album : item.name;
    $('library-filter').dataset.destination = '1';
    if (!item.available) $('host-only').checked = false;
    navTo('#library', true);
    show('library', true);
    renderLibrary();
    focusSaved(item, tab);
  }
  function focusSaved(item, tab) {
    const head = tab === 'albums' && [...$('library-list').querySelectorAll('.album-head')].find(h => h.dataset.album === albumKey(item));
    // Opening an artist is navigation. Focusing the search field opens
    // the Android keyboard and consumes Back before the list can return.
    const target = head || $('library-tabs').querySelector('[aria-pressed="true"]');
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: 'nearest' });
  }
  let followCache = [];
  async function loadArtistsTab() { [followCache] = await Promise.all([act('ares.follows'), loadYTFollows()]); }
  async function loadLibrary() {
    await loadLibraryData();
    savedPlaylists = await act('ares.playlists');
    if (libTab === 'history') await loadHistory();
    if (libTab === 'artists' || libTab === 'saved') await loadArtistsTab();
    const focused = document.activeElement.closest('.album-head');
    renderLibrary();
    if (focused && libTab === 'albums' && !$('library').hidden) {
      const item = savedTracks.find(x => albumKey(x) === focused.dataset.album);
      if (item) focusSaved(item, 'albums');
    }
  }
  async function loadPlaylists() {
    savedPlaylists = await act('ares.playlists');
    if (!$('library').hidden && libTab === 'playlists') renderLibrary();
  }
  function rerenderLibraryIfOpen() { if (!$('library').hidden) renderLibrary(); }
  const heldHere = t => t.available && !t.elsewhere &&
    (t.own_source || t.verified_on_host || t.kept_path || t.local_file || t.local_import);
  function includedOnHost(t) {
    return !$('host-only').checked || heldHere(t);
  }
  const playableEntry = (it) => it.available && it.track_record ? entryFromLib(it) : null;
  function statusOf(it) {
    if (it.elsewhere) return 'Online only';
    if (!it.available) return it.local_import ? 'Private import removed' : 'No longer published';
    return it.local_import ? 'Private import on ' + savedOn() : it.own_source ? 'Your source track' : it.verified_on_host ? 'On ' + savedOn() : 'Bookmark';
  }
  function libRow(it, extraMenu) {
    const e = it.track_record ? entryFromLib(it) : { artist: it.artist, track: it.track, title: it.title, name: it.name, available: false };
    e.available = it.available;
    const badges = [];
    if (it.local_file) badges.push({ text: 'Imported', cls: 'ok' });
    else if (it.kept_path) badges.push({ text: 'Kept', cls: 'ok' });
    else if (it.verified_on_host || it.own_source || it.local_import) badges.push({ text: it.local_import ? 'Private' : 'On host', cls: 'ok' });
    const label = libTab === 'albums' ? '' : it.album;
    const status = it.available && it.local_file && !it.elsewhere ? '' : statusOf(it);
    return trackRow(e, { from: 'Library', number: libTab === 'albums' ? it.track_number : 0,
      noArt: libTab === 'albums', album: label, sub: status, badges, menu: extraMenu,
      goneText: statusOf(it) + '. Remove it or keep it for its labels.' });
  }
  function filtered(list) {
    const needle = $('library-filter').value.trim().toLocaleLowerCase();
    return list.filter(it => includedOnHost(it) && [it.name, it.title, it.album].some(x => (x || '').toLocaleLowerCase().includes(needle)));
  }
  function collectionButtons(kind, entries, from) {
    const play = button('Play', 'primary small', () => playCollection(entries, from)); play.prepend(svg('i-play', 16));
    const shuf = button('Shuffle', 'tinted small', () => playCollection(shuffleArray(entries.slice()), from)); shuf.prepend(svg('i-shuffle', 16));
    const queue = button('Queue ' + kind, 'plain small', () => queueAdd(entries, false));
    queue.prepend(svg('i-queue', 17));
    if (kind === 'album') {
      play.setAttribute('aria-label', 'Play album ' + from);
      shuf.setAttribute('aria-label', 'Shuffle album ' + from);
    }
    for (const b of [play, shuf, queue]) b.disabled = !entries.length;
    return [play, shuf, queue];
  }
  // Who an album in the library is by: a compilation's album artist ("Various Artists"), else
  // the song's artist. Saved files group by that and the album name; songs from two publishers
  // with the same display name and album label stay separate.
  function albumBy(it) { return it.album_artist || it.name || ''; }
  function albumKey(it) { return JSON.stringify([it.local_file ? '' : it.artist, albumBy(it).toLowerCase(), (it.album || '').toLowerCase()]); }

  function renderLibrary() {
    $('host-label').textContent = 'On ' + savedOn() + ' only';
    const box = $('library-list'), pl = $('library-playlists'), note = $('library-note');
    box.replaceChildren(); pl.replaceChildren(); note.textContent = '';
    const collections = $('collections'); collections.replaceChildren();
    if (libTab === 'saved' && !$('library-filter').value) {
      for (const [id, label, items] of [
        ['liked','Liked tracks', savedTracks.filter(it => it.liked)],
        ['artists','Artists',[...(ytFollowCache.artists || []), ...followCache]],
        ['playlists','Playlists',savedPlaylists],['uploads','From YouTube',savedTracks.filter(it => it.upload)],['albums','Albums',Array.from(new Map(savedTracks.filter(it => it.album).map(it => [albumKey(it),it])).values())],['downloads',state.listener ? 'On My Anchor' : 'On this device',savedTracks.filter(heldHere)]].filter(([id, , items]) => id !== 'uploads' || items.length)) {
        const b = el('button','collection'); b.dataset.shortcut = id;
        const text = el('span','txt'); text.append(el('strong',null,label),el('small',null,items.length + ' ' + (['artists','albums','playlists'].includes(id) ? id : 'tracks').replace(/s$/,items.length===1?'':'s')));
        b.append(text);
        const covers = el('span','covers');
        if (id === 'artists') {
          for (const f of items.slice(0,2)) covers.append(artBox(f.thumb ? ytImg(f.thumb) : artURL(f.artist,f.catalog?.artwork),'sm'));
        }
        const artwork = id === 'playlists' ? items.slice(0,2).map(p => p.tracks?.[0]).map(r => r && savedTracks.find(it => it.artist===r.artist && it.track===r.track)) : items;
        for (const it of artwork.filter(i => i?.track_record).slice(0,id==='liked'?3:2)) {
          const e = entryFromLib(it); covers.append(artBox(artURL(e.artist,e.artwork),'sm'));
        }
        if (!covers.children.length) covers.append(svg(({playlists:'i-queue',albums:'i-library',artists:'i-people',downloads:'i-download'})[id] || 'i-note',26));
        b.append(covers); collections.append(b);
      }
    }
    if (!state.listener) $('get-music').hidden = libTab !== 'downloads';
    $('stats').hidden = libTab !== 'stats';
    if (libTab === 'stats') { $('library-controls').hidden = true; $('library-export').hidden = true; renderStats(); return; }
    if (!state.listener && libTab === 'downloads') act('ares.library_folder').then((f) => { $('incoming-path').textContent = 'Library folder: ' + f.dir + ' · incoming: ' + f.incoming; }).catch(() => {});
    $('library-tabs').querySelector('[data-lib="uploads"]').hidden = !savedTracks.some(it => it.upload) && libTab !== 'uploads';
    const listTab = ['saved', 'liked', 'downloads', 'uploads'].includes(libTab);
    $('library-controls').hidden = !listTab && libTab !== 'albums';
    $('library-sort').parentElement.hidden = libTab !== 'saved';
    $('library-export').hidden = libTab !== 'saved' && libTab !== 'albums';
    if (libTab === 'saved' || libTab === 'liked' || libTab === 'downloads' || libTab === 'uploads') {
      let list = filtered(savedTracks);
      if (libTab === 'uploads') {
        list = list.filter(it => it.upload);
        note.textContent = 'Uploads you played from the YouTube pill in Search, saved under their own names. Rename one from its menu.';
      }
      if (libTab === 'liked') {
        list = list.filter(it => it.liked).sort((a, b) => (b.liked_at || '').localeCompare(a.liked_at || ''));
        note.textContent = 'Liking a track saves it privately on ' + savedOn() + '.';
      }
      if (libTab === 'downloads') {
        list = list.filter(heldHere);
        note.textContent = state.listener
          ? 'Streaming from My Anchor.' + (window.AresNative?.downloadAlbum
            ? ' For offline listening, open a saved album and choose Download to this phone.'
            : ' Keep My Anchor connected to play these tracks.')
          : 'Files and verified copies on this device. Cached copies can expire.';
      }
      const order = $('library-sort').value;
      if (libTab === 'saved' && order !== 'recent') list.sort((a, b) => {
        const k = order === 'artist' ? 'name' : 'title';
        return (a[k] || '').localeCompare(b[k] || '') || (a.title || '').localeCompare(b.title || '');
      });
      const entries = list.map(playableEntry).filter(Boolean);
      const from = { saved: 'Saved tracks', liked: 'Liked tracks', downloads: 'Downloads' }[libTab];
      if (list.length) { const head = el('div', 'row-actions'); head.append(...collectionButtons('all', entries, from)); box.append(head); }
      if (!list.length) box.append(el('p', 'empty-note', savedTracks.length && libTab !== 'downloads' ? 'Nothing here matches.' :
        libTab === 'liked' ? 'Tap the heart on any track to like it.' : libTab === 'downloads' ? 'Tracks you play, import or download show up here.' : 'Saved tracks show up here.'));
      for (const it of list) box.append(libRow(it));
      return;
    }
    if (libTab === 'albums') {
      note.textContent = 'Albums use your saved labels. Edits stay private.';
      const list = filtered(savedTracks).sort((a, b) => albumBy(a).localeCompare(albumBy(b)) || (a.album || '').localeCompare(b.album || '') ||
        (a.track_number || 1000) - (b.track_number || 1000) || a.track.localeCompare(b.track));
      const groups = new Map(), albums = new Map();
      for (const it of savedTracks) {
        const key = albumKey(it);
        if (!albums.has(key)) albums.set(key, []);
        albums.get(key).push(it);
      }
      for (const it of list) {
        const k = albumKey(it);
        if (!groups.has(k)) groups.set(k, []);
        groups.get(k).push(it);
      }
      if (!groups.size) box.append(el('p', 'empty-note', 'Saved tracks show up here.'));
      for (const items of groups.values()) {
        const first = items[0];
        const g = el('section', 'library-group');
        const head = el('div', 'album-head');
        head.tabIndex = -1; head.dataset.album = albumKey(first);
        head.setAttribute('role', 'group'); head.setAttribute('aria-label', first.album || 'Unfiled');
        head.append(artBox(first.track_record ? artURL(first.artist, first.track_record.artwork) : '', 'md'));
        const t = el('div', 'txt'); t.append(el('h2', null, first.album || 'Unfiled'), el('div', 't2', albumBy(first) + ' · ' + items.length + (items.length === 1 ? ' track' : ' tracks')));
        head.append(t);
        const entries = items.map(playableEntry).filter(Boolean);
        if (first.album) {
          const acts = el('div', 'row-actions');
          acts.append(...collectionButtons('album', entries, first.album));
          const all = albums.get(albumKey(first));
          if (all.every(it => it.available && it.local_file && !it.elsewhere)) {
            t.querySelector('.t2').append(' · Saved on ' + savedOn());
            const offline = offlineButton(all.map(entryFromLib));
            if (offline) acts.append(offline);
          }
          t.append(acts);
        }
        g.append(head);
        for (const it of items) g.append(libRow(it));
        box.append(g);
      }
      return;
    }
    if (libTab === 'artists') {
      const grid = el('div', 'artist-grid');
      for (const a of ytFollowCache.artists || []) grid.append(ytArtistTile(a));
      const peers = el('div');
      renderArtistGrid(peers, followCache, '');
      if (followCache.length) grid.append(...peers.childNodes);
      if (!grid.children.length) grid.append(el('p', 'empty-note', 'Artists you follow show up here. Tap Follow on any artist’s page.'));
      box.append(grid);
      return;
    }
    if (libTab === 'history') {
      const h = historyCache || { enabled: true, tracks: [] };
      const ctl = el('div', 'row-actions history-ctl');
      const sw = el('label', 'switch'); const cb = el('input'); cb.type = 'checkbox'; cb.setAttribute('role', 'switch'); cb.checked = h.enabled; cb.id = 'history-on';
      sw.append(cb, document.createTextNode(' Keep listening history on this host'));
      cb.addEventListener('change', guard(async () => {
        if (!cb.checked && !confirm('Turn off listening history? This erases it.')) { cb.checked = true; return; }
        await act('ares.history_set', { enabled: cb.checked }); P.historyEnabled = cb.checked;
        await loadHistory(); renderLibrary();
      }));
      const clear = button('Clear history', 'plain', async () => {
        if (!confirm('Clear listening history on this host?')) return;
        await act('ares.history_set', { enabled: true, clear: true }); await loadHistory(); renderLibrary(); toast('History cleared');
      });
      clear.disabled = !h.tracks.length;
      ctl.append(sw, clear); box.append(ctl);
      note.textContent = 'Recently played, newest first. Open Saved for your full collection.';
      if (!h.enabled) { box.append(el('p', 'empty-note', 'Listening history is off.')); return; }
      if (!h.tracks.length) box.append(el('p', 'empty-note', 'Tracks you play show up here.'));
      let day = '';
      for (const v of h.tracks) {
        const d = new Date(v.played).toLocaleDateString(undefined, { weekday: 'long', month: 'short', day: 'numeric' });
        if (d !== day) { day = d; box.append(el('h3', 'day', d)); }
        const e = entryFromView(v);
        box.append(trackRow(e, { from: 'History', sub: new Date(v.played).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }) }));
      }
      return;
    }
    if (libTab === 'playlists') renderPlaylists();
  }

  // ---------- Stats: your listening ----------
  let statsPeriod = 'month', statsSerial = 0;
  const tzOffset = () => -new Date().getTimezoneOffset();
  const num = (v) => Number(v || 0).toLocaleString(undefined, { maximumFractionDigits: 1 });
  function section(title, sub) { const s = el('section'); s.append(el('h2', null, title)); if (sub) s.append(el('p', 'sub', sub)); return s; }
  async function renderStats() {
    const box = $('stats');
    const serial = ++statsSerial;
    const head = el('div', 'chips periods'); head.setAttribute('role', 'group'); head.setAttribute('aria-label', 'Period');
    for (const [k, label] of [['week', 'Last 7 days'], ['month', 'Last 30 days'], ['year', 'Last year'], ['all', 'All time']]) {
      const b = el('button', null, label); b.type = 'button'; b.dataset.period = k; b.setAttribute('aria-pressed', String(k === statsPeriod));
      b.addEventListener('click', () => { statsPeriod = k; renderStats(); });
      head.append(b);
    }
    let s;
    try { s = await act('ares.stats', { period: statsPeriod, tz_offset_min: tzOffset() }); } catch (e) { box.replaceChildren(head, el('p', 'hint', e.message)); return; }
    if (serial !== statsSerial) return;
    const parts = [head];
    if (s.private_until) parts.push(el('p', 'private-banner', 'Private session until ' + new Date(s.private_until).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }) + '. Nothing you play now is counted.'));
    const hero = el('div', 'stats-hero');
    hero.append(el('div', 'big', num(s.minutes)), el('div', 'unit', 'minutes listened'));
    if (s.headline) hero.append(el('div', 'headline', s.headline));
    if (s.note) hero.append(el('p', 'hint', s.note));
    parts.push(hero);
    const grid = el('div', 'stat-grid');
    for (const [n, l] of [[s.plays, 'plays'], [s.tracks_played, 'tracks'], [s.artists_played, 'artists'], [s.days_listened, 'days listened'], [s.streak_days, 'day streak']]) {
      const c = el('div', 'cell'); c.append(el('div', 'n', num(n)), el('div', 'l', l)); grid.append(c);
    }
    parts.push(grid);
    if (s.top_tracks.length) {
      const sec = section('Top tracks', 'By plays: a listen counts after 30 seconds or half the track.');
      s.top_tracks.forEach((v, i) => {
        const r = el('div', 'rank'); r.append(el('span', 'num', String(i + 1)));
        const e = entryFromView(v);
        r.append(trackRow(e, { from: 'Top tracks', sub: v.plays + (v.plays === 1 ? ' play' : ' plays') + ' · ' + num(v.minutes) + ' min' }));
        sec.append(r);
      });
      const entries = s.top_tracks.filter(v => v.available).map(entryFromView);
      const acts = el('div', 'row-actions'); acts.append(...collectionButtons('all', entries, 'Top tracks')); sec.append(acts);
      parts.push(sec);
    }
    if (s.top_artists.length) {
      const sec = section('Top artists');
      s.top_artists.forEach((a, i) => {
        const r = el('div', 'rank'); r.append(el('span', 'num', String(i + 1)));
        const it = el('div', 'item'); const txt = el('div', 'txt');
        txt.append(el('div', 't1', a.name || 'Unknown artist'), el('div', 't2', a.plays + (a.plays === 1 ? ' play' : ' plays') + ' · ' + num(a.minutes) + ' min' + (a.local ? ' · imported files' : '')));
        it.append(artBox(a.local ? '' : artURL(a.artist, a.artwork), 'sm'), txt);
        if (!a.local) it.append(button('Open', 'ghost small', () => openArtist(a.artist)));
        r.append(it); sec.append(r);
      });
      parts.push(sec);
    }
    const clock = s.clock || [];
    const max = Math.max(...clock, 0);
    const csec = section('Listening o’clock', max ? 'You listen most at ' + s.listening_oclock + '.' : 'Play something to see when you listen most.');
    const bars = el('div', 'bars hours'); bars.setAttribute('role', 'img');
    bars.setAttribute('aria-label', 'Minutes listened by hour of the day' + (max ? ', most at ' + s.listening_oclock : ''));
    clock.forEach((m, h) => { const i = el('i'); i.style.height = (max ? Math.max(2, 100 * m / max) : 2) + '%'; if (h === s.peak_hour) i.className = 'peak'; i.title = h + ':00 · ' + num(m) + ' min'; bars.append(i); });
    const hl = el('div', 'bar-labels hours'); for (const t of ['12 AM', '6 AM', '12 PM', '6 PM']) hl.append(el('span', null, t));
    csec.append(bars, hl);
    const wk = s.weekdays || [];
    const wmax = Math.max(...wk, 0);
    if (wmax) {
      const days = el('div', 'bars days'); days.setAttribute('role', 'img'); days.setAttribute('aria-label', 'Minutes listened by weekday');
      const names = [...Array(7)].map((_, d) => new Date(2024, 0, 7 + d).toLocaleDateString(undefined, { weekday: 'short' }));
      wk.forEach((m, d) => { const i = el('i'); i.style.height = Math.max(2, 100 * m / wmax) + '%'; i.title = names[d] + ' · ' + num(m) + ' min'; days.append(i); });
      const dl = el('div', 'bar-labels days'); for (const n of names) dl.append(el('span', null, n));
      csec.append(el('p', 'sub', 'By day of the week'), days, dl);
    }
    if (s.clock_since) csec.append(el('p', 'hint', 'The clock covers plays since ' + new Date(s.clock_since).toLocaleDateString() + '.'));
    parts.push(csec);
    if (s.traits.length) {
      const sec = section('Your music fingerprint', 'Worked out on this host from what you played. Ares catalogs carry no genre or mood, so it uses plays, times, formats, follows and credits.');
      for (const t of s.traits) {
        const d = el('div', 'trait'); const row = el('div', 'row');
        row.append(el('span', null, t.label), el('span', null, Math.round(t.value * 100) + '%'));
        const m = el('div', 'meter'); m.setAttribute('role', 'meter'); m.setAttribute('aria-label', t.label); m.setAttribute('aria-valuemin', '0'); m.setAttribute('aria-valuemax', '100'); m.setAttribute('aria-valuenow', String(Math.round(t.value * 100)));
        const i = el('i'); i.style.width = Math.round(t.value * 100) + '%'; m.append(i);
        d.append(row, m, el('div', 'note', t.note)); sec.append(d);
      }
      if (s.genres.length) {
        sec.append(el('p', 'sub', 'Genres, from the GENRE tags in files on this host'));
        const c = el('div', 'chips static'); for (const g of s.genres) c.append(el('span', null, g.name + ' ' + Math.round(g.share * 100) + '%')); sec.append(c);
      }
      if (s.credits.length) {
        sec.append(el('p', 'sub', 'People credited on what you play'));
        const c = el('div', 'chips static'); for (const p of s.credits) c.append(el('span', null, p.name + (p.role ? ' (' + p.role + ')' : ''))); sec.append(c);
      }
      parts.push(sec);
    }
    const msec = section('Make a playlist', 'Saved privately on this host. Tracks it picks are saved to your Library. Your agent can do the same through Sol.');
    const acts = el('div', 'row-actions');
    for (const [kind, label] of [['on_repeat', 'On repeat'], ['mix', 'Your mix'], ['discover', 'Discover'], ['forgotten', 'Forgotten favourites']]) {
      acts.append(button(label, 'tinted small', async () => {
        const r = await act('ares.playlist_make', { kind });
        toast('Saved “' + r.playlist.name + '” with ' + r.playlist.tracks.length + (r.playlist.tracks.length === 1 ? ' track' : ' tracks'));
        await loadLibrary();
      }));
    }
    msec.append(acts); parts.push(msec);
    const c = s.counts || {};
    const lib = el('div', 'stat-grid');
    for (const [n, l] of [[c.followed, 'following'], [c.saved, 'saved'], [c.liked, 'liked'], [c.kept, 'kept'], [c.imported, 'imported'], [c.playlists, 'playlists'], [c.plays_all_time, 'plays, all time']]) {
      const cell = el('div', 'cell'); cell.append(el('div', 'n', num(n)), el('div', 'l', l)); lib.append(cell);
    }
    const lsec = section('Your library'); lsec.append(lib); parts.push(lsec);
    parts.push(el('p', 'hint', 'Stats stay on this host. Turning off listening history erases them, and a private session pauses them.'));
    box.replaceChildren(...parts);
  }

  function renderPlaylists() {
    const box = $('library-playlists');
    box.replaceChildren();
    const lists = savedPlaylists;
    if (!lists.length) box.append(el('p', 'empty-note', 'Make a playlist from Up next, or use Add to playlist on any saved track.'));
    const byTrack = new Map(savedTracks.filter(it => it.available && it.track_record && includedOnHost(it)).map(t => [tkey(t.artist, t.track), t]));
    for (const p of lists) {
      const row = el('div', 'playlist-row');
      const entries = p.tracks.flatMap(ref => { const t = byTrack.get(tkey(ref.artist, ref.track)); return t ? [entryFromLib(t)] : []; });
      const first = entries[0];
      row.append(artBox(first ? songArt(first) : '', 'md'));
      const txt = el('div', 'txt');
      txt.append(el('strong', null, p.name), el('div', 't2', entries.length === p.tracks.length ? entries.length + (entries.length === 1 ? ' track' : ' tracks') : entries.length + ' of ' + p.tracks.length + ' playable'));
      const acts = el('div', 'row-actions');
      acts.append(...collectionButtons('playlist', entries, p.name));
      txt.append(acts);
      row.append(txt);
      const more = iconButton('i-more', 'More for ' + p.name, () => openMenu(more, p.name, [
        { label: 'Edit playlist', fn: () => openPlaylistEditor(p) },
        { label: 'Delete playlist', icon: 'i-x', fn: async () => {
          if (!confirm('Delete this playlist? Your saved tracks stay.')) return;
          await act('ares.playlist_remove', { id: p.id }); await loadPlaylists(); renderLibrary();
        } },
      ]));
      row.append(more);
      box.append(row);
    }
  }
  $('library-filter').addEventListener('input', () => { delete $('library-filter').dataset.destination; renderLibrary(); });
  $('host-only').addEventListener('change', renderLibrary);
  $('library-sort').addEventListener('change', renderLibrary);


  // Studio.
  async function loadStudio() {
    state = await api('/api/state'); applyAppearance(state.appearance);
    const c = state.creator;
    if ($('studio-imports').open) refreshGetMusic();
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
    const prev = button('Preview', 'ghost', () => playNow({ artist: me, track: t.id, title: t.title, name: 'Studio preview', artwork: t.artwork || null,
      draftHash: t.media.hash, durationMs: t.duration_ms || 0 }, 'Studio preview'));
    const library = button('Add to private Library', 'plain', async () => {
      const item = await act('ares.library_import_local', { track: t.id });
      toast('Added privately; not published');
      const tags = t.tag_suggestions;
      if (tags && tags.album && !item.album) editLabels(item, tags);
    });
    head.append(title, vis, prev, library);
    const grid = el('div', 'grid');
    const mk = (lab, val) => { const l = el('label', null, lab); const i = el('input'); i.value = val || ''; l.append(i); grid.append(l); return i; };
    const ti = mk('Title', t.title);
    const tags = t.tag_suggestions;
    if (tags) {
      const summary = [tags.title, tags.artist, tags.album, tags.track_number ? 'Track ' + tags.track_number : ''].filter(Boolean);
      const hint = el('p', 'hint', 'File tags (unverified): ' + summary.join(' · '));
      if (tags.title) hint.append(document.createTextNode(' '), button('Use suggested title', 'ghost', () => { ti.value = tags.title; }));
      grid.append(hint);
    }
    const cr = mk('Credits (Name: role, Name: role)', (t.credits || []).map((c) => c.name + ': ' + c.role).join(', '));
    const ri = mk(t.acquired ? 'Redistribution permission (required to publish this import)' : 'Rights', t.rights);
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
    box.append(head, el('p','hint',qualityLabel(t.quality)), grid, sw, row);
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


  // ---------- Add music: kept copies, imports, torrents, downloader, search source ----------
  let folderInfo = null, fetchTimer = null;
  function stopFetchPoll() { clearTimeout(fetchTimer); fetchTimer = null; }
  function fetchNote() {
    const f = folderInfo || {};
    const parts = [];
    if (!f.downloader) parts.push('Use a Linux x86-64 glibc host for bundled audio imports.');

    if (!f.torrents_on) parts.push('Torrent lists are off (Settings → Library and downloads).');
    return parts.join(' ');
  }
  async function refreshGetMusic() {
    stopFetchPoll();
    let jobs = [], tor = { torrents: [], enabled: false };
    try {
      [folderInfo, jobs, tor] = await Promise.all([act('ares.library_folder'), act('ares.downloads'), act('ares.torrents')]);
    } catch (e) { $('fetch-note').textContent = e.message; return; }
    $('dl-form').hidden = !folderInfo.downloader;

    $('magnet-add').disabled = !folderInfo.torrents_on;
    $('magnet-note').textContent = folderInfo.torrents_on ? '' : 'Set up Transmission in Settings first.';
    $('fetch-note').textContent = fetchNote();
    const box = $('fetch-jobs'); box.replaceChildren();
    let busy = false;
    let draftCount = 0;
    for (const j of jobs.slice(0, 50)) {
      const moving = ['queued', 'running', 'cancelling'].includes(j.state);
      busy = busy || moving;
      const n = j.result ? j.result.imported.length : 0;
      draftCount += n;
      const labels = { queued: 'Queued', running: 'Downloading…', cancelling: 'Cancelling…', cancelled: 'Cancelled', done: n ? 'Added ' + n + ' private draft(s)' : 'No new drafts', failed: j.error || 'Import failed' };
      const row = jobRow(j.url, labels[j.state] || j.state, j.progress ?? null);
      const control = (action) => act('ares.download_control', { id: j.id, action }).then(refreshGetMusic);
      if (j.state === 'queued' || j.state === 'running') row.append(button('Cancel', 'plain small', () => control('cancel')));
      if (j.state === 'failed' || j.state === 'cancelled') row.append(button('Retry', 'plain small', () => control('retry')));
      box.append(row);
    }
    for (const t of (tor.torrents || []).slice().reverse()) {
      const moving = t.status > 0 && t.status !== 6;
      busy = busy || moving || t.status === 6;
      draftCount += t.imported || 0;
      const detail = t.error || (t.status === 6 ? 'Seeding' : t.done ? 'Added ' + t.imported + ' private draft(s)' : t.status === 0 ? 'Paused · ' + Math.round(t.progress * 100) + '%' : Math.round(t.progress * 100) + '% downloaded');
      const row = jobRow(t.name || 'Torrent', detail, t.progress ?? null);
      const control = async (action) => {await act('ares.torrent_control', { hash: t.hash, action }); await refreshGetMusic();};
      if (t.status > 0) row.append(button('Pause', 'plain small', () => control('pause')));
      else if (!t.done && t.progress < 1) row.append(button('Start', 'tinted small', () => control('start')));
      else if (t.done) row.append(button('Seed', 'plain small', () => {if (confirm('Share this torrent with peers from this host? Only seed files you have permission to redistribute.')) return control('seed');}));
      row.append(button('Forget', 'plain small', () => control('forget')));
      box.append(row);
    }
    if (tor.error) box.append(el('p', 'hint', tor.error));
    if (draftCount) box.append(button('Refresh Studio draft list', 'plain small', loadStudio));
    if (busy && tabNow === 'studio' && $('studio-imports').open) fetchTimer = setTimeout(refreshGetMusic, 3000);
  }
  $('studio-imports').addEventListener('toggle', () => {if ($('studio-imports').open) refreshGetMusic(); else stopFetchPoll();});
  function jobRow(title, sub, progress) {
    const row = el('div', 'item job'); const txt = el('div', 'txt');
    txt.append(el('div', 't1', title), el('div', 't2', sub));
    if (progress !== null && progress < 1) { const bar = el('div', 'bar'); const i = el('i'); i.style.width = Math.round(progress * 100) + '%'; bar.append(i); txt.append(bar); }
    row.append(txt);
    return row;
  }
  async function afterAdd(msg) {
    toast(msg);
    await loadLibraryData();
    renderLibrary();
  }
  async function addFiles(files) {
    let n = 0;
    for (const f of files) {
      const r = await api('/api/upload?kind=import&name=' + encodeURIComponent(f.name || 'audio'), { method: 'POST', body: f });
      n += (r.imported || []).length;
    }
    await afterAdd(n ? 'Library files added: ' + n : 'No new audio files');
  }
  $('torrent-files').addEventListener('change', guard(async (e) => {
    const files = [...e.target.files]; e.target.value = '';
    let n = 0;
    const failed = [];
    for (const f of files) {
      const r = /\.torrent$/i.test(f.name) ?
        await api('/api/upload?kind=torrent&name=' + encodeURIComponent(f.name), { method: 'POST', body:f }) :
        await act('ares.torrent_add', { list: await f.text() });
      n += (r.added || []).length;
      failed.push(...Object.values(r.failed || {}));
    }
    toast(n ? 'Staged paused: ' + n : (failed[0] || 'No valid torrents found'), !n);
    await refreshGetMusic();
  }));
  $('drop-input').addEventListener('change', guard(async (e) => { const files = [...e.target.files]; e.target.value = ''; if (files.length) await addFiles(files); }));
  for (const ev of ['dragenter', 'dragover']) $('drop').addEventListener(ev, (e) => { e.preventDefault(); $('drop').classList.add('over'); });
  for (const ev of ['dragleave', 'dragend']) $('drop').addEventListener(ev, () => $('drop').classList.remove('over'));
  $('drop').addEventListener('drop', guard(async (e) => {
    e.preventDefault(); $('drop').classList.remove('over');
    const files = [...(e.dataTransfer.files || [])];
    if (files.length) return addFiles(files);

  }));
  $('magnet-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault();
    const list = $('magnet-list').value;
    if (!list.trim()) return;
    const r = await act('ares.torrent_add', { list });
    const n = (r.added || []).length, failed = Object.values(r.failed || {});
    $('magnet-list').value = '';
    toast(n ? 'Staged paused: ' + n + (n === 1 ? ' torrent' : ' torrents') + (failed.length ? '; ' + failed[0] : '') : (failed[0] || 'No magnet links found'), !n);
    refreshGetMusic();
  }));
  async function startDownload(link) {
    await act('ares.download', { url: link });
    toast('Queued as a private draft');
    refreshGetMusic();
  }
  $('dl-form').addEventListener('submit', guard(async (e) => {
    e.preventDefault();
    const url = $('dl-url').value.trim(); if (!url) return;
    if (e.submitter?.value === 'direct') {await startDownload(url); return;}
    const box = $('link-review');
    box.replaceChildren(el('p', 'hint', 'Reviewing link…'));
    let r;
    try {r = await act('ares.download_preview', {url});}
    catch (err) {box.replaceChildren(el('p', 'hint', err.message));return;}
    box.replaceChildren(el('p', 'hint', 'Select the tracks to import as drafts. The preview shows up to 24 entries.'));
    const picks = [];
    for (const it of r.results) {
      const check = el('input'); check.type = 'checkbox';
      const caption = [it.title, it.artist, it.duration ? fmt(it.duration) : ''].filter(Boolean).join(' · ');
      const row = el('label', 'inline'); row.append(check, document.createTextNode(caption));
      box.append(row); picks.push({check, url:it.url});
    }
    box.append(button('Queue selected', 'tinted small', async () => {
      const urls = picks.filter(({check}) => check.checked).map(({url}) => url);
      if (!urls.length) throw new Error('Select at least one track.');
      await act('ares.download_batch', {urls}); box.replaceChildren(); await refreshGetMusic();
    }));
  }));
  $('import-incoming').addEventListener('click', guard(async () => {
    const r = await act('ares.library_import');
    const n = r.imported.length;
    await afterAdd(n ? 'Added ' + n + (n === 1 ? ' track' : ' tracks') : 'Nothing new in the incoming folder' + (r.skipped && r.skipped.length ? ' (' + r.skipped.length + ' skipped)' : ''));
  }));
  for (const id of ['open-guide', 's-guide']) $(id).addEventListener('click', () => $('guide').showModal());

  // Settings.
  // Settings' "Where your music lives": the Anchor or this device, and the devices that
  // share likes, playlists, history and the player.
  const ago = (t) => {
    const s = Math.max(0, (Date.now() - Date.parse(t)) / 1000);
    if (s < 90) return 'just now';
    if (s < 3600) return Math.round(s / 60) + ' min ago';
    if (s < 86400 * 2) return Math.round(s / 3600) + ' h ago';
    return new Date(t).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  };
  let homeInfo = null;
  // Home says plainly when this device's library isn't one library with the others, and
  // fixes what Ares can fix in one tap.
  async function checkOneLibrary() {
    if (state?.listener || !state?.in_sol) return;
    let st; try { st = await act('ares.sync_status'); } catch (_) { return; }
    const box = $('home-notice'), fix = $('home-notice-fix');
    box.hidden = true; fix.hidden = true;
    if (st.shared === false && st.fix_folder) {
      $('home-notice-text').textContent = 'This device’s songs aren’t in Sol Drive yet, so your other devices can’t see them.';
      fix.textContent = 'Share this library'; fix.hidden = false; box.hidden = false;
      fix.onclick = guard(async () => {
        fix.disabled = true; fix.textContent = 'Copying songs…';
        try { await act('ares.library_share'); toast('Your library is in Sol Drive now. Nothing was deleted.'); await loadLibraryData(); checkOneLibrary(); }
        finally { fix.disabled = false; }
      });
    } else if (st.alone) {
      $('home-notice-text').textContent = 'This is the only device in this Sol, so its library stays here. In Sol, add your other devices to this Sol (Devices, then Add a device) and they share one library.';
      box.hidden = false;
    }
  }

  async function renderMusicHome(phoneMode) {
    const native = !!(window.AresNative && typeof window.AresNative.chooseHost === 'function');
    const onAnchor = !!state.listener;
    let anchorName = state.about?.where || '';
    if (native && typeof window.AresNative.musicHome === 'function') {
      try { const h = JSON.parse(window.AresNative.musicHome()); if (h.name) anchorName = h.name; } catch (_) {}
    }
    $('s-home-device-line').textContent = native ? 'Music is stored on this phone. No Sol needed.' : 'Music is stored on this computer.';
    $('s-home-anchor').setAttribute('aria-pressed', String(onAnchor));
    $('s-home-device').setAttribute('aria-pressed', String(!onAnchor));
    $('s-home-anchor-state').textContent = onAnchor ? 'Playing from ' + (anchorName || 'your Anchor') : '';
    $('s-home-device-state').textContent = onAnchor ? '' : 'In use';
    const note = $('s-home-note'); note.hidden = true;
    $('s-home-anchor').disabled = false;
    const list = $('s-sync'); list.replaceChildren();
    $('s-share-lib').hidden = true; $('s-offload').hidden = true;
    let st = null;
    try { st = await act('ares.sync_status'); } catch (e) { $('s-sync-note').textContent = 'Couldn’t check: ' + e.message; return; }
    homeInfo = st;
    const a = st.anchor || {};
    if (!onAnchor && !native) {
      // On a computer: its own library, or the Anchor's through Sol.
      if (a.this_is_anchor) { $('s-home-anchor').disabled = true; $('s-home-anchor-state').textContent = 'This computer is your Anchor'; }
      else if (a.none || !a.sol) { $('s-home-anchor').disabled = true; note.hidden = false; note.textContent = a.sol ? 'You don’t have an Anchor yet. In Sol, make an always-on computer your Anchor, then come back here.' : 'Start Ares from Sol to play from your Anchor.'; }
      else if (a.error) { note.hidden = false; note.textContent = 'Can’t reach your Anchor: ' + a.error; }
      else if (a.name) $('s-home-anchor-state').textContent = a.name + (a.online ? '' : ' · offline');
    }
    if (onAnchor) {
      $('s-sync-note').textContent = st.shared ? 'Your Anchor shares its library with these devices through Sol Drive.' : 'Your Anchor’s library isn’t in Sol Drive yet, so other devices keep their own.';
    } else if (phoneMode && !window.AresNative.driveFolder()) {
      $('s-sync-note').textContent = 'Not shared yet. Choose Sol’s folder above, and your other devices get this phone’s songs, likes, playlists and history.';
    } else if (!st.shared) {
      $('s-sync-note').textContent = st.reason || 'This device keeps its library to itself.';
      if (st.fix_folder) { $('s-share-lib').hidden = false; }
    } else {
      // The phone keeps a private copy that it copies to and from Sol Drive: name Sol Drive.
      const where = phoneMode || !st.folder ? 'Sol Drive' : st.folder.includes('Sol Drive') ? st.folder.slice(st.folder.indexOf('Sol Drive')) : st.folder.split('/').slice(-2).join('/');
      $('s-sync-note').textContent = 'Likes, playlists, history and what you were playing are shared through ' + where + '.' + (st.last_sync ? ' Checked ' + ago(st.last_sync) + '.' : '');
    }
    $('s-offload').hidden = !(st.shared && state.in_sol && !onAnchor && !native && !(st.anchor && st.anchor.this_is_anchor));
    for (const d of st.devices || []) {
      const row = el('div', 'dev');
      const left = el('div', 'd1', d.name + (d.this ? ' (this device)' : ''));
      const right = el('div', 'd2', d.last_change ? 'Changed ' + ago(d.last_change) : d.seen ? 'Seen ' + ago(d.seen) : 'Nothing yet');
      if (d.version && state.about?.version && d.version !== state.about.version) {
        right.append(el('div', 'old', 'Ares ' + d.version + ' when it last synced'));
      }
      row.append(left, right); list.append(row);
    }
  }
  // The phone app and the Anchor's Ares on different versions, said plainly (APV, Dec 25: an
  // "update Ares" note after updating, which was the phone's old version from before).
  let versionsTold = false;
  function checkVersions() {
    const line = $('s-versions');
    let app = '';
    try { app = window.AresNative && typeof window.AresNative.appVersion === 'function' ? String(window.AresNative.appVersion() || '') : ''; } catch (_) {}
    const host = (state && state.about && state.about.version) || '';
    if (!app || !host || !state.listener || app === host) { line.hidden = true; return; }
    const msg = 'Your Anchor runs Ares ' + host + ' and this phone runs ' + app + '. ' + (vnewer(app, host) ? 'Update Ares on your Anchor in Sol, and they’ll match.' : 'Update Ares on this phone, and they’ll match.');
    line.textContent = msg; line.hidden = false;
    if (!versionsTold) { versionsTold = true; toast(msg); }
  }
  const vnewer = (a, b) => { const x = a.split('.').map(Number), y = b.split('.').map(Number); for (let i = 0; i < 3; i++) { if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) > (y[i] || 0); } return false; };
  $('s-home-device').addEventListener('click', async () => {
    if (!state.listener) return;
    await handoffForSwitch();
    if (window.AresNative?.chooseHost) { (window.AresNative.useDevice || window.AresNative.chooseHost).call(window.AresNative); return; }
    localStorage.setItem('ares-home', 'device'); location.href = '/__ares_back';
  });
  $('s-home-anchor').addEventListener('click', async () => {
    if (state.listener) return;
    if (window.AresNative?.chooseHost) { await handoffForSwitch(); (window.AresNative.useAnchor || window.AresNative.chooseHost).call(window.AresNative); return; }
    // Busy while Sol connects to the Anchor, and the reason beside the button if it can't
    // (APV, Dec 23: "the button ain't buttoning", with nothing shown).
    const btn = $('s-home-anchor'), line = $('s-home-anchor-state'), note = $('s-home-note');
    if (btn.getAttribute('aria-busy') === 'true') return;
    const was = line.textContent;
    btn.setAttribute('aria-busy', 'true'); line.textContent = 'Connecting to ' + (homeInfo?.anchor?.name || 'your Anchor') + '…'; note.hidden = true;
    try { await handoffForSwitch(); await openAnchor(true); }
    catch (e) { line.textContent = was; note.hidden = false; note.textContent = e.message; toast(e.message, true); }
    finally { btn.removeAttribute('aria-busy'); }
  });
  async function openAnchor(asked) {
    const back = location.origin + '/?home=device';
    const r = await act('ares.anchor_open', { back });
    localStorage.setItem('ares-home', 'anchor');
    if (asked) toast('Opening ' + (r.name || 'your Anchor') + '…');
    // Ares 0.1.48 and later answer "/": the Anchor's library on this same address. Only a
    // page on this origin is followed, never another address.
    const to = new URL(r.url || '/', location.href);
    location.href = to.origin === location.origin ? to.pathname + to.search : '/';
  }
  $('s-offload').addEventListener('click', () => openOffload([], ''));
  $('s-share-lib').addEventListener('click', guard(async () => {
    const n = (folderInfo && (folderInfo.kept + folderInfo.imported)) || 0;
    if (!confirm('Copy ' + n + (n === 1 ? ' song' : ' songs') + ' into ' + (homeInfo?.fix_folder || 'Sol Drive') + ' and use it from now on? Every song is checked after copying. Nothing is deleted.')) return;
    toast('Copying your library into Sol Drive…');
    await act('ares.library_share');
    toast('Your library is now shared through Sol Drive');
    loadSettings();
  }));
  // Page times begin at the tap. Keep the helper's clock separate, since
  // prefetch can start before the tap and lookup can finish afterwards.
  let startRows = [], startRequest = 0;
  const durationText = ms => ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(2) + ' s';
  const milestones = [
    ['spawn_ms', 'Process launched'], ['helper_ms', 'Helper responded'],
    ['format_ms', 'Format selected'], ['transfer_ms', 'Transfer requested'],
    ['bytes_ms', 'First file bytes'], ['complete_ms', 'Download finished'],
    ['imported_ms', 'Library saved']
  ];
  function startParts(r) {
    const where = r.through === 'anchor' ? 'My Anchor' : 'this device';
    const status = r.saved ? 'Saved' : r.download?.failed ? 'Save failed' : r.download?.imported_ms ? 'New save' : 'Saving';
    const parts = [status + ' on ' + where];
    if (r.ahead) parts.push('opening prepared');
    if (r.find_ms) parts.push('found in ' + durationText(r.find_ms));
    if (r.ready_ms) parts.push('stream selected at ' + durationText(r.ready_ms));
    if (!r.saved && !r.download && r.ytdlp_ms) parts.push('yt-dlp ' + durationText(r.ytdlp_ms));
    if (r.nudged) parts.push('restarted after loading');
    return parts;
  }
  function downloadDetails(d) {
    const details = el('details'), dl = el('dl');
    details.append(el('summary', null, 'Download timing'));
    if (d.join_ms) details.append(el('p', 'hint', 'Wait for the earlier lookup before launch · ' + durationText(d.join_ms)));
    const info = ['Time from helper start'];
    if (d.attempt > 1) info.push('attempt ' + Number(d.attempt));
    if (d.reused) info.push('reused lookup');
    details.append(el('p', 'hint', info.join(' · ')), dl);
    for (const [key, name] of milestones) {
      if (d[key]) dl.append(el('dt', null, name), el('dd', null, durationText(d[key])));
    }
    if (!d.imported_ms && !d.failed) details.append(el('p', 'hint', 'Refresh after the save finishes to see the final times.'));
    return details;
  }
  async function showStartTimes() {
    const request = ++startRequest;
    const list = $('s-start-list');
    let rows;
    try { rows = await act('ares.start_times'); } catch (_) {}
    if (request !== startRequest || !$('s-starts').open) return;
    startRows = rows || [];
    for (const id of ['s-start-copy', 's-start-latest', 's-start-privacy']) $(id).hidden = !startRows.length;
    list.replaceChildren(...(startRows.length ? startRows.map(r => {
      const li = el('li');
      li.append(el('strong', null, durationText(r.sound_ms)), el('span', null, r.title), el('span', 'hint', startParts(r).join(' · ')));
      if (!r.saved && r.download) li.append(downloadDetails(r.download));
      return li;
    }) : [el('li', 'hint', rows ? 'Play a song, then look here.' : 'Couldn’t load timings. Try Refresh.')]));
  }
  $('s-starts').addEventListener('toggle', () => { if ($('s-starts').open) showStartTimes(); });
  $('s-start-refresh').addEventListener('click', showStartTimes);
  // Copy only known numeric fields and flags. Never include the title,
  // track ID, clock time, raw console output or a URL from either node.
  function timingText(r) {
    const d = !r.saved && r.download;
    const lines = ['Ares · ' + (r.through === 'anchor' ? 'My Anchor' : 'This device') + (r.saved ? ' · saved' : ' · new')];
    const add = (name, v) => { if (Number.isFinite(v)) lines.push(name + ' ' + v + ' ms'); };
    lines.push('From tap');
    add('Found', r.find_ms);
    add('Stream selected', r.ready_ms);
    add('Player started', r.sound_ms);
    if (r.ahead) lines.push('Opening prepared');
    if (r.nudged) lines.push('Restarted after loading');
    if (d) {
      add('Wait before launch', d.join_ms);
      lines.push('From helper start · attempt ' + Number(d.attempt));
      if (d.reused) lines.push('Lookup reused');
      for (const [key, name] of milestones) add(name, d[key]);
      if (d.failed) lines.push('Save failed');
    } else if (!r.saved) add('yt-dlp', r.ytdlp_ms);
    return lines.join('\n');
  }
  $('s-start-latest').addEventListener('click', () => {
    if (startRows.length) copyStartText(timingText(startRows[0]));
  });
  $('s-start-copy').addEventListener('click', async () => {
    const about = (state && state.about) || {};
    let app = '';
    try { app = window.AresNative?.appVersion ? window.AresNative.appVersion() : ''; } catch (_) {}
    const when = (t) => new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit' });
    let lk = null;
    try { lk = await act('ares.lookups'); } catch (_) {}
    const lines = ['Ares ' + (about.version || '?') + (app ? ', phone app ' + app : '') + (lk && lk.cores ? ', host with ' + lk.cores + (lk.cores === 1 ? ' core' : ' cores') + (lk.js ? ' and ' + lk.js + ' for YouTube\'s challenges' : '') : '') + ' · playback start times']
      .concat(startRows.map(r => when(r.at) + '  ' + (r.sound_ms / 1000).toFixed(1) + ' s  ' + r.title + '  (' + startParts(r).join(', ') + ')\n' + timingText(r)));
    // yt-dlp's last lookups, each step with its time from the start (where the seconds go).
    for (const l of (lk && lk.lookups) || []) {
      lines.push('', when(l.at) + '  yt-dlp ' + l.kind + ': ' + (l.title || l.video) + ', ' + (l.ms / 1000).toFixed(1) + ' s' + (l.head_ms ? ', opening seconds ' + (l.head_ms / 1000).toFixed(1) + ' s' : '') + (l.error ? ', ' + l.error : ''));
      for (const st of l.steps || []) lines.push('   ' + st);
    }
    copyStartText(lines.join('\n'));
  });
  async function copyStartText(text) {
    let done = false;
    try { await navigator.clipboard.writeText(text); done = true; } catch (_) {}
    if (!done) {
      const t = el('textarea'); t.value = text; t.readOnly = true; $('settings').append(t); t.select();
      try { done = document.execCommand('copy'); } catch (_) {}
      t.remove();
    }
    toast(done ? 'Copied. Paste it in a message.' : 'Couldn’t copy here. Long-press the list to select it instead.');
  }
  async function loadSettings() {
    state = await api('/api/state'); applyAppearance(state.appearance);
    if ($('s-starts').open) showStartTimes();
    const c = state.config;
    // Which Ares this page talks to: this phone's own, or the computer's it is connected to.
    const about = state.about || {};
    $('s-about').textContent = about.version ? 'Ares ' + about.version + ', running on ' + (about.where || 'this computer') + '.' : '';
    checkVersions();
    act('ares.catalog_status').then((c) => {
      const line = $('s-catalog');
      line.hidden = !(c && c.artists);
      if (c && c.artists) line.textContent = 'Music catalog: whole discographies for ' + c.artists.toLocaleString() + ' artists on this Anchor (' + c.mb + ' MB), updated ' + new Date(c.updated).toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + '.';
    }).catch(() => { $('s-catalog').hidden = true; });
    const phoneMode = !!(window.AresNative && typeof window.AresNative.phoneMode === 'function' && window.AresNative.phoneMode());
    $('choose-host').hidden = true;
    $('phone-drive').hidden = !phoneMode;
    $('s-anchor').hidden = !state.in_sol || phoneMode || !!state.listener;
    if (phoneMode) $('phone-drive-name').textContent = window.AresNative.driveFolder() || 'No folder chosen';
    renderMusicHome(phoneMode);
    if (state.listener) {
      $('studio')?.remove();
      for (const b of document.querySelectorAll('[data-tab="studio"]')) b.remove();
    }
    for (const id of ['host-settings','network','s-artist','start-hosting']) $(id).hidden = !!state.listener;
    if (state.listener) $('get-music')?.remove();
    for (const b of $('mode').children) b.setAttribute('aria-pressed', String(b.dataset.mode === c.mode));
    $('s-discovery').checked = c.discovery;
    $('s-cf').value = c.crossfade_s || 0; describeFade();
    $('s-gapless').checked = c.gapless; $('s-normalize').checked = c.normalize; $('s-autoplay').checked = c.autoplay; $('s-covers').checked = !c.no_covers;
    $('s-private').checked = isPrivate();
    act('ares.lyrics_lrclib', {}).then((r) => { $('s-lrclib').checked = !!r.on; }).catch(() => {});
    $('s-private-note').textContent = isPrivate() ? 'On until ' + new Date(P.privateUntil).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }) + '. Nothing you play is added to history or stats.' : 'For six hours, nothing you play is added to history or stats.';
    applyVolume();
    $('s-keep').checked = c.keep_played;
    for (const b of $('s-format').children) b.setAttribute('aria-pressed', String(b.dataset.format === (c.keep_format || 'any')));
    $('s-torrents').hidden = $('s-fetchers').hidden = !['creator','both'].includes(c.mode);
    $('s-trpc').value = c.torrent_rpc || ''; $('s-tuser').value = c.torrent_user || '';
    $('s-tpass').value = ''; $('s-tpass').placeholder = c.torrent_pass_set ? 'Saved (type to change)' : '';
    try {
      if (!state.listener) {
      folderInfo = await act('ares.library_folder');
      const songs = folderInfo.kept + folderInfo.imported;
      $('s-folder').textContent = songs + (songs === 1 ? ' song' : ' songs') + ' saved in ' + folderInfo.dir;
      const fs = $('s-fetch-status'); fs.replaceChildren();
      for (const [label, val, extra] of [['Downloader', folderInfo.downloader, '']]) {
        const row = el('div', 'item'); const txt = el('div', 'txt');
        txt.append(el('div', 't1', label), el('div', 't2', val ? [val, extra].filter(Boolean).join(' · ') : 'Not set up'));
        row.append(txt); fs.append(row);
      }
      }
    } catch (_) { /* older hosts */ }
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
    for (const b of document.querySelectorAll('[data-tab="studio"]')) b.hidden = true; // opened from Settings > Advanced
    if ($('s-open-studio')) { $('s-open-studio').hidden = !studioOn() || !!state.listener; $('start-hosting').hidden = studioOn() || !!state.listener; }
    me = state.status.artist;
    $('discover-hint').textContent = c.discovery ? '' : 'Searching this library and followed artists only.';
    $('search-form').hidden = false;
  }
  for (const id of ['open-settings', 'open-settings-top']) $(id).addEventListener('click', guard(async () => { await loadSettings(); $('settings').showModal(); }));
  $('mode').addEventListener('click', guard(async (e) => { const b = e.target.closest('button'); if (!b) return; await act('ares.set', { mode: b.dataset.mode }); await loadSettings(); }));
  $('s-discovery').addEventListener('change', guard(async (e) => { await act('ares.set', { discovery: e.target.checked }); await loadSettings(); }));
  $('s-index-add').addEventListener('submit', guard(async (e) => { e.preventDefault(); const u = $('s-index-url').value.trim(); if (!u) return; await act('ares.index_add', { url: u }); $('s-index-url').value = ''; loadSettings(); }));
  $('s-index-none').addEventListener('click', guard(async () => { await act('ares.index_remove', { url: 'all' }); loadSettings(); }));
  $('s-index-defaults').addEventListener('click', guard(async () => { await act('ares.index_defaults'); loadSettings(); }));
  function describeFade() {
    const v = Number($('s-cf').value);
    $('s-cf-out').textContent = v ? v + ' s' : 'Off';
    $('s-cf').setAttribute('aria-valuetext', v ? v + (v === 1 ? ' second' : ' seconds') : 'Off');
  }
  $('s-cf').addEventListener('input', describeFade);
  function refreshTransition() {
    stopFade();
    if (audio === sequence && (!cfg().gapless || cfg().crossfade_s)) sequence.fallback();
    gaplessCheck();
  }
  $('s-cf').addEventListener('change', guard(async () => {
    await act('ares.set', { crossfade_s: Number($('s-cf').value) });
    await loadSettings();
    refreshTransition();
  }));
  $('s-covers').addEventListener('change', guard(async (e) => { await act('ares.set', { covers: e.target.checked }); await loadSettings(); if (lastSearch) renderResults(); }));
  for (const [id, key] of [['s-gapless', 'gapless'], ['s-normalize', 'normalize'], ['s-autoplay', 'autoplay']]) {
    $(id).addEventListener('change', guard(async (e) => {
      await act('ares.set', { [key]: e.target.checked });
      await loadSettings();
      if (key === 'normalize' && P.current) loadGain(P.current);
      if (key === 'gapless') refreshTransition();
    }));
  }
  $('s-lrclib').addEventListener('change', guard(async (e) => {
    const r = await act('ares.lyrics_lrclib', { on: e.target.checked });
    e.target.checked = !!r.on; lyricsCache.clear(); refreshLyrics();
  }));
  $('s-private').addEventListener('change', guard(async (e) => {
    const r = await act('ares.private_session', { on: e.target.checked });
    P.privateUntil = r.until ? Date.parse(r.until) : null;
    toast(r.private ? 'Private session on for six hours' : 'Private session off');
    await loadSettings();
  }));
  $('s-anchor-check').addEventListener('click', async () => {
    const out = $('s-anchor-text'), b = $('s-anchor-check');
    b.disabled = true; out.textContent = 'Asking your Anchor…';
    try {
      const r = await act('ares.anchor_check');
      out.textContent = r.songs === 0 ? 'No songs are saved on this device yet.'
        : r.on_anchor === r.songs ? 'Your Anchor, ' + r.anchor + ', holds all ' + r.songs + ' songs saved here.'
        : 'Your Anchor, ' + r.anchor + ', holds ' + r.on_anchor + ' of the ' + r.songs + ' songs saved here. The rest copy over through Sol Drive.';
    } catch (e) { out.textContent = e.message; }
    b.disabled = false;
  });
  $('s-keep').addEventListener('change', guard(async (e) => { await act('ares.set', { keep_played: e.target.checked }); await loadSettings(); }));
  $('s-format').addEventListener('click', guard(async (e) => { const b = e.target.closest('button'); if (!b) return; await act('ares.set', { keep_format: b.dataset.format }); await loadSettings(); }));
  $('s-torrent-save').addEventListener('click', guard(async () => {
    const a = { torrent_rpc: $('s-trpc').value.trim(), torrent_user: $('s-tuser').value.trim() };
    if ($('s-tpass').value) a.torrent_pass = $('s-tpass').value;
    await act('ares.set', a); toast(a.torrent_rpc ? 'Torrent lists are on' : 'Saved'); await loadSettings();
  }));
  $('s-torrent-off').addEventListener('click', guard(async () => { await act('ares.set', { torrent_rpc: '', torrent_user: '', torrent_pass: '' }); toast('Torrent lists are off'); await loadSettings(); }));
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

  // Start: settings, Library, then the saved session (paused, never autoplaying).
  const trackKey = tkey;
  // A computer set to "My Anchor" opens the Anchor's Ares; "This device" there comes back
  // here with ?home=device.
  const homeParam = new URLSearchParams(location.search).get('home');
  if (homeParam === 'device') { localStorage.setItem('ares-home', 'device'); history.replaceState(null, '', location.pathname + location.hash); }
  // The Anchor stopped answering while this computer showed it: its own library is back.
  const anchorGone = new URLSearchParams(location.search).get('anchor') === 'unavailable';
  if (anchorGone) history.replaceState(null, '', location.pathname + location.hash);
  const startHash = (() => {
    const tab = decodeURIComponent(location.hash.slice(1));
    if (tab.startsWith('artist/') || tab.startsWith('idx-artist/') || tab.startsWith('idx-album/') || tab.startsWith('yt-artist/') || tab.startsWith('yt-album/') || tab.startsWith('yt-disco/')) return location.hash;
    return '#' + (['home', 'search', 'following', 'library', 'studio'].includes(tab) ? tab : tab === 'discover' ? 'search' : 'home');
  })();
  history.replaceState({ depth: 0 }, '', startHash);
  route = startHash; updateBackTarget();
  guard(async () => {
    await loadSettings();
    if (anchorGone) toast('Your Anchor stopped answering, so this computer’s own library is showing. Choose My Anchor in Settings to try again.', true);
    else if (!state.listener && !window.AresNative && state.in_sol && localStorage.getItem('ares-home') === 'anchor') {
      try { await openAnchor(false); return; } catch (e) { toast('Your Anchor isn’t available, so this computer’s own library is showing. ' + e.message, true); }
    }
    await loadLibraryData();
    try { await restoreSession(); } catch (e) { toast(e.message, true); }
    renderPlaying(); renderControls(); renderSleep();
    // Someone who already moved on while this loaded keeps the page they chose.
    if (navDepth() > 0 || location.hash !== startHash) return;
    const tab = decodeURIComponent(startHash.slice(1));
    if (tab.startsWith('yt-artist/') || tab.startsWith('yt-album/') || tab.startsWith('yt-disco/')) {
      try { await (tab.startsWith('yt-artist/') ? openYTArtist(tab.slice(10), true) : tab.startsWith('yt-disco/') ? openYTDiscography(tab.slice(9), true) : openYTAlbum(tab.slice(9), true)); } catch (e) { show('home'); throw e; }
    } else if (tab.startsWith('idx-artist/') || tab.startsWith('idx-album/')) {
      try { await (tab.startsWith('idx-artist/') ? openIndexArtist(tab.slice(11), true) : openIndexAlbum(tab.slice(10), true)); } catch (e) { show('home'); throw e; }
    } else if (tab.startsWith('artist/')) {
      try { await openArtist(tab.slice(7), true); } catch (e) { show('home'); throw e; }
    } else show(tab, true);
  })();
})();
