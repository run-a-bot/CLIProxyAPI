package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

type transcriptionTransport func(*http.Request) (*http.Response, error)

func (transport transcriptionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func (transport transcriptionTransport) RoundTripperFor(*auth.Auth) http.RoundTripper {
	return transport
}

func TestCodexTranscription(t *testing.T) {
	for _, firstStatus := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(firstStatus), func(t *testing.T) {
			server := newTestServer(t)
			models := []config.PayloadModelRule{{Name: coreexecutor.CodexTranscriptionModel, Protocol: "codex"}}
			wantModel, wantPrompt := coreexecutor.CodexTranscriptionModel, "Vocabulary hint"
			if firstStatus == http.StatusTooManyRequests {
				server.cfg.Payload.Override = []config.PayloadRule{{Models: models, Params: map[string]any{"model": "configured-model"}}}
				server.cfg.Payload.Filter = []config.PayloadFilterRule{{Models: models, Params: []string{"prompt"}}}
				wantModel, wantPrompt = "configured-model", ""
			}
			manager := server.handlers.AuthManager
			manager.RegisterExecutor(executor.NewCodexAutoExecutor(server.cfg))
			for idx, id := range []string{"api-key", "first-oauth", "second-oauth"} {
				credential := &auth.Auth{
					ID: id, Provider: "codex", Status: auth.StatusActive,
					Attributes: map[string]string{"priority": strconv.Itoa(3 - idx)},
					Metadata:   map[string]any{"access_token": id + "-token", "account_id": id + "-account", "email": id + "@example.test"},
				}
				if id == "api-key" {
					credential.Attributes["api_key"] = "excluded-key"
				}
				if _, errRegister := manager.Register(context.Background(), credential); errRegister != nil {
					t.Fatal(errRegister)
				}
			}

			const audio = "test-audio-bytes"
			const boundary = "bb-upload-boundary"
			var attempts []string
			manager.SetRoundTripperProvider(transcriptionTransport(func(req *http.Request) (*http.Response, error) {
				token := req.Header.Get("Authorization")
				attempts = append(attempts, token)
				if req.URL.String() != "https://chatgpt.com/backend-api/transcribe" || req.Method != http.MethodPost {
					t.Errorf("unexpected upstream request: %s %s", req.Method, req.URL)
				}
				account := strings.TrimSuffix(strings.TrimPrefix(token, "Bearer "), "-token") + "-account"
				if req.Header.Get("Chatgpt-Account-Id") != account || req.Header.Get("Originator") == "" {
					t.Error("missing Codex headers")
				}
				if !strings.HasSuffix(req.Header.Get("Content-Type"), "boundary="+boundary) {
					t.Errorf("unexpected content type %q", req.Header.Get("Content-Type"))
				}
				if errForm := req.ParseMultipartForm(1 << 20); errForm != nil {
					return nil, errForm
				}
				file, header, errFile := req.FormFile("file")
				if errFile != nil {
					return nil, errFile
				}
				defer func() { _ = file.Close() }()
				actual, errRead := io.ReadAll(file)
				if errRead != nil || string(actual) != audio || header.Filename != "voice.webm" {
					t.Errorf("unexpected audio upload: %v", errRead)
				}
				if req.FormValue("model") != wantModel || req.FormValue("prompt") != wantPrompt || wantPrompt == "" && req.MultipartForm.Value["prompt"] != nil {
					t.Errorf("payload rules were not applied to upstream form: %v", req.MultipartForm.Value)
				}
				status, body := http.StatusOK, `{"text":"hello"}`
				if token == "Bearer first-oauth-token" {
					status = firstStatus
					body = `{"error":{"message":"first-oauth-token first-oauth-account test-audio-bytes"}}`
					if status == http.StatusTooManyRequests {
						body = `{"error":{"type":"usage_limit_reached","resets_in_seconds":3600}}`
					}
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			}))

			req := newTranscriptionTestRequest(t, boundary, strings.NewReader(audio), "test-key")
			out := httptest.NewRecorder()
			server.engine.ServeHTTP(out, req)
			if out.Code != http.StatusOK || ojson.GetBytes(out.Body.Bytes(), "text").String() != "hello" {
				t.Fatalf("status %d, body %s", out.Code, out.Body)
			}
			if got := strings.Join(attempts, ","); got != "Bearer first-oauth-token,Bearer second-oauth-token" {
				t.Fatalf("upstream attempts %q", got)
			}
			if firstStatus == http.StatusTooManyRequests {
				first, _ := manager.GetByID("first-oauth")
				if first.Quota.NextRecoverAt.IsZero() {
					t.Error("quota failure did not cool the Codex credential")
				}
			}
		})
	}
}

func TestCodexTranscriptionValidation(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct {
		name, key string
		audio     io.Reader
		status    int
	}{
		{name: "unauthenticated", audio: strings.NewReader("audio"), status: http.StatusUnauthorized},
		{name: "wrong key", key: "wrong", audio: strings.NewReader("audio"), status: http.StatusUnauthorized},
		{name: "no file", key: "test-key", status: http.StatusBadRequest},
		{name: "file too large", key: "test-key", audio: bytes.NewReader(make([]byte, maxTranscriptionFile+1)), status: http.StatusRequestEntityTooLarge},
		{name: "no OAuth pool", key: "test-key", audio: strings.NewReader("audio"), status: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := newTranscriptionTestRequest(t, "bb-upload-boundary", tc.audio, tc.key)
			out := httptest.NewRecorder()
			server.engine.ServeHTTP(out, req)
			if out.Code != tc.status {
				t.Errorf("status %d, want %d: %s", out.Code, tc.status, out.Body)
			}
		})
	}
}

func newTranscriptionTestRequest(t *testing.T, boundary string, audio io.Reader, apiKey string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.SetBoundary(boundary); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"model": coreexecutor.CodexTranscriptionModel, "prompt": "Vocabulary hint"} {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if audio != nil {
		part, err := writer.CreateFormFile("file", "voice.webm")
		if err != nil {
			t.Fatal(err)
		}
		if _, errCopy := io.Copy(part, audio); errCopy != nil {
			t.Fatal(errCopy)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, coreexecutor.TranscriptionPath, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if apiKey != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))
	}
	return req
}

type transcriptionRefreshExecutor struct {
	*executor.CodexAutoExecutor
	refreshCalls int
}

func (e *transcriptionRefreshExecutor) Refresh(_ context.Context, selected *auth.Auth) (*auth.Auth, error) {
	e.refreshCalls++
	selected.Metadata["access_token"] = "refreshed-token"
	return selected, nil
}

func TestCodexTranscriptionRefreshesUnauthorizedOAuth(t *testing.T) {
	server := newTestServer(t)
	manager := server.handlers.AuthManager
	refresh := &transcriptionRefreshExecutor{CodexAutoExecutor: executor.NewCodexAutoExecutor(server.cfg)}
	manager.RegisterExecutor(refresh)
	if _, errRegister := manager.Register(context.Background(), &auth.Auth{
		ID: "oauth", Provider: "codex", Status: auth.StatusActive,
		Metadata: map[string]any{"access_token": "expired-token", "refresh_token": "refresh-token", "email": "oauth@example.test"},
	}); errRegister != nil {
		t.Fatal(errRegister)
	}
	var attempts []string
	manager.SetRoundTripperProvider(transcriptionTransport(func(req *http.Request) (*http.Response, error) {
		token := req.Header.Get("Authorization")
		attempts = append(attempts, token)
		if token == "Bearer refreshed-token" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"text":"hello"}`))}, nil
		}
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"token_expired","message":"Expired token"}}`)),
		}, nil
	}))
	out := httptest.NewRecorder()
	server.engine.ServeHTTP(out, newTranscriptionTestRequest(t, "bb-upload-boundary", strings.NewReader("audio"), "test-key"))
	if out.Code != http.StatusOK || refresh.refreshCalls != 1 || strings.Join(attempts, ",") != "Bearer expired-token,Bearer refreshed-token" {
		t.Fatalf("status %d, refreshes %d, attempts %v, response %s", out.Code, refresh.refreshCalls, attempts, out.Body)
	}
}
