// Runs in the audio thread: turns what the microphone hears into 16-bit PCM.
registerProcessor("microphone", class extends AudioWorkletProcessor {
  samples = new Int16Array(Math.round(sampleRate / 10)); // a tenth of a second
  used = 0;

  process([[channel]]) {
    for (const sample of channel ?? []) {
      this.samples[this.used++] = Math.max(-1, Math.min(1, sample)) * 32767;
      if (this.used === this.samples.length) {
        this.port.postMessage(this.samples.slice().buffer);
        this.used = 0;
      }
    }
    return true;
  }
});
