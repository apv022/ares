// A pair of saved tracks can share one Web Audio render clock. A media
// element's ended event is too late to start the next track without a gap.
// Keep the browser's streaming player for downloads, long or slow sources,
// pitch-preserving speed changes, crossfades and unsupported decoders.
'use strict';
class AresSequence extends EventTarget {
  constructor() {
    super();
    this.paused = true;
    this.level = 1;
    this.playbackRate = 1;
    this.looping = false;
    this.maxLength = navigator.deviceMemory <= 2 ? 120 : 330;
  }

  // Only decode bounded local files with a known length. Avoid allocating
  // both buffers on low-memory devices for a pair of long tracks.
  accepts(entry, item) {
    if (!window.AudioContext || !entry?.draftHash || entry.pending || !item?.local_file || item.elsewhere) return false;
    const seconds = (entry.durationMs || item.quality?.duration_ms || 0) / 1000;
    const size = item.track_record?.media?.size;
    return (seconds > 0 || item.quality?.container === 'mp4') && seconds <= this.maxLength &&
      size > 0 && size <= 32 * 1024 * 1024 && !(item.quality?.channels > 2);
  }

  prepare(entry, url) {
    const slot = { entry, url, controller: new AbortController(), level: this.level };
    this.decode(slot).catch(() => {
      slot.failed = true;
      if (this.track === slot) this.fallback();
    });
    return slot;
  }

  // Older fragmented M4A imports may have no duration in their track
  // header. Probe this same bounded download before allocating PCM.
  async measure(data, signal) {
    const probe = new Audio();
    const src = URL.createObjectURL(new Blob([data], {type: 'audio/mp4'}));
    try {
      return await new Promise(resolve => {
        const done = () => {
          clearTimeout(timeout);
          signal.removeEventListener('abort', done);
          resolve(probe.duration);
        };
        const timeout = setTimeout(done, 700);
        signal.addEventListener('abort', done, {once: true});
        probe.ondurationchange = () => { if (Number.isFinite(probe.duration)) done(); };
        probe.onerror = done;
        probe.preload = 'metadata';
        probe.src = src;
      });
    } finally {
      probe.ondurationchange = probe.onerror = null;
      probe.removeAttribute('src');
      probe.load();
      URL.revokeObjectURL(src);
    }
  }

  async decode(slot) {
    const { signal } = slot.controller;
    const response = await fetch(slot.url, { signal, credentials: 'same-origin' });
    const size = Number(response.headers.get('Content-Length'));
    if (!response.ok || !(size > 0 && size <= 32 * 1024 * 1024)) {
      slot.controller.abort();
      throw new Error('Use streaming playback');
    }
    const data = await response.arrayBuffer();
    if (signal.aborted) return;
    if (!slot.entry.durationMs) {
      const length = await this.measure(data, signal);
      if (signal.aborted) return;
      if (!(length > 0 && length <= this.maxLength)) throw new Error('Unknown length');
    }
    const buffer = await this.ctx.decodeAudioData(data);
    if (signal.aborted) return;
    if (buffer.numberOfChannels > 2 || buffer.length * buffer.numberOfChannels > 32 * 1024 * 1024) throw new Error('Use streaming playback');
    slot.buffer = buffer;
    if (slot === this.track) {
      clearTimeout(this.timeout);
      this.emit('loadedmetadata');
      this.start();
    } else if (slot === this.ahead) this.schedule();
  }

  // Only promote a scheduled node during the natural end of its predecessor.
  // A tap on Next can reuse the decoded samples, but must start them now.
  select(entry, url, fallback) {
    if (!this.ctx) this.ctx = new AudioContext();
    const ready = this.ahead?.entry === entry && this.ahead.url === url && !this.ahead.failed ? this.ahead : null;
    const joined = this.advancing && ready?.node;
    if (ready) this.ahead = null;
    this.reset();
    this.fallback = fallback;
    this.track = ready || this.prepare(entry, url);
    if (ready && !joined) this.stop(ready);
    this.offset = 0;
    this.src = url;
    this.track.level = this.level;
    if (!this.track.buffer) {
      // Never hold a tap behind a full transfer over a slow connection.
      this.timeout = setTimeout(fallback, 550);
    }
  }

  preload(entry, url) {
    if (entry && this.ahead?.entry === entry && this.ahead.url === url) return;
    this.discard(this.ahead);
    this.ahead = entry ? this.prepare(entry, url) : null;
  }

  emit(name) { this.dispatchEvent(new Event(name)); }
  get duration() { return this.track?.buffer?.duration || NaN; }
  get currentTime() {
    if (!this.track?.node) return this.offset || 0;
    const elapsed = Math.max(0, this.ctx.currentTime - this.track.start);
    return this.looping ? elapsed % this.duration : Math.min(elapsed, this.duration);
  }
  set currentTime(value) {
    this.offset = Math.min(Math.max(0, value), this.duration || Infinity);
    this.stop(this.track);
    this.stop(this.ahead);
    this.start();
    this.emit('seeked');
    this.emit('timeupdate');
  }
  get loop() { return this.looping; }
  set loop(on) {
    if (this.looping && !on && this.track?.node) {
      // The current iteration may be many durations past the original start.
      this.track.start = this.ctx.currentTime - this.currentTime;
    }
    this.looping = on;
    if (this.track?.node) this.track.node.loop = on;
    if (on) this.stop(this.ahead);
    else this.schedule();
  }
  get volume() { return this.level; }
  set volume(v) {
    this.level = v;
    if (this.track) this.setLevel(this.track, v);
  }
  setLevel(slot, v) {
    slot.level = v;
    if (slot.gain) slot.gain.gain.value = v;
  }

  play() {
    const slot = this.track;
    if (!slot || !this.paused) return Promise.resolve();
    this.paused = false;
    this.emit('play');
    this.timer = setInterval(() => this.emit('timeupdate'), 150);
    if (this.ctx.state === 'running') {
      this.start();
      return Promise.resolve();
    }
    const timer = setTimeout(() => {
      if (slot === this.track && !this.paused && this.ctx.state !== 'running') this.fallback();
    }, 350);
    return this.ctx.resume().then(() => {
      clearTimeout(timer);
      if (slot === this.track) this.start();
    }, () => {
      clearTimeout(timer);
      if (slot === this.track) this.fallback();
    });
  }
  pause() {
    if (this.paused) return;
    this.offset = this.currentTime;
    this.stop(this.track);
    this.stop(this.ahead);
    clearInterval(this.timer);
    this.paused = true;
    this.emit('pause');
    this.idle();
  }
  idle() {
    clearTimeout(this.suspendTimer);
    this.suspendTimer = setTimeout(() => {
      if (this.paused && this.ctx?.state === 'running') this.ctx.suspend().catch(() => {});
    }, 1000);
  }
  start() {
    const track = this.track;
    if (this.paused || !track?.buffer || this.ctx.state !== 'running') return;
    if (!track.node) {
      if (this.offset >= track.buffer.duration) this.offset = 0;
      this.run(track, this.ctx.currentTime + 0.025, this.offset);
    }
    this.emit('playing');
    this.schedule();
  }
  schedule() {
    const a = this.ahead;
    if (!this.track?.node || !a?.buffer || a.node || this.looping || this.paused) return;
    this.run(a, this.track.start + this.duration, 0);
  }
  run(slot, at, offset) {
    const node = this.ctx.createBufferSource();
    slot.node = node;
    slot.gain = this.ctx.createGain();
    slot.gain.gain.value = slot.level;
    node.buffer = slot.buffer;
    node.loop = slot === this.track && this.looping;
    node.connect(slot.gain).connect(this.ctx.destination);
    slot.start = at - offset;
    node.onended = () => {
      if (this.track !== slot || slot.node !== node) return;
      this.offset = this.duration;
      this.stop(slot);
      clearInterval(this.timer);
      this.paused = true;
      this.advancing = true;
      this.emit('ended');
      this.advancing = false;
      if (this.track === slot) {
        this.stop(this.ahead);
        this.emit('pause');
        this.idle();
      }
    };
    node.start(at, offset);
  }
  stop(slot) {
    if (!slot?.node) return;
    slot.node.onended = null;
    slot.node.stop();
    slot.node.disconnect();
    slot.gain.disconnect();
    slot.node = slot.gain = null;
  }
  discard(slot) {
    this.stop(slot);
    slot?.controller.abort();
  }
  reset() {
    clearTimeout(this.timeout);
    clearInterval(this.timer);
    this.discard(this.track);
    this.discard(this.ahead);
    this.track = this.ahead = null;
    this.paused = true;
    this.idle();
  }
}
