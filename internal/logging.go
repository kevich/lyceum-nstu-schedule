package internal

import (
	"context"
	"io"
	"log/slog"
	"sort"

	"kevich/lyceum-nstu-schedule/domain"
)

// NewJSONLogger writes one JSON object per line. Yandex Cloud Logging takes the
// "level" and "msg" fields of such a line as the entry's level and message and keeps
// the other fields as its JSON payload, so failed requests can be filtered by level
// and replayed from the logged utterance and slots.
func NewJSONLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, nil))
}

type loggerKey struct{}

// ContextWithLogger returns a context carrying the logger of the current request.
func ContextWithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, logger)
}

// LoggerFromContext returns the request logger stored in ctx, or slog.Default().
func LoggerFromContext(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok && logger != nil {
		return logger
	}
	return slog.Default()
}

// requestAttrs describes an Alice request well enough to reproduce how it was understood.
// The user id is left out: the session id is enough to group the messages of a dialog.
func requestAttrs(event domain.Event) slog.Attr {
	return slog.Group("request",
		slog.String("session_id", event.Session.SessionID),
		slog.Int("message_id", event.Session.MessageID),
		slog.String("type", string(event.Request.Type)),
		slog.String("command", event.Request.Command),
		slog.String("utterance", event.Request.OriginalUtterance),
		slog.Any("tokens", event.Request.NLU.Tokens),
		slog.Any("entities", event.Request.NLU.Entities),
		slog.Any("slots", event.Request.NLU.Intents.ClassAndDate.Slots),
		slog.String("timezone", event.Meta.Timezone),
		// Tells the developer console (which runs the draft grammar) from real devices.
		slog.String("client_id", event.Meta.ClientID),
	)
}

func classNames(schedule domain.Schedule) []string {
	names := make([]string, 0, len(schedule))
	for name := range schedule {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
