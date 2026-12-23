package web

import (
	"context"
	"errors"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/voice"
)

// TalkFunc holds a spoken conversation until ctx ends or the microphone is closed. about
// and chat are as for AnswerFunc. The microphone gives 16-bit PCM audio with rate samples a
// second. say gets each part of what the user and the model say.
type TalkFunc func(ctx context.Context, about *store.Record, chat []string, rate int, microphone <-chan []byte, say func(voice.Part)) error

// readVoiceRequest reads the first message of a spoken conversation. The others are audio.
func readVoiceRequest(ctx context.Context, conn *websocket.Conn) (chatRequest, error) {
	var in chatRequest
	if err := wsjson.Read(ctx, conn, &in); err != nil || in.Rate < 8000 || in.Rate > 192000 {
		return in, errors.New("invalid voice request")
	}
	return in, nil
}

// converse connects the browser with talk.
func converse(ctx context.Context, conn *websocket.Conn, in chatRequest, records *store.Store, talk TalkFunc) error {
	about, ok := in.about(records)
	if !ok {
		return errors.New(gone)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	microphone := make(chan []byte)
	go func() {
		defer close(microphone)
		for {
			_, audio, err := conn.Read(ctx)
			if err != nil {
				return // the user hung up
			}
			select {
			case microphone <- audio:
			case <-ctx.Done():
				return
			}
		}
	}()
	return talk(ctx, about, in.Chat, in.Rate, microphone, func(part voice.Part) {
		// A failed write also ends the reads above, and with them the conversation.
		if part.Audio != nil {
			_ = conn.Write(ctx, websocket.MessageBinary, part.Audio)
			return
		}
		_ = wsjson.Write(ctx, conn, part)
	})
}
