package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/MoeForge/moego/ojson"
	codexauth "github.com/router-for-me/CLIProxyAPI/v8/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

const codexTranscriptionURL = "https://chatgpt.com/backend-api/transcribe"

func (e *CodexAutoExecutor) TranscribeCodexAudio(ctx context.Context, auth *cliproxyauth.Auth, upload coreexecutor.AudioTranscription, opts coreexecutor.Options) ([]byte, error) {
	return e.httpExec.TranscribeCodexAudio(ctx, auth, upload, opts)
}

func (e *CodexExecutor) TranscribeCodexAudio(ctx context.Context, auth *cliproxyauth.Auth, upload coreexecutor.AudioTranscription, opts coreexecutor.Options) (_ []byte, err error) {
	const model = coreexecutor.CodexTranscriptionModel
	reporter := helps.NewExecutorUsageReporter(ctx, e, model, auth)
	defer reporter.TrackFailure(ctx, &err)

	token, _ := auth.Metadata["access_token"].(string)
	if strings.TrimSpace(token) == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "Codex OAuth access token unavailable"}
	}
	body, contentType, errBody := e.codexTranscriptionBody(auth, upload, opts)
	if errBody != nil {
		return nil, statusErr{code: http.StatusBadRequest, msg: "Invalid transcription payload"}
	}
	req, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, codexTranscriptionURL, body)
	if errRequest != nil {
		return nil, statusErr{code: http.StatusBadGateway, msg: "Could not create Codex transcription request"}
	}
	applyCodexHeadersWithSIWC(req, auth, false, token, false, e.cfg, make(http.Header))
	req.Header.Set("Content-Type", contentType)

	idToken, _ := auth.Metadata["id_token"].(string)
	for _, raw := range []string{token, idToken} {
		if claims, errClaims := codexauth.ParseJWTToken(raw); errClaims == nil && claims.CodexAuthInfo.ChatgptAccountIsFedramp {
			req.Header.Set("X-OpenAI-Fedramp", "true")
			break
		}
	}

	client := helps.NewUtlsHTTPClient(ctx, e.cfg, auth, 0)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, errDo := client.Do(req)
	if errDo != nil {
		return nil, statusErr{code: http.StatusBadGateway, msg: "Codex transcription connection failed"}
	}
	defer func() { _ = resp.Body.Close() }()

	const responseLimit = 1 << 20
	data, errRead := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if errRead != nil || len(data) > responseLimit {
		return nil, statusErr{code: http.StatusBadGateway, msg: "Could not read Codex transcription response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || isCodexUsageLimitError(data) || isCodexAccountQuotaError(data) {
		upstreamErr := newCodexStatusErrWithHeaders(resp.StatusCode, resp.Header, data)
		upstreamErr.msg = "Codex transcription upstream returned " + http.StatusText(upstreamErr.code)
		if upstreamErr.code < 400 {
			upstreamErr.code = http.StatusBadGateway
		}
		return nil, upstreamErr
	}
	text := ojson.GetBytesNoCopy(data, "text")
	if !ojson.ValidBytes(data) || text.Type != ojson.String {
		return nil, statusErr{code: http.StatusBadGateway, msg: "Invalid Codex transcription response"}
	}
	output := ojson.NewDocString("{}")
	_ = output.Set("text", text.String())
	reporter.EnsurePublished(ctx)
	return output.Bytes(), nil
}

func (e *CodexExecutor) codexTranscriptionBody(auth *cliproxyauth.Auth, upload coreexecutor.AudioTranscription, opts coreexecutor.Options) (*bytes.Reader, string, error) {
	const model = coreexecutor.CodexTranscriptionModel
	doc := ojson.NewDocString("{}")
	_ = doc.Set("model", model)
	_ = doc.Set("file", upload.Filename)
	if upload.Prompt != nil {
		_ = doc.Set("prompt", *upload.Prompt)
	}
	finalize := helps.NewPayloadFinalizer(e.cfg, e.Identifier(), model, "codex", "", nil, coreexecutor.Request{Model: model}, opts, auth)
	finalize.FinalizeDoc(doc)

	filename := doc.Get("file")
	if filename.Type != ojson.String || strings.TrimSpace(filename.String()) == "" {
		return nil, "", fmt.Errorf("transcription requires an audio file")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if errBoundary := writer.SetBoundary(upload.Boundary); errBoundary != nil {
		return nil, "", errBoundary
	}
	var errWrite error
	ojson.ParseBytes(doc.Bytes()).ForEach(func(key, value ojson.Result) bool {
		name := key.String()
		if name == "file" {
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": filename.String()}))
			contentType := upload.ContentType
			if _, _, errType := mime.ParseMediaType(contentType); errType != nil {
				contentType = "application/octet-stream"
			}
			header.Set("Content-Type", contentType)
			var part io.Writer
			part, errWrite = writer.CreatePart(header)
			if errWrite == nil {
				_, errWrite = part.Write(upload.File)
			}
		} else {
			if strings.ContainsAny(name, "\r\n") {
				errWrite = fmt.Errorf("invalid transcription field")
			} else {
				errWrite = writer.WriteField(name, value.String())
			}
		}
		return errWrite == nil
	})
	if errWrite != nil {
		return nil, "", errWrite
	}
	if errClose := writer.Close(); errClose != nil {
		return nil, "", errClose
	}
	return bytes.NewReader(body.Bytes()), writer.FormDataContentType(), nil
}
