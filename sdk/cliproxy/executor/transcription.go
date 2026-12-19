package executor

const (
	TranscriptionPath       = "/v1/audio/transcriptions"
	CodexTranscriptionModel = "gpt-transcribe"
)

// AudioTranscription is the bounded multipart upload after HTTP validation.
type AudioTranscription struct {
	Boundary    string
	File        []byte
	ContentType string
	Filename    string
	Prompt      *string
}
