package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kevich/lyceum-nstu-schedule/domain"
	"os"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler(t *testing.T) {
	tests := []struct {
		name             string
		inputJsonFile    string
		expectedResponse string
		expectedClass    string // empty: the fetcher must not be called
		expectedDate     string
		mockTime         time.Time
	}{
		{
			name:             "empty first request returns greeting",
			inputJsonFile:    "../test/data/requests/empty_first_request.json",
			expectedResponse: GreetingText,
		},
		{
			name:             "unrecognized command returns error message",
			inputJsonFile:    "../test/data/requests/unrecognized_command.json",
			expectedResponse: UnrecognizedText,
		},
		{
			name:             "what you can do command returns capabilities message",
			inputJsonFile:    "../test/data/requests/what_you_can_do.json",
			expectedResponse: domain.CapabilitiesText,
		},
		{
			name:             "yandex health-check ping returns pong",
			inputJsonFile:    "../test/data/requests/ping.json",
			expectedResponse: PongText,
		},
		{
			name:             "help command returns help message",
			inputJsonFile:    "../test/data/requests/help.json",
			expectedResponse: domain.HelpText,
		},
		{
			name:          "class_and_date intent with relative date returns schedule",
			inputJsonFile: "../test/data/requests/second_request_6a_tomorrow.json",
			expectedClass: "6а",
			expectedDate:  "07.01.2026", // tomorrow from 06.01.2026
			mockTime:      time.Date(2026, 1, 6, 10, 0, 0, 0, time.UTC),
		},
		{
			name:          "class_and_date intent with absolute date returns schedule",
			inputJsonFile: "../test/data/requests/request_6g_klass_6_december.json",
			expectedClass: "6г",
			expectedDate:  "06.12.2026", // absolute date December 6th
			mockTime:      time.Date(2026, 1, 6, 10, 0, 0, 0, time.UTC),
		},
		{
			name:          "class_and_date intent with day_of_week returns schedule",
			inputJsonFile: "../test/data/requests/request_6a_klass_monday.json",
			expectedClass: "6а",
			expectedDate:  "12.01.2026",                                 // next Monday from Wednesday Jan 7, 2026
			mockTime:      time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC), // Wednesday
		},
		{
			name:          "class number as a string slot returns schedule",
			inputJsonFile: "../test/data/requests/request_10_1_tomorrow_string_number.json",
			expectedClass: "10-1",
			expectedDate:  "11.12.2026",
			mockTime:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
		},
		{
			name:          "spoken ordinal class number returns schedule",
			inputJsonFile: "../test/data/requests/request_8a_saturday_spoken_ordinal.json",
			expectedClass: "8а",
			expectedDate:  "12.12.2026",                                   // Saturday after Thursday Dec 10, 2026
			mockTime:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC), // Thursday
		},
		{
			name:          "request the intent did not match is read from the tokens",
			inputJsonFile: "../test/data/requests/request_10_3_friday_no_intent.json",
			expectedClass: "10-3",
			expectedDate:  "11.12.2026",                                   // Friday after Thursday Dec 10, 2026
			mockTime:      time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC), // Thursday 23:00 in Novosibirsk
		},
		{
			name:          "day_of_week naming today returns today",
			inputJsonFile: "../test/data/requests/request_6a_klass_monday.json",
			expectedClass: "6а",
			expectedDate:  "12.01.2026",
			mockTime:      time.Date(2026, 1, 12, 7, 0, 0, 0, time.UTC), // Monday
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := readEvent(t, test.inputJsonFile)

			fetched := false
			handler := NewAliceHandler(func(ctx context.Context, class string, date string) (string, error) {
				fetched = true
				assert.Equal(t, test.expectedClass, class)
				assert.Equal(t, test.expectedDate, date)
				return "schedule for " + class + " on " + date, nil
			})
			if !test.mockTime.IsZero() {
				handler.TimeNowFunc = func() time.Time { return test.mockTime }
			}

			response, err := handler.Handle(context.Background(), event)
			require.NoError(t, err)
			require.NotNil(t, response, "Response should be returned")

			expected := test.expectedResponse
			if test.expectedClass != "" {
				expected = "schedule for " + test.expectedClass + " on " + test.expectedDate
			}
			assert.Equal(t, expected, response.Response.Text)
			assert.Equal(t, test.expectedClass != "", fetched, "fetcher called")
		})
	}
}

func readEvent(t *testing.T, path string) domain.Event {
	t.Helper()
	jsonTextBytes, err := os.ReadFile(path)
	require.NoError(t, err, "Error reading local file")
	var event domain.Event
	require.NoError(t, json.Unmarshal(jsonTextBytes, &event), "failed parsing json")
	return event
}

func TestHandlerReportsFetchError(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	handler := NewAliceHandler(func(ctx context.Context, class string, date string) (string, error) {
		return "", errors.New("site is down")
	})

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, FetchErrorText, response.Response.Text)
}

func TestHandlerPassesContextToFetcher(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "marker")
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	handler := NewAliceHandler(func(ctx context.Context, class string, date string) (string, error) {
		assert.Equal(t, "marker", ctx.Value(key{}))
		return "ok", nil
	})

	_, err := handler.Handle(ctx, event)
	require.NoError(t, err)
}

func TestExtractClassNameNormalisesLetter(t *testing.T) {
	h := NewAliceHandler(nil)
	slots := domain.SlotsClassAndDate{
		ClassNumber:    domain.Slot{Value: float64(6)},
		ClassCharacter: domain.Slot{Value: " А "},
	}
	assert.Equal(t, "6а", h.extractClassName(slots, nil))
}

// The grammar lists class numbers as words, so the slot holds a string such as "10" or "восьмой".
func TestExtractClassNameStringNumber(t *testing.T) {
	h := NewAliceHandler(nil)
	tests := []struct {
		number    interface{}
		character string
		expected  string
	}{
		{"10", "1", "10-1"},
		{" 8 ", "а", "8а"},
		{"11", "три", "11-3"},
		{"восемь", "а", "8а"},
		{"восьмой", "а", "8а"},
		{" Восьмого ", "б", "8б"},
		{"десятом", "2", "10-2"},
		{"одиннадцатый", "три", "11-3"},
		{"третьем", "в", "3в"},
		{"четвёртый", "а", "4а"},
		{"двенадцатый", "а", ""},
		{"восьмой класс", "а", ""},
		{"", "а", ""},
		{nil, "а", ""},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%v %s", tt.number, tt.character), func(t *testing.T) {
			slots := domain.SlotsClassAndDate{
				ClassNumber:    domain.Slot{Value: tt.number},
				ClassCharacter: domain.Slot{Value: tt.character},
			}
			assert.Equal(t, tt.expected, h.extractClassName(slots, nil))
		})
	}
}

// A number word missing from the table falls back to Alice's YANDEX.NUMBER entity on the same token.
func TestExtractClassNameNumberEntityFallback(t *testing.T) {
	h := NewAliceHandler(nil)
	slotTokens := domain.EntityTokens{Start: 4, End: 5}
	number := func(start, end int, value interface{}) domain.Entity {
		return domain.Entity{Type: domain.EntityYandexNumber, Tokens: domain.EntityTokens{Start: start, End: end}, Value: value}
	}
	tests := []struct {
		name     string
		slot     interface{}
		entities []domain.Entity
		expected string
	}{
		{"entity on the slot token", "восьмёрочка", []domain.Entity{number(4, 5, float64(8))}, "8а"},
		{"slot value wins over entity", "седьмой", []domain.Entity{number(4, 5, float64(8))}, "7а"},
		{"entity on another token", "восьмёрочка", []domain.Entity{number(2, 3, float64(8))}, ""},
		{"entity of another type", "восьмёрочка", []domain.Entity{{Type: domain.EntityYandexString, Tokens: slotTokens, Value: "8"}}, ""},
		{"no class number slot", nil, []domain.Entity{number(0, 0, float64(8))}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slots := domain.SlotsClassAndDate{
				ClassNumber:    domain.Slot{Value: tt.slot, Tokens: slotTokens},
				ClassCharacter: domain.Slot{Value: "а"},
			}
			assert.Equal(t, tt.expected, h.extractClassName(slots, tt.entities))
		})
	}
}

func TestExtractClassNameNumericParallel(t *testing.T) {
	h := NewAliceHandler(nil)
	tests := []struct {
		number   float64
		parallel string
		expected string
	}{
		{10, "1", "10-1"},
		{11, " 4 ", "11-4"},
		{10, "9", "10-9"},
		{10, "три", "10-3"},
		{11, "Один", "11-1"},
		{10, "второй", "10-2"},
		{6, "г", "6г"},
	}
	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			slots := domain.SlotsClassAndDate{
				ClassNumber:    domain.Slot{Value: tt.number},
				ClassCharacter: domain.Slot{Value: tt.parallel},
			}
			assert.Equal(t, tt.expected, h.extractClassName(slots, nil))
		})
	}
}

func TestClassNameFromTokens(t *testing.T) {
	dateEntity := func(start, end int) domain.Entity {
		return domain.Entity{Type: domain.EntityYandexDateTime, Tokens: domain.EntityTokens{Start: start, End: end}}
	}
	tests := []struct {
		name     string
		tokens   []string
		entities []domain.Entity
		expected string
	}{
		{"numbered parallel", []string{"10", "3", "на", "пятницу"}, nil, "10-3"},
		{"letter after a lead-in", []string{"скажи", "расписание", "8", "а", "на", "субботу"}, nil, "8а"},
		{"spoken words", []string{"десятый", "три", "на", "завтра"}, nil, "10-3"},
		{"upper-case letter", []string{"6", "Г"}, nil, "6г"},
		{"date tokens are skipped", []string{"на", "6", "декабря", "6", "г"}, []domain.Entity{dateEntity(1, 3)}, "6г"},
		{"number before a date is not a class", []string{"6", "декабря"}, []domain.Entity{dateEntity(0, 2)}, ""},
		{"number out of range", []string{"15", "а"}, nil, ""},
		{"number followed by a word", []string{"8", "класс"}, nil, ""},
		{"no number", []string{"привет", "как", "дела"}, nil, ""},
		{"number is the last token", []string{"на", "8"}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, classNameFromTokens(tt.tokens, tt.entities))
		})
	}
}

func TestDateFromNLU(t *testing.T) {
	h := NewAliceHandler(nil)
	h.TimeNowFunc = func() time.Time { return time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC) } // Thursday
	tomorrow := domain.Entity{
		Type:   domain.EntityYandexDateTime,
		Tokens: domain.EntityTokens{Start: 2, End: 3},
		Value:  map[string]interface{}{"day": float64(1), "day_is_relative": true},
	}
	assert.Equal(t, "11.12.2026", h.dateFromNLU("UTC", []string{"10", "3", "завтра"}, []domain.Entity{tomorrow}))
	assert.Equal(t, "14.12.2026", h.dateFromNLU("UTC", []string{"10", "3", "на", "Понедельник"}, nil))
	assert.Equal(t, "", h.dateFromNLU("UTC", []string{"10", "3"}, nil))
}

func TestResolveDate(t *testing.T) {
	dateSlot := func(values map[string]interface{}) domain.Slot { return domain.Slot{Value: values} }
	tests := []struct {
		name     string
		now      time.Time
		timezone string
		slot     domain.Slot
		expected string
	}{
		{
			name:     "no slot",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     domain.Slot{},
			expected: "",
		},
		{
			name:     "date without year later this year",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     dateSlot(map[string]interface{}{"day": 25.0, "month": 12.0}),
			expected: "25.12.2026",
		},
		{
			name:     "date without year recently passed stays this year",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     dateSlot(map[string]interface{}{"day": 1.0, "month": 12.0}),
			expected: "01.12.2026",
		},
		{
			name:     "date without year long passed means next year",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     dateSlot(map[string]interface{}{"day": 15.0, "month": 1.0}),
			expected: "15.01.2027",
		},
		{
			name:     "explicit year is kept",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     dateSlot(map[string]interface{}{"day": 15.0, "month": 1.0, "year": 2026.0}),
			expected: "15.01.2026",
		},
		{
			name:     "impossible date is rejected",
			now:      time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			slot:     dateSlot(map[string]interface{}{"day": 31.0, "month": 2.0}),
			expected: "",
		},
		{
			name:     "tomorrow uses the user's time zone",
			now:      time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC), // 03:00 on 11.12 in Novosibirsk
			timezone: "Asia/Novosibirsk",
			slot:     dateSlot(map[string]interface{}{"day": 1.0, "day_is_relative": true}),
			expected: "12.12.2026",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewAliceHandler(nil)
			h.TimeNowFunc = func() time.Time { return tt.now }
			assert.Equal(t, tt.expected, h.resolveDate(tt.timezone, tt.slot))
		})
	}
}

func TestFormatDayToAliceResponse(t *testing.T) {
	tests := []struct {
		name        string
		day         string
		daySchedule domain.DaySchedule
		expected    string
	}{
		{
			name: "single lesson",
			day:  "15.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"},
				},
			},
			expected: "15 января будет один урок, начало в 08:30.\n" +
				"1. Математика.\n" +
				"Уроки закончатся в 09:15.",
		},
		{
			name: "multiple lessons",
			day:  "16.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика"},
				},
				{
					{Number: 3, TimeRange: [2]string{"10:20", "11:05"}, Name: "Русский язык"},
				},
			},
			expected: "16 января будет три урока, начало в 08:30.\n" +
				"1. Математика.\n" +
				"2. Физика.\n" +
				"3. Русский язык.\n" +
				"Уроки закончатся в 11:05.",
		},
		{
			name: "lesson with cancelled flag",
			day:  "17.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика", IsCancelled: true},
				},
			},
			expected: "17 января будет один урок, начало в 08:30.\n" +
				"1. Математика.\n" +
				"Уроки закончатся в 09:15.\n" +
				"2-й урок отменён: Физика.",
		},
		{
			name: "lesson with empty name",
			day:  "18.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: ""},
				},
			},
			expected: "18 января будет два урока, начало в 08:30.\n" +
				"1. Математика.\n" +
				"2. нет урока.\n" +
				"Уроки закончатся в 10:10.",
		},
		{
			name: "lesson with multiple groups",
			day:  "19.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Английский язык"},
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Немецкий язык"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Информатика"},
				},
			},
			expected: "19 января будет два урока, начало в 08:30.\n" +
				"1. 1 группа: Английский язык; 2 группа: Немецкий язык.\n" +
				"2. Информатика.\n" +
				"Уроки закончатся в 10:10.",
		},
		{
			name: "five lessons",
			day:  "20.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика"},
				},
				{
					{Number: 3, TimeRange: [2]string{"10:20", "11:05"}, Name: "Русский язык"},
				},
				{
					{Number: 4, TimeRange: [2]string{"11:25", "12:10"}, Name: "История"},
				},
				{
					{Number: 5, TimeRange: [2]string{"12:20", "13:05"}, Name: "Литература"},
				},
			},
			expected: "20 января будет 5 уроков, начало в 08:30.\n" +
				"1. Математика.\n" +
				"2. Физика.\n" +
				"3. Русский язык.\n" +
				"4. История.\n" +
				"5. Литература.\n" +
				"Уроки закончатся в 13:05.",
		},
		{
			name: "all lessons cancelled",
			day:  "21.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "", IsCancelled: true},
				},
			},
			expected: "21 января все уроки отменены.\n" +
				"1. нет урока — урок отменён.",
		},
		{
			name: "multiple groups with cancelled lesson",
			day:  "22.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Английский язык", IsCancelled: true},
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Немецкий язык"},
				},
			},
			expected: "22 января будет один урок, начало в 08:30.\n" +
				"1. 1 группа: Английский язык — урок отменён; 2 группа: Немецкий язык.\n" +
				"Уроки закончатся в 09:15.",
		},
		{
			name: "groups with the same lesson are named once",
			day:  "24.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Труд(технология)"},
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Труд(технология)"},
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Труд(технология)"},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физкультура", IsCancelled: true},
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физкультура", IsCancelled: true},
				},
			},
			expected: "24 января будет один урок, начало в 08:30.\n" +
				"1. Труд(технология), все группы.\n" +
				"Уроки закончатся в 09:15.\n" +
				"2-й урок отменён: Физкультура, все группы.",
		},
		{
			name: "cancelled lessons are excluded from start and end times",
			day:  "23.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика", IsCancelled: true},
				},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика"},
				},
				{
					{Number: 3, TimeRange: [2]string{"10:20", "11:05"}, Name: "История", IsCancelled: true},
				},
			},
			expected: "23 января будет один урок, начало в 09:25.\n" +
				"1-й урок отменён: Математика.\n" +
				"2. Физика.\n" +
				"Уроки закончатся в 10:10.\n" +
				"3-й урок отменён: История.",
		},
		{
			name: "a cancelled lesson between held ones stays in the list",
			day:  "24.12.2026",
			daySchedule: domain.DaySchedule{
				{{Number: 1, TimeRange: [2]string{"8:15", "9:00"}, Name: "Алгебра", IsCancelled: true}},
				{{Number: 2, TimeRange: [2]string{"9:10", "9:55"}, Name: "История"}},
				{{Number: 3, TimeRange: [2]string{"10:05", "10:50"}, Name: "Физика"}},
				{{Number: 7, TimeRange: [2]string{"14:00", "14:45"}, Name: "Разговор о важном", IsCancelled: true}},
				{{Number: 8, TimeRange: [2]string{"14:50", "15:35"}, Name: "Консультация"}},
			},
			expected: "24 декабря будет три урока, начало в 9:10.\n" +
				"1-й урок отменён: Алгебра.\n" +
				"2. История.\n" +
				"3. Физика.\n" +
				"7. Разговор о важном — урок отменён.\n" +
				"8. Консультация.\n" +
				"Уроки закончатся в 15:35.",
		},
		{
			name: "moved lessons say where they came from",
			day:  "24.12.2026",
			daySchedule: domain.DaySchedule{
				{{Number: 1, TimeRange: [2]string{"8:15", "9:00"}, Name: "Алгебра", Teacher: "Гмерина Л.С.", IsCancelled: true}},
				{{Number: 2, TimeRange: [2]string{"9:10", "9:55"}, Name: "История", Teacher: "Соболева К.В.", IsReplaced: true}},
				{{Number: 3, TimeRange: [2]string{"10:15", "11:00"}, Name: "Физика", Teacher: "Зайцева О.", IsReplaced: true}},
				{{Number: 4, TimeRange: [2]string{"11:15", "12:00"}, Name: "Физкультура", Teacher: "Прядухин Д.С."}},
				{{Number: 5, TimeRange: [2]string{"12:10", "12:55"}, Name: "Алгебра", Teacher: "Гмерина Л.С.", IsReplaced: true}},
				{{Number: 6, TimeRange: [2]string{"13:05", "13:50"}, Name: "Разговор о важном", Teacher: "Гмерина Л.С.", IsReplaced: true}},
				{{Number: 7, TimeRange: [2]string{"14:00", "14:40"}, Name: "Разговор о важном", Teacher: "Гмерина Л.С.", IsCancelled: true}},
				{{Number: 8, TimeRange: [2]string{"14:55", "15:35"}, Name: "Консультация", Teacher: "Михайлова В.А."}},
			},
			expected: "24 декабря будет 6 уроков, начало в 9:10.\n" +
				"2. История.\n" +
				"3. Физика.\n" +
				"4. Физкультура.\n" +
				"5. Алгебра — перенесли с 1-го урока.\n" +
				"6. Разговор о важном — перенесли с 7-го урока.\n" +
				"7. Нет урока.\n" +
				"8. Консультация.\n" +
				"Уроки закончатся в 15:35.",
		},
		{
			name: "a moved double lesson pairs period by period",
			day:  "22.12.2026",
			daySchedule: domain.DaySchedule{
				{{Number: 1, TimeRange: [2]string{"8:15", "9:00"}, Name: "Физика", Teacher: "Перфилов М.В.", IsCancelled: true}},
				{{Number: 2, TimeRange: [2]string{"9:10", "9:55"}, Name: "Физика", Teacher: "Перфилов М.В.", IsCancelled: true}},
				{{Number: 3, TimeRange: [2]string{"10:15", "11:00"}, Name: "Физика", Teacher: "Перфилов М.В.", IsReplaced: true}},
				{{Number: 4, TimeRange: [2]string{"11:15", "12:00"}, Name: "Физика", Teacher: "Перфилов М.В.", IsReplaced: true}},
			},
			expected: "22 декабря будет два урока, начало в 10:15.\n" +
				"3. Физика — перенесли с 1-го урока.\n" +
				"4. Физика — перенесли со 2-го урока.\n" +
				"Уроки закончатся в 12:00.",
		},
		{
			name: "a lesson is not moved to a regular one or to another teacher's",
			day:  "23.12.2026",
			daySchedule: domain.DaySchedule{
				{{Number: 1, TimeRange: [2]string{"8:15", "9:00"}, Name: "Алгебра", Teacher: "Гмерина Л.С.", IsCancelled: true}},
				{{Number: 2, TimeRange: [2]string{"9:10", "9:55"}, Name: "Алгебра", Teacher: "Гмерина Л.С."}},
				{{Number: 3, TimeRange: [2]string{"10:15", "11:00"}, Name: "Алгебра", Teacher: "Маркова Н.Г.", IsReplaced: true}},
			},
			expected: "23 декабря будет два урока, начало в 9:10.\n" +
				"1-й урок отменён: Алгебра.\n" +
				"2. Алгебра.\n" +
				"3. Алгебра.\n" +
				"Уроки закончатся в 11:00.",
		},
		{
			name: "cancelled groups before the first lesson are named",
			day:  "26.01.2024",
			daySchedule: domain.DaySchedule{
				{
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Английский язык", IsCancelled: true},
					{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Немецкий язык", IsCancelled: true},
				},
				{{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика"}},
			},
			expected: "26 января будет один урок, начало в 09:25.\n" +
				"1-й урок отменён: 1 группа: Английский язык; 2 группа: Немецкий язык.\n" +
				"2. Физика.\n" +
				"Уроки закончатся в 10:10.",
		},
		{
			name:        "no lessons",
			day:         "25.01.2024",
			daySchedule: domain.DaySchedule{},
			expected:    "25 января уроков нет.",
		},
		{
			name:        "nil schedule",
			day:         "25.01.2024",
			daySchedule: nil,
			expected:    "25 января уроков нет.",
		},
		{
			name: "empty lesson slots are skipped and lessons keep their numbers",
			day:  "26.01.2024",
			daySchedule: domain.DaySchedule{
				{},
				{
					{Number: 2, TimeRange: [2]string{"09:25", "10:10"}, Name: "Физика"},
				},
			},
			expected: "26 января будет один урок, начало в 09:25.\n" +
				"2. Физика.\n" +
				"Уроки закончатся в 10:10.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatDayToAliceResponse(tt.day, tt.daySchedule)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result, "FormatDayToAliceResponse() mismatch")
		})
	}
}

func TestFormatDayToAliceResponseRejectsInvalidDate(t *testing.T) {
	_, err := FormatDayToAliceResponse("not a date", nil)
	assert.Error(t, err)
}

func TestFormatScheduleResponse(t *testing.T) {
	schedule := domain.Schedule{
		"7а": {
			"05.01.2026": {{{Number: 1, TimeRange: [2]string{"08:30", "09:15"}, Name: "Математика"}}},
			"11.01.2026": {},
		},
	}
	tests := []struct {
		name, class, date, expected string
	}{
		{"lessons", "7а", "05.01.2026", "5 января будет один урок, начало в 08:30.\n1. Математика.\nУроки закончатся в 09:15."},
		{"day off", "7а", "11.01.2026", "11 января уроков нет."},
		{"unknown class", "12я", "05.01.2026", "Я не нашла класс 12я в расписании лицея. Назовите номер и букву класса, например: пятый А."},
		{"date not published", "7а", "20.01.2026", "Расписания на 20 января пока нет."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatScheduleResponse(context.Background(), schedule, tt.class, tt.date)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHandlerExitCommandEndsSession(t *testing.T) {
	for _, command := range []string{"хватит", "стоп"} {
		t.Run(command, func(t *testing.T) {
			event := readEvent(t, "../test/data/requests/help.json")
			event.Request.Command = command

			response, err := NewAliceHandler(nil).Handle(context.Background(), event)
			require.NoError(t, err)
			assert.Equal(t, GoodbyeText, response.Response.Text)
			assert.True(t, response.Response.EndSession)
		})
	}
}

func TestHandlerKeepsSessionOpen(t *testing.T) {
	event := readEvent(t, "../test/data/requests/help.json")
	response, err := NewAliceHandler(nil).Handle(context.Background(), event)
	require.NoError(t, err)
	assert.False(t, response.Response.EndSession)
}

func TestReplyTextsFitAliceLimit(t *testing.T) {
	for _, text := range []string{GreetingText, UnrecognizedText, FetchErrorText, GoodbyeText, domain.HelpText, domain.CapabilitiesText} {
		assert.LessOrEqual(t, utf8.RuneCountInString(text), 1024, text)
	}
}

// Alice moderation rejects a skill whose auxiliary commands give the same reply.
func TestHelpRepliesDiffer(t *testing.T) {
	assert.NotEqual(t, domain.HelpText, domain.CapabilitiesText)
	assert.Contains(t, domain.CapabilitiesText, "Новосибирского государственного технического университета")
}

func TestHandlerAnswersTeacherRequest(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_teacher_borisova_tomorrow.json")
	handler := NewAliceHandler(func(ctx context.Context, class string, date string) (string, error) {
		t.Fatalf("class fetcher called for %s", class)
		return "", nil
	})
	handler.TimeNowFunc = func() time.Time { return time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC) }
	handler.TeacherFetcher = func(ctx context.Context, query TeacherQuery, date string) (string, bool, error) {
		assert.Contains(t, query.Words, "борисовой")
		assert.Equal(t, "11.12.2026", date)
		return "teacher schedule", true, nil
	}

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, "teacher schedule", response.Response.Text)
}

func TestHandlerTeacherFallsBackWhenNoTeacherFound(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_teacher_borisova_tomorrow.json")
	handler := NewAliceHandler(nil)
	handler.TeacherFetcher = func(ctx context.Context, query TeacherQuery, date string) (string, bool, error) {
		return "", false, nil
	}

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, UnrecognizedText, response.Response.Text)
}

func TestHandlerTeacherFetchError(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_teacher_borisova_tomorrow.json")
	handler := NewAliceHandler(nil)
	handler.TeacherFetcher = func(ctx context.Context, query TeacherQuery, date string) (string, bool, error) {
		return "", false, errors.New("site is down")
	}

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, FetchErrorText, response.Response.Text)
}

func TestHandlerPrefersClassOverTeacher(t *testing.T) {
	event := readEvent(t, "../test/data/requests/request_6a_klass_monday.json")
	handler := NewAliceHandler(func(ctx context.Context, class string, date string) (string, error) {
		return "class schedule", nil
	})
	handler.TeacherFetcher = func(ctx context.Context, query TeacherQuery, date string) (string, bool, error) {
		t.Fatal("teacher fetcher called for a class request")
		return "", false, nil
	}

	response, err := handler.Handle(context.Background(), event)
	require.NoError(t, err)
	assert.Equal(t, "class schedule", response.Response.Text)
}
