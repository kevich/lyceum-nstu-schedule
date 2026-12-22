package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"kevich/lyceum-nstu-schedule/domain"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// logEntries parses the JSON lines written by NewJSONLogger.
func logEntries(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
		entries = append(entries, entry)
	}
	return entries
}

func handlerWithLog(fetcher ScheduleFetcher) (*AliceHandler, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	handler := NewAliceHandler(fetcher)
	handler.Logger = NewJSONLogger(buf)
	handler.TimeNowFunc = func() time.Time { return time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC) }
	return handler, buf
}

func TestHandlerLogsFetchError(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	handler, buf := handlerWithLog(func(ctx context.Context, class string, date string) (string, error) {
		return "", errors.New("site is down")
	})

	_, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)

	entries := logEntries(t, buf)
	require.Len(t, entries, 1)
	assert.Equal(t, "ERROR", entries[0]["level"])
	assert.Equal(t, "schedule request failed", entries[0]["msg"])
	assert.Equal(t, "site is down", entries[0]["error"])
	assert.Equal(t, "6а", entries[0]["class"])
	assert.Equal(t, "12.01.2026", entries[0]["date"])
	request := entries[0]["request"].(map[string]any)
	assert.Equal(t, event.Session.SessionID, request["session_id"])
	assert.Equal(t, event.Request.OriginalUtterance, request["utterance"])
	assert.NotContains(t, buf.String(), event.Session.UserID, "user id is not logged")
}

func TestHandlerLogsUnrecognizedRequest(t *testing.T) {
	event := readEvent(t, "../test/data/requests/unrecognized_command.json")
	handler, buf := handlerWithLog(nil)

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, UnrecognizedText, response.Response.Text)

	entries := logEntries(t, buf)
	require.Len(t, entries, 1)
	assert.Equal(t, "WARN", entries[0]["level"])
	assert.Equal(t, "request not understood", entries[0]["msg"])
	assert.Equal(t, "class or teacher not recognized", entries[0]["reason"])
	request := entries[0]["request"].(map[string]any)
	assert.Equal(t, "привет как дела", request["utterance"])
	assert.Equal(t, []any{"привет", "как", "дела"}, request["tokens"])
	assert.Equal(t, event.Meta.ClientID, request["client_id"])
	assert.NotEmpty(t, request["client_id"])
}

func TestHandlerLogsUnrecognizedDate(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	event.Request.NLU.Intents.ClassAndDate.Slots.DayOfWeek.Value = "послезавтрашний"
	event.Request.NLU.Tokens[3] = "послезавтрашний" // the token fallback must not find a weekday either
	handler, buf := handlerWithLog(func(ctx context.Context, class string, date string) (string, error) {
		t.Fatal("fetcher must not be called without a date")
		return "", nil
	})

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, UnrecognizedText, response.Response.Text)

	entries := logEntries(t, buf)
	require.Len(t, entries, 1)
	assert.Equal(t, "date not recognized", entries[0]["reason"])
	assert.Equal(t, "6а", entries[0]["class"])
}

func TestHandlerLogsUnrecognizedLaunchCommand(t *testing.T) {
	event := readEvent(t, "../test/data/requests/unrecognized_command.json")
	event.Session.MessageID = 0
	handler, buf := handlerWithLog(nil)

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, GreetingText, response.Response.Text)
	require.Len(t, logEntries(t, buf), 1)
}

func TestHandlerDoesNotLogAnsweredRequests(t *testing.T) {
	for _, path := range []string{
		"../test/data/requests/empty_first_request.json",
		"../test/data/requests/help.json",
		"../test/data/requests/ping.json",
		"../test/data/requests/request_6a_klass_monday.json",
	} {
		t.Run(path, func(t *testing.T) {
			handler, buf := handlerWithLog(func(ctx context.Context, class string, date string) (string, error) {
				return "ok", nil
			})
			_, err := handler.Handle(context.Background(), readEvent(t, path))
			require.NoError(t, err)
			assert.Empty(t, buf.String())
		})
	}
}

func TestHandlerRecoversFromPanic(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	handler, buf := handlerWithLog(func(ctx context.Context, class string, date string) (string, error) {
		panic("boom")
	})

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, InternalErrorText, response.Response.Text)
	assert.False(t, response.Response.EndSession)
	assert.Equal(t, event.Session.SessionID, response.Session.SessionID)

	entries := logEntries(t, buf)
	require.Len(t, entries, 1)
	assert.Equal(t, "ERROR", entries[0]["level"])
	assert.Equal(t, "request panicked", entries[0]["msg"])
	assert.Equal(t, "boom", entries[0]["panic"])
	assert.Contains(t, entries[0]["stack"], "logging_test.go")
}

func TestFormatScheduleResponseLogsMissingClassAndDate(t *testing.T) {
	schedule := domain.Schedule{
		"7а": {"05.01.2026": {}},
		"5б": {},
	}
	buf := &bytes.Buffer{}
	ctx := ContextWithLogger(context.Background(), NewJSONLogger(buf))

	_, err := FormatScheduleResponse(ctx, schedule, "10т", "05.01.2026")
	require.NoError(t, err)
	_, err = FormatScheduleResponse(ctx, schedule, "7а", "20.01.2026")
	require.NoError(t, err)
	_, err = FormatScheduleResponse(ctx, schedule, "7а", "05.01.2026")
	require.NoError(t, err)

	entries := logEntries(t, buf)
	require.Len(t, entries, 2)
	assert.Equal(t, "class not in schedule", entries[0]["msg"])
	assert.Equal(t, "10т", entries[0]["class"])
	assert.Equal(t, []any{"5б", "7а"}, entries[0]["known_classes"])
	assert.Equal(t, "date not in schedule", entries[1]["msg"])
	assert.Equal(t, "20.01.2026", entries[1]["date"])
}

func TestLoggerFromContextFallsBackToDefault(t *testing.T) {
	assert.NotNil(t, LoggerFromContext(context.Background()))
}
