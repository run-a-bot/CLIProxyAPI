package api

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/clienterror"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

const (
	maxTranscriptionFile = 20 << 20
	maxTranscriptionBody = 21 << 20
)

func (s *Server) codexTranscription(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTranscriptionBody)
	upload, errRead := readCodexTranscription(c.Request)
	if errRead != nil {
		var oversized *http.MaxBytesError
		if errors.As(errRead, &oversized) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Transcription upload exceeds the size limit"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Expected a multipart audio file and model gpt-transcribe"})
		return
	}

	data, errExec := s.handlers.AuthManager.ExecuteCodexTranscription(c.Request.Context(), upload, c.Request.Header)
	if errExec != nil {
		status := clienterror.HTTPStatusFromErrorOr(errExec, http.StatusBadGateway)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			status = http.StatusBadGateway
		}
		c.JSON(status, gin.H{"error": "Codex transcription failed"})
		return
	}
	c.Data(http.StatusOK, "application/json", data)
}

func readCodexTranscription(req *http.Request) (coreexecutor.AudioTranscription, error) {
	var upload coreexecutor.AudioTranscription
	mediaType, params, errType := mime.ParseMediaType(req.Header.Get("Content-Type"))
	boundary := params["boundary"]
	if errType != nil || mediaType != "multipart/form-data" || boundary == "" || len(boundary) > 70 {
		return upload, errors.New("invalid multipart content type")
	}
	if req.ContentLength > maxTranscriptionBody {
		return upload, &http.MaxBytesError{Limit: maxTranscriptionBody}
	}
	upload.Boundary = boundary
	reader := multipart.NewReader(req.Body, boundary)
	var model string
	for {
		part, errPart := reader.NextPart()
		if errors.Is(errPart, io.EOF) {
			break
		}
		if errPart != nil {
			return upload, errPart
		}
		switch part.FormName() {
		case "file":
			if upload.Filename != "" || part.FileName() == "" {
				return upload, errors.New("expected one named audio file")
			}
			audio, errAudio := io.ReadAll(io.LimitReader(part, maxTranscriptionFile+1))
			if errAudio != nil {
				return upload, errAudio
			}
			if len(audio) > maxTranscriptionFile {
				return upload, &http.MaxBytesError{Limit: maxTranscriptionFile}
			}
			upload.File = audio
			upload.ContentType = part.Header.Get("Content-Type")
			upload.Filename = part.FileName()
		case "model", "prompt":
			value, errValue := io.ReadAll(part)
			if errValue != nil {
				return upload, errValue
			}
			if part.FormName() == "model" {
				model = string(value)
			} else {
				prompt := string(value)
				upload.Prompt = &prompt
			}
		}
	}
	// Count any bytes following the closing boundary toward the request limit.
	if _, errDrain := io.Copy(io.Discard, req.Body); errDrain != nil {
		return upload, errDrain
	}
	if len(upload.File) == 0 || strings.TrimSpace(model) != coreexecutor.CodexTranscriptionModel {
		return upload, errors.New("missing file or unsupported model")
	}
	return upload, nil
}
