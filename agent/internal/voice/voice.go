// Package voice has what the web page and the voice model exchange in a spoken conversation.
package voice

// Part is a part of a spoken conversation, with only some of the fields set.
type Part struct {
	Audio    []byte `json:"-"`          // to play: 16-bit PCM, 24000 samples a second
	Question string `json:",omitempty"` // what the user said, a few words at a time
	Answer   string `json:",omitempty"` // what the model says, a few words at a time
	ToolCall string `json:",omitempty"`

	Interrupted bool `json:",omitempty"` // the user started to talk, so stop playing
	Done        bool `json:",omitempty"` // the model has finished its answer, or one step on the way to it
}
