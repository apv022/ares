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
  let current = null, previous = null;
  // The queue is explicit and session-local: no history, network, or hidden autoplay.
  const upcoming = [];
  let suggestions = false, suggestionEpoch = 0;
  const recent = [];
  let historyEnabled = false, playedHistory = [];
  try {
    historyEnabled = localStorage.getItem('ares-history-on') === '1';
    const saved = historyEnabled ? localStorage.getItem('ares-play-history') : null;
    const ids = saved && saved.length <= 6000 ? JSON.parse(saved) : [];
    if (Array.isArray(ids)) playedHistory = ids.filter(v => typeof v === 'string' && /^[a-z0-9]{52}\/t[a-z0-9]{25}$/.test(v)).slice(-50);
  } catch (_) {}
  function storePlayHistory() {
    try {
      if (historyEnabled) {
        localStorage.setItem('ares-history-on', '1');
        localStorage.setItem('ares-play-history', JSON.stringify(playedHistory));
      } else {
        localStorage.removeItem('ares-history-on');
        localStorage.removeItem('ares-play-history');
      }
    } catch (_) { return false; }
    return true;
  }
  function historyStatus(msg) {
    $('remember-plays').checked = historyEnabled;
    $('clear-play-history').disabled = playedHistory.length === 0;
    $('history-info').textContent = msg || (historyEnabled ?
      playedHistory.length + ' recent plays on this browser only.' : 'Recent-play storage is off.');
  }
  $('remember-plays').addEventListener('change', e => {
    historyEnabled = e.target.checked;
    if (!historyEnabled) { playedHistory = []; recent.length = 0; previous = null; }
    historyStatus(storePlayHistory() ? '' : 'Browser storage is unavailable; changes may not persist.');
    renderQueue();
  });
  $('clear-play-history').addEventListener('click', () => {
    playedHistory = []; recent.length = 0; previous = null;
    historyStatus(storePlayHistory() ? 'Recent plays cleared.' : 'Browser storage could not be cleared.');
    renderQueue();
  });
  historyStatus();
  let candidates = [];
  const trackKey = (artist, track) => artist + '/' + track;
  function suggestedTrack() {
    if (!suggestions || !current) return null;
    const excluded = new Set([...playedHistory, ...recent, trackKey(current.artist, current.track),
      ...upcoming.map(t => trackKey(t.artist, t.track))]);
    // Library order is intentional (most recently saved first). Under equal
    // availability, rotate away from the artist we just played.
    const choices = candidates.filter(t => t.available && !t.local_import && t.track_record &&
      !excluded.has(trackKey(t.artist, t.track)));
    const t = choices.find(t => t.artist !== current.artist) || choices[0];
    if (!t) return null;
    return { artist: t.artist, track: t.track, title: t.title, name: t.name,
      reason: t.artist !== current.artist ? 'Saved in Library · different artist' : 'Saved in Library' };
  }
  function queueTrack(entry, next = false) {
    if (upcoming.length >= 100) { toast('Up next already has 100 tracks', true); return; }
    if (next) upcoming.unshift(entry); else upcoming.push(entry);
    $('player').hidden = false;
    renderQueue();
  }
  // One back step in memory only. Going back returns the interrupted
  // track to the front without displacing any explicit queue entry.
  function goBack() {
    if (!previous || !current || upcoming.length >= 100) return;
    const target = previous;
    upcoming.unshift(current);
    previous = current = null;
    play(target.artist, target.track, target.title, target.name, target.reason, target.draftHash);
  }
  function advance() {
    const next = upcoming.shift() || suggestedTrack();
    if (next) play(next.artist, next.track, next.title, next.name, next.reason, next.draftHash);
    renderQueue();
  }
  function renderQueue() {
    const box = $('queue-list');
    box.replaceChildren();
    $('open-queue').textContent = upcoming.length ? 'Up next (' + upcoming.length + ')' : 'Up next';
    const suggestion = upcoming.length ? null : suggestedTrack();
    $('previous-track').disabled = !previous || !current || upcoming.length >= 100;
    $('next-track').disabled = !upcoming.length && !suggestion;
    $('queue-suggestion').textContent = suggestion ?
      suggestion.title + ' · ' + suggestion.name + ' — ' + suggestion.reason : '';
    $('clear-queue').disabled = !upcoming.length;
    $('shuffle-queue').disabled = upcoming.length < 2;
    $('queue-playlist-submit').disabled = !upcoming.length;
    if (!upcoming.length) box.append(el('li', 'hint', 'Nothing queued.'));
    upcoming.forEach((track, i) => {
      const row = el('li', 'item queue-item');
      const txt = el('div', 'txt');
      txt.append(el('div', 't1', track.title), el('div', 't2', track.name));
      row.append(txt);
      function control(label, fn, disabled) {
        const b = button(label, 'ghost', fn);
        b.setAttribute('aria-label', label + ': ' + track.title);
        b.disabled = !!disabled;
        row.append(b);
      }
      function move(delta) {
        [upcoming[i + delta], upcoming[i]] = [upcoming[i], upcoming[i + delta]];
        renderQueue();
        const dest = box.children[i + delta];
        const controls = dest.querySelectorAll('button');
        const same = controls[delta < 0 ? 0 : 1];
        (same.disabled ? controls[delta < 0 ? 1 : 0] : same).focus();
        $('queue-change').textContent = track.title + ' moved to position ' + (i + delta + 1) + '.';
      }
      control('Earlier', () => move(-1), i === 0);
      control('Later', () => move(1), i === upcoming.length - 1);
      control('Play now', () => {
        upcoming.splice(i, 1);
        play(track.artist, track.track, track.title, track.name, track.reason, track.draftHash);
        const neighbor = box.children[Math.min(i, upcoming.length - 1)];
        (neighbor ? neighbor.querySelector('button[aria-label^="Play now:"]') : $('close-queue')).focus();
        $('queue-change').textContent = track.title + ' selected.';
      }, false);
      control('Remove', () => {
        upcoming.splice(i, 1);
        renderQueue();
        const neighbor = box.children[Math.min(i, upcoming.length - 1)];
        (neighbor ? neighbor.querySelector('button:last-child') : $('close-queue')).focus();
        $('queue-change').textContent = track.title + ' removed from Up next.';
      }, false);
      box.append(row);
    });
  }
  $('open-queue').addEventListener('click', () => $('queue').showModal());
  $('previous-track').addEventListener('click', goBack);
  $('next-track').addEventListener('click', advance);
  $('queue-save-playlist').addEventListener('submit', guard(async e => {
    e.preventDefault();
    const status = $('queue-playlist-status');
    try {
      await act('ares.playlist_save', { name: $('queue-playlist-name').value,
        tracks: upcoming.map(({ artist, track }) => ({ artist, track })) });
      $('queue-playlist-name').value = '';
      status.textContent = 'Saved privately on this host.';
      if (!$('library').hidden) await loadPlaylists();
    } catch (err) { status.textContent = err.message; }
  }));
  $('suggest-tracks').addEventListener('change', guard(async e => {
    const box = e.target, epoch = ++suggestionEpoch;
    if (!box.checked) {
      suggestions = false; recent.length = 0; candidates = []; renderQueue(); return;
    }
    try {
      const list = await act('ares.library');
      if (epoch !== suggestionEpoch) return;
      candidates = list; suggestions = true; if (current) recent.push(trackKey(current.artist, current.track)); renderQueue();
    } catch (err) {
      if (epoch === suggestionEpoch) box.checked = false;
      throw err;
    }
  }));
  $('shuffle-queue').addEventListener('click', () => {
    for (let i = upcoming.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [upcoming[i], upcoming[j]] = [upcoming[j], upcoming[i]];
    }
    renderQueue();
  });
  $('clear-queue').addEventListener('click', () => { upcoming.length = 0; renderQueue(); });
  $('repeat-track').addEventListener('change', e => { audio.loop = e.target.checked; });
  audio.addEventListener('ended', () => { if (current && $('auto-advance').checked) advance(); });
  renderQueue();
  function play(artist, track, title, name, reason, draftHash) {
    if (suggestions) {
      recent.push(trackKey(artist, track));
      if (recent.length > 50) recent.shift();
    }
    if (current?.started) previous = current;
    current = { artist, track, title, name, reason, draftHash };
    audio.src = draftHash ? '/api/draft/' + encodeURIComponent(draftHash.replace(/^sha256:/, '')) :
      '/api/play/' + encodeURIComponent(artist) + '/' + encodeURIComponent(track);
    $('now-title').textContent = title; $('now-sub').textContent = reason ? name + ' · ' + reason : name;
    $('player').hidden = false;
    renderQueue();
    const selected = current;
    audio.play().then(() => {
      if (current !== selected) return;
      selected.started = true;
      if (!historyEnabled) return;
      const key = trackKey(artist, track);
      playedHistory = [...playedHistory.filter(k => k !== key), key].slice(-50);
      historyStatus(storePlayHistory() ? '' : 'Browser storage is unavailable; recent plays are not persisted.');
      renderQueue();
    }).catch((e) => toast('Could not play: ' + e.message, true));
    if ('mediaSession' in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({ title, artist: name, album: 'Ares' });
    }
    for (const it of document.querySelectorAll('.item[data-track]')) it.classList.toggle('playing', it.dataset.track === track);
  }
  $('pp').addEventListener('click', () => { if (!audio.getAttribute("src") && upcoming.length) advance(); else if (audio.paused && audio.src) audio.play().catch(e => toast(e.message, true)); else if (!audio.paused) audio.pause(); });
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
    for (const [action, handler] of Object.entries({
      previoustrack: goBack, nexttrack: advance, seekto: d => { audio.currentTime = d.seekTime; }
    })) {
      try { navigator.mediaSession.setActionHandler(action, handler); }
      catch (_) { /* Some WebViews expose only a subset of media controls. */ }
    }
  }

  // A track row: art, title, artist, play button, optional extra buttons.
  function trackRow(artist, name, t, artwork, extra, draftHash) {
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
    p.addEventListener('click', () => play(artist, t.id, t.title, name, undefined, draftHash));
    row.append(art, txt);
    for (const b of extra || []) row.append(b);
    const entry = { artist, track: t.id, title: t.title, name, draftHash };
    const add = button('Queue', 'ghost', () => queueTrack(entry));
    const next = button('Play next', 'ghost', () => queueTrack(entry, true));
    add.setAttribute('aria-label', 'Queue ' + t.title);
    next.setAttribute('aria-label', 'Play next ' + t.title);
    row.append(add, next, p);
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
  let savedTracks = [], editingLabel = null;
  function editLabels(it, tags = {}) {
    editingLabel = { artist: it.artist, track: it.track };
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
      await act('ares.library_edit', { ...editingLabel, album: $('library-album').value,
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
  async function loadLibrary() {
    savedTracks = await act('ares.library');
    if (suggestions) { candidates = savedTracks; renderQueue(); }
    renderLibrary();
    await loadPlaylists();
  }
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
  function includedOnHost(t) {
    return !$('host-only').checked || (t.available && (t.own_source || t.verified_on_host));
  }
  // Keep the existing queue behind the selected collection. Never silently
  // discard a listener's choices or partially insert an oversized collection.
  function collectionActions(kind, entries) {
    function start(now) {
      if (!entries.length) return;
      if (upcoming.length + entries.length - Number(now) > 100) {
        toast('This ' + kind + ' will not fit in Up next', true);
        return;
      }
      if (now) {
        const [first, ...rest] = entries;
        upcoming.unshift(...rest);
        play(first.artist, first.track, first.title, first.name, undefined, first.draftHash);
      } else {
        upcoming.push(...entries);
        $('player').hidden = false;
      }
      renderQueue();
    }
    const controls = [button('Play ' + kind, 'tinted', () => start(true)),
      button('Queue ' + kind, 'plain', () => start(false))];
    for (const b of controls) b.disabled = !entries.length;
    return controls;
  }
  let savedPlaylists = [];
  async function loadPlaylists() {
    savedPlaylists = await act('ares.playlists');
    renderPlaylists();
  }
  function renderPlaylists() {
    const lists = savedPlaylists;
    const box = $('library-playlists');
    box.replaceChildren();
    if (!lists.length) box.append(el('p', 'hint', 'Save an explicit Up next queue as a playlist.'));
    const byTrack = new Map(savedTracks.filter(it => it.available && it.track_record && includedOnHost(it))
      .map(t => [trackKey(t.artist, t.track), t]));
    for (const p of lists) {
      const row = el('div', 'item');
      const txt = el('div', 'txt');
      const entries = p.tracks.flatMap(ref => {
        const t = byTrack.get(trackKey(ref.artist, ref.track));
        return t ? [{ artist: t.artist, track: t.track, title: t.title, name: t.name,
          draftHash: t.local_import ? t.track_record.media.hash : undefined }] : [];
      });
      txt.append(el('strong', null, p.name), el('div', 'hint',
        entries.length + ($('host-only').checked ? ' on host of ' : ' playable of ') + p.tracks.length + ' tracks'));
      row.append(txt, ...collectionActions('playlist', entries), button('Edit playlist', 'ghost', () => openPlaylistEditor(p)), button('Delete playlist', 'ghost', async () => {
        if (!confirm('Delete this playlist? Your saved tracks stay.')) return;
        await act('ares.playlist_remove', { id: p.id });
        await loadPlaylists();
      }));
      box.append(row);
    }
  }
  function renderLibrary() {
    const needle = $('library-filter').value.trim().toLocaleLowerCase();
    const order = $('library-sort').value;
    const list = savedTracks.filter(it => includedOnHost(it) && [it.name, it.title, it.album].some(x => (x || '').toLocaleLowerCase().includes(needle)));
    if (order === 'artist' || order === 'title') list.sort((a, b) => {
      const key = order === 'artist' ? 'name' : 'title';
      return (a[key] || '').localeCompare(b[key] || '') || (a.title || '').localeCompare(b.title || '');
    });
    const box = $('library-list'); box.replaceChildren();
    if (!list.length) box.append(el('p', 'empty-note', savedTracks.length ? 'No saved tracks match.' : 'Saved tracks show up here.'));
    const groups = new Map();
    if (order === 'album') {
      list.sort((a, b) => (a.name || '').localeCompare(b.name || '') ||
        (a.album || '').localeCompare(b.album || '') ||
        (a.track_number || 1000) - (b.track_number || 1000) || a.track.localeCompare(b.track));
    }
    for (const it of list) {
      let target = box;
      if (order === 'album') {
        // Keep two publishers with the same display name/album label separate.
        const key = JSON.stringify([it.artist, it.album || '']);
        if (!groups.has(key)) {
          const group = el('section', 'library-group');
          const entries = [];
          const controls = collectionActions('album', entries);
          group.append(el('h2', null, (it.album || 'Unfiled') + ' · ' + it.name));
          if (it.album) group.append(...controls);
          groups.set(key, { group, entries, controls });
          box.append(group);
        }
        const albumGroup = groups.get(key);
        target = albumGroup.group;
        // Append in the same bounded, artist-key-specific order shown to the listener.
        if (it.available && it.track_record) {
          albumGroup.entries.push({ artist: it.artist, track: it.track, title: it.title, name: it.name,
            draftHash: it.local_import ? it.track_record.media.hash : undefined });
          for (const b of albumGroup.controls) b.disabled = false;
        }
      }
      const edit = button('Edit labels', 'ghost', () => editLabels(it));
      const label = it.album ? el('span', 'badge', (it.track_number ? it.track_number + '. ' : '') + it.album) : null;
      const rm = button('Remove', 'ghost', async () => { await act('ares.unsave', { artist: it.artist, track: it.track }); loadLibrary(); });
      if (it.available) {
        const status = el('span', 'badge',
          it.local_import ? 'Private import on this host' : it.own_source ? 'Your source track' : it.verified_on_host ? 'Verified on this host' : 'Bookmark only');
        const addToList = button('Add to playlist', 'ghost', () => openPlaylistPicker(it));
        const extras = [status, ...(label ? [label] : []), edit, addToList, rm];
        if (!it.verified_on_host && !it.own_source) {
          const download = button('Download on host', 'plain', async () => {
            download.disabled = true;
            try {
              const result = await act('ares.save', { artist: it.artist, track: it.track, offline: true });
              await loadLibrary();
              const outcome = result.offline && result.offline[it.track];
              if (outcome !== 'ok') throw new Error(outcome || 'No verified copy was reported.');
              if (!savedTracks.some(t => t.artist === it.artist && t.track === it.track && t.verified_on_host))
                throw new Error('No verified copy remains in this host’s cache.');
              toast('Verified on this host');
            } finally { download.disabled = false; }
          });
          extras.push(download);
        }
        target.append(trackRow(it.artist, it.name, it.track_record, null, extras, it.local_import ? it.track_record.media.hash : undefined));
      }
      else { const row = el('div', 'item'); const txt = el('div', 'txt'); txt.append(el('div', 't1', it.title), el('div', 't2', it.name + (it.local_import ? ' · private import removed' : ' · no longer published'))); row.append(txt, ...(label ? [label] : []), edit, rm); target.append(row); }
    }
  }

  $('library-filter').addEventListener('input', renderLibrary);
  $('host-only').addEventListener('change', () => { renderLibrary(); renderPlaylists(); });
  $('library-sort').addEventListener('change', renderLibrary);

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
    const prev = button('Preview', 'ghost', async () => { previous = current = null; renderQueue(); audio.src = '/api/draft/' + t.media.hash.replace('sha256:', ''); $('now-title').textContent = t.title; $('now-sub').textContent = 'Preview'; $('player').hidden = false; await audio.play(); });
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
