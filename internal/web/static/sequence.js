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
    this.remoteSeconds = Math.min(this.maxLength, 240);
    this.remoteBytes = 6 * 1024 * 1024;
  }

  // Only decode bounded local files with a known length. Avoid allocating
  // both buffers on low-memory devices for a pair of long tracks.
  accepts(entry, item, remote) {
    if (!window.AudioContext || !entry?.draftHash || entry.pending || !item?.local_file || item.elsewhere) return false;
    const seconds = (entry.durationMs || item.quality?.duration_ms || 0) / 1000;
    const size = item.track_record?.media?.size;
    // On the listener, use the scheduled clock only for bounded clips
    // with a decodable opening block. Other sources use the range player.
    const kind = item.quality?.container;
    if (remote) {
      const aac = kind === 'mp4' && item.quality.codec === 'AAC LC';
      if (!aac && !['flac', 'wav'].includes(kind)) return false;
      if (seconds > (aac ? this.remoteSeconds : 30) ||
          size > (aac ? this.remoteBytes : 2 * 1024 * 1024)) return false;
    }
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

  // Only a complete download gives a reliable end time. Until then play
  // complete opening frames on the same clock, extending them only if the
  // previous prefix is running low. No second request or on-disk copy.
  async readClip(slot, response, size) {
    const bytes = new Uint8Array(size);
    const reader = response.body.getReader();
    const large = size > 256 * 1024;
    const aac = response.headers.get('Content-Type')?.startsWith('audio/mp4');
    let used = 0, decoding = false, tried = false;
    let tryAt = large && aac ? 80 * 1024 : Math.min(32 * 1024, Math.ceil(size / 2));
    const extend = async end => {
      tried = decoding = true;
      tryAt = end + Math.min(16 * 1024, Math.ceil(end * .5));
      try {
        const head = await this.ctx.decodeAudioData(bytes.slice(0, end).buffer);
        // A fast transfer can complete before a slow decoder. Its opening
        // buffer still matters until the final PCM is actually available.
        if (slot !== this.track || (slot.buffer && !slot.partial)) return;
        if (head.numberOfChannels > 2 || head.duration > this.maxLength) return this.fallback();
        if (head.duration < .15 || head.duration <= (slot.buffer?.duration || 0)) return;
        this.installBuffer(slot, head, true);
      } catch (_) {
        // Initialization metadata can exceed one network chunk. A
        // tail-indexed MP4 needs the browser's range player.
        if (slot === this.track && !slot.received && end >= 128 * 1024) this.fallback();
      } finally { decoding = false; }
    };
    // Bytes can arrive in a burst while the previous block is decoding,
    // then stop. Check on the playback clock as well as on new data.
    slot.refill = () => {
      if (slot !== this.track || decoding || used < tryAt) return;
      if (slot.received && (tried || !large)) return;
      if (slot.partial && (this.paused || this.currentTime < slot.buffer.duration * .5)) return;
      // A single read can contain megabytes on a LAN. Start with a small
      // portion even then, so first sound need not wait for a song's PCM.
      extend(tried ? used : Math.min(used, 192 * 1024));
    };
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        bytes.set(value, used);
        used += value.byteLength;
        slot.received = used === size;
        slot.refill();
      }
    } finally {
      slot.refill = null;
    }
    if (used !== size) throw new Error('Incomplete clip');
    return bytes.buffer;
  }

  installBuffer(slot, buffer, partial) {
    if (slot.partial && slot.node) {
      // Stop and start at the identical sample, leaving decoder/resampler
      // padding at the truncated end out of the signal.
      const offset = (slot.buffer.length - Math.min(1024, Math.floor(slot.buffer.length / 4))) / slot.buffer.sampleRate;
      const at = slot.start + offset;
      if (offset >= buffer.duration || at <= this.ctx.currentTime) throw new Error('Clip ran out');
      const head = slot.node;
      (slot.heads ||= new Set()).add(head);
      head.onended = () => { head.disconnect(); slot.heads.delete(head); };
      head.stop(at);
      slot.buffer = buffer;
      slot.partial = partial;
      this.run(slot, at, offset);
      this.schedule();
      return;
    }
    slot.partial = partial;
    slot.buffer = buffer;
    if (slot === this.track) {
      clearTimeout(this.timeout);
      this.emit('loadedmetadata');
      this.start();
    } else if (slot === this.ahead) this.schedule();
  }

  async decode(slot) {
    const { signal } = slot.controller;
    const response = await fetch(slot.url, { signal, credentials: 'same-origin' });
    const size = Number(response.headers.get('Content-Length'));
    const remote = slot.url.startsWith('/api/owned/');
    if (!response.ok || !(size > 0 && size <= (remote ? this.remoteBytes : 32 * 1024 * 1024))) {
      slot.controller.abort();
      throw new Error('Use streaming playback');
    }
    const data = remote ? await this.readClip(slot, response, size) : await response.arrayBuffer();
    if (signal.aborted) return;
    slot.received = true;
    if (!slot.entry.durationMs) {
      const length = await this.measure(data, signal);
      if (signal.aborted) return;
      if (!(length > 0 && length <= (remote ? this.remoteSeconds : this.maxLength))) throw new Error('Unknown length');
    }
    const buffer = await this.ctx.decodeAudioData(data);
    if (signal.aborted) return;
    if (buffer.numberOfChannels > 2 || buffer.length * buffer.numberOfChannels > 32 * 1024 * 1024) throw new Error('Use streaming playback');
    this.installBuffer(slot, buffer, false);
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
      // Local decoding has a short deadline. Don't cancel a slow Anchor
      // round trip before it has a chance to deliver the opening frames.
      this.timeout = setTimeout(() => {
        // If all bytes are already here, restarting the request only
        // competes with the decoder. Give it one bounded grace period.
        if (this.track?.received) this.timeout = setTimeout(fallback, 1200);
        else fallback();
      }, url.startsWith('/api/owned/') ? 1600 : 550);
    }
  }

  preload(entry, url) {
    if (entry && this.ahead?.entry === entry && this.ahead.url === url) return;
    this.discard(this.ahead);
    this.ahead = entry ? this.prepare(entry, url) : null;
  }

  emit(name) { this.dispatchEvent(new Event(name)); }
  get duration() { return this.track?.partial ? this.track.entry.durationMs / 1000 || NaN : this.track?.buffer?.duration || NaN; }
  get currentTime() {
    if (!this.track?.node) return this.offset || 0;
    const elapsed = Math.max(0, this.ctx.currentTime - this.track.start);
    if (this.track.partial) return Math.min(elapsed, this.track.buffer.duration);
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
    if (this.track?.node && !this.track.partial) this.track.node.loop = on;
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
    this.timer = setInterval(() => {
      slot.refill?.();
      this.emit('timeupdate');
    }, 150);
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
      if (this.offset >= track.buffer.duration && track.partial) {
        // A seek during the final decode can use the in-flight data.
        if (!track.received) this.fallback();
        return;
      }
      if (this.offset >= track.buffer.duration) this.offset = 0;
      this.run(track, this.ctx.currentTime + 0.025, this.offset);
    }
    this.emit('playing');
    this.schedule();
  }
  schedule() {
    const a = this.ahead;
    if (!this.track?.node || this.track.partial || !a?.buffer || a.node || this.looping || this.paused) return;
    this.run(a, this.track.start + this.duration, 0);
  }
  run(slot, at, offset) {
    const node = this.ctx.createBufferSource();
    slot.node = node;
    if (!slot.gain) {
      slot.gain = this.ctx.createGain();
      slot.gain.connect(this.ctx.destination);
    }
    slot.gain.gain.value = slot.level;
    node.buffer = slot.buffer;
    node.loop = slot === this.track && !slot.partial && this.looping;
    node.connect(slot.gain);
    slot.start = at - offset;
    node.onended = () => {
      if (this.track !== slot || slot.node !== node) return;
      if (slot.partial) return this.fallback();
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
    for (const head of slot.heads || []) {
      head.onended = null;
      head.stop();
      head.disconnect();
    }
    slot.heads?.clear();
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
