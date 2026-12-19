package auth

import (
	"context"
	"net/http"
	"time"

	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

type codexTranscriber interface {
	TranscribeCodexAudio(context.Context, *Auth, coreexecutor.AudioTranscription, coreexecutor.Options) ([]byte, error)
}

// ExecuteCodexTranscription selects local Codex OAuth credentials without adding
// the transcription model to the chat model registry.
func (m *Manager) ExecuteCodexTranscription(ctx context.Context, upload coreexecutor.AudioTranscription, headers http.Header) ([]byte, error) {
	const provider = "codex"
	if m == nil || m.HomeEnabled() {
		return nil, &Error{HTTPStatus: http.StatusServiceUnavailable, Message: "Local Codex OAuth pool unavailable"}
	}
	scope := m.beginInFlight(provider)
	defer scope.end()
	ctx = withRequiredAuthKind(contextWithInFlightScope(ctx, scope), AuthKindOAuth)
	ctx = WithCodexClientRequest(ctx, true)
	opts := coreexecutor.Options{
		Headers:  headers,
		Metadata: map[string]any{coreexecutor.RequestPathMetadataKey: coreexecutor.TranscriptionPath},
	}
	tried := make(map[string]struct{})
	limit := m.MaxRetryCredentials()
	var lastErr error
	for limit <= 0 || len(tried) < limit {
		if errCtx := ctx.Err(); errCtx != nil {
			return nil, errCtx
		}
		selected, executor, errPick := m.pickNextLegacy(ctx, provider, "", opts, tried)
		if errPick != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, &Error{HTTPStatus: http.StatusServiceUnavailable, Message: "No eligible Codex OAuth credential"}
		}
		transcriber, ok := executor.(codexTranscriber)
		if !ok || selected == nil || selected.AuthKind() != AuthKindOAuth {
			return nil, &Error{HTTPStatus: http.StatusServiceUnavailable, Message: "Codex transcription executor unavailable"}
		}
		tried[selected.ID] = struct{}{}
		execCtx := m.WithAuthTransport(ctx, selected)
		started, sequence := time.Now(), m.nextExecutionSeq()
		data, errExec := transcriber.TranscribeCodexAudio(execCtx, selected, upload, opts)
		if errCtx := ctx.Err(); errCtx != nil {
			return nil, errCtx
		}
		refreshed, retry, errRefresh := m.refreshAfterUnauthorizedForRequest(execCtx, selected, errExec, false)
		if errRefresh != nil {
			return nil, errRefresh
		}
		if retry {
			selected = refreshed
			execCtx = m.WithAuthTransport(ctx, selected)
			started, sequence = time.Now(), m.nextExecutionSeq()
			data, errExec = transcriber.TranscribeCodexAudio(execCtx, selected, upload, opts)
			if errCtx := ctx.Err(); errCtx != nil {
				return nil, errCtx
			}
		}
		if errExec == nil {
			// A transcription response has no model quota watermark.
			return data, nil
		}

		status := statusCodeFromError(errExec)
		if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusTooManyRequests && status < 500 {
			return nil, errExec
		}
		m.MarkResult(execCtx, Result{
			AuthID: selected.ID, Provider: provider, Error: resultErrorFromError(errExec),
			RetryAfter: retryAfterFromError(errExec), CredentialScope: isCredentialScopedError(errExec),
			AccessToken: authAccessTokenForRequest(ctx, selected, nil), RefreshToken: authRefreshToken(selected),
			CredentialVersion: selected.CredentialVersion, RegistrationEpoch: selected.RegistrationEpoch,
			SkipQuotaObservation: true, StartedAt: started, ExecutionSeq: sequence,
		})
		lastErr = errExec
	}
	return nil, lastErr
}
