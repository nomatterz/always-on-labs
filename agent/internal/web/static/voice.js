"use strict";

// startCall connects the microphone and the speaker with the agent. on.state gets
// "Connecting", "Listening" or "Speaking", on.part each part of the conversation, and
// on.end an error message if there was one.
function startCall(request, on) {
  const audio = new AudioContext();
  const playing = new Set();
  let playedUntil = 0, ended = false, stream, socket;

  const end = (error) => {
    if (ended) return;
    ended = true;
    stream?.getTracks().forEach((track) => track.stop());
    socket?.close();
    audio.close();
    on.end(error);
  };
  const play = (data) => {
    const samples = new Int16Array(data);
    const buffer = audio.createBuffer(1, samples.length, 24000);
    buffer.getChannelData(0).set(Float32Array.from(samples, (sample) => sample / 32768));
    const source = audio.createBufferSource();
    source.buffer = buffer;
    source.connect(audio.destination);
    source.onended = () => {
      playing.delete(source);
      if (!playing.size && !ended) on.state("Listening");
    };
    playedUntil = Math.max(playedUntil, audio.currentTime);
    source.start(playedUntil);
    playedUntil += buffer.duration;
    playing.add(source);
    on.state("Speaking");
  };
  const quiet = () => {
    playing.forEach((source) => source.stop());
    playedUntil = 0;
  };
  const start = async () => {
    if (!navigator.mediaDevices) throw new Error("This browser gives no microphone to pages without HTTPS. Try Chrome.");
    stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
    if (ended) return stream.getTracks().forEach((track) => track.stop());
    await audio.audioWorklet.addModule("microphone.js");
    if (ended) return;
    socket = new WebSocket(new URL("api/voice", location.href.replace(/^http/, "ws")));
    socket.binaryType = "arraybuffer";
    socket.onopen = () => {
      socket.send(JSON.stringify({ ...request, Rate: audio.sampleRate }));
      const microphone = new AudioWorkletNode(audio, "microphone", { numberOfOutputs: 0 });
      microphone.port.onmessage = ({ data }) => { if (socket.readyState === WebSocket.OPEN) socket.send(data); };
      audio.createMediaStreamSource(stream).connect(microphone);
      on.state("Listening");
    };
    socket.onmessage = ({ data }) => {
      if (ended) return;
      if (typeof data !== "string") return play(data);
      const part = JSON.parse(data);
      if (part.Error) return end(part.Error);
      if (part.Interrupted) quiet();
      on.part(part);
    };
    socket.onclose = () => end("The connection was lost.");
  };
  on.state("Connecting");
  start().catch((err) => end(err.name === "NotAllowedError" ? "The browser does not allow this page to use the microphone." : err.message));
  return { stop: () => end() };
}
