package internal

import (
	"context"
	"encoding/json"
	"kevich/lyceum-nstu-schedule/domain"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSurnameForms(t *testing.T) {
	tests := []struct {
		surname string
		form    string
		matches bool
	}{
		{"борисова", "борисовой", true},
		{"борисова", "борисову", true},
		{"литвяков", "литвякова", true},
		{"литвяков", "литвяковым", true},
		{"зимина", "зиминой", true},
		{"катунин", "катунина", true},
		{"корчмит", "корчмита", true},
		{"муль", "муля", true},
		{"победа", "победы", true},
		{"грищенко", "грищенко", true},
		{"грищенко", "грищенка", false},
		{"белых", "белыха", false},
		{"борисенко", "борисовой", false},
	}
	for _, tt := range tests {
		t.Run(tt.surname+"/"+tt.form, func(t *testing.T) {
			assert.Equal(t, tt.matches, contains(surnameForms(tt.surname), tt.form))
		})
	}
}

func contains(items []string, item string) bool {
	for _, i := range items {
		if i == item {
			return true
		}
	}
	return false
}

func TestFindTeachers(t *testing.T) {
	teachers := []string{"Борисова И.В.", "Борисенко Н.С.", "Орлов И.В.", "Орлова А.А.", "Грачева  О.Н.", "Физкультура 10",
		"Цысс Е.С.", "Кондратьева И.Г."}
	tests := []struct {
		name     string
		query    TeacherQuery
		expected []string
	}{
		{"declined surname", TeacherQuery{Words: []string{"расписание", "борисовой", "на", "завтра"}}, []string{"Борисова И.В."}},
		{"capitalised with ё", TeacherQuery{Words: []string{"Грачёвой"}}, []string{"Грачева  О.Н."}},
		{"no teacher", TeacherQuery{Words: []string{"что", "на", "завтра"}}, nil},
		{"entries without initials are not teachers", TeacherQuery{Words: []string{"физкультура"}}, nil},
		{"namesakes", TeacherQuery{Words: []string{"орлова"}}, []string{"Орлов И.В.", "Орлова А.А."}},
		{"namesakes told apart by the name", TeacherQuery{Words: []string{"орлова"}, FirstName: "анна", Patronymic: "александровна"}, []string{"Орлова А.А."}},
		{"female form names one", TeacherQuery{Words: []string{"орловой"}}, []string{"Орлова А.А."}},
		{"misheard ы and double letter", TeacherQuery{Words: []string{"расписание", "цисс"}}, []string{"Цысс Е.С."}},
		{"misheard single letter", TeacherQuery{Words: []string{"цис"}}, []string{"Цысс Е.С."}},
		{"misheard ending", TeacherQuery{Words: []string{"кондратьево", "на", "сегодня"}}, []string{"Кондратьева И.Г."}},
		{"exact form wins over sound-alike", TeacherQuery{Words: []string{"цысс", "кондратьево"}}, []string{"Цысс Е.С."}},
		{"name fitting nobody keeps all", TeacherQuery{Words: []string{"орлова"}, FirstName: "мария"}, []string{"Орлов И.В.", "Орлова А.А."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, FindTeachers(teachers, tt.query))
		})
	}
}

func TestTeacherQueryFromNLU(t *testing.T) {
	nlu := domain.RequestNLU{
		Tokens: []string{"расписание", "ирины", "викторовны", "борисовой"},
		Entities: []domain.Entity{{
			Type:  domain.EntityYandexFio,
			Value: map[string]interface{}{"first_name": "ирина", "patronymic_name": "викторовна", "last_name": "борисова"},
		}},
	}
	query := teacherQueryFromNLU(nlu)
	assert.Equal(t, TeacherQuery{
		Words:      []string{"расписание", "ирины", "викторовны", "борисовой", "борисова"},
		FirstName:  "ирина",
		Patronymic: "викторовна",
	}, query)
}

func TestFormatTeacherResponse(t *testing.T) {
	time := func(start, end string) [2]string { return [2]string{start, end} }
	schedule := domain.Schedule{
		"10-1": {
			"05.01.2026": {
				{{Number: 1, TimeRange: time("08:30", "09:15"), Name: "Физика", Teacher: "Грищенко В.В.", RoomNumber: "214"}},
				{
					{Number: 2, TimeRange: time("09:25", "10:10"), Name: "Информатика", Teacher: "Орлов И.В.", RoomNumber: "301"},
					{Number: 2, TimeRange: time("09:25", "10:10"), Name: "Физика лаб", Teacher: "Грищенко В.В.", RoomNumber: "лаб"},
				},
				{{Number: 4, TimeRange: time("11:15", "12:00"), Name: "Физика", Teacher: "Грищенко В.В.", RoomNumber: "214", IsCancelled: true}},
			},
			"11.01.2026": {},
		},
		"10-2": {
			"05.01.2026": {
				{{Number: 2, TimeRange: time("09:25", "10:10"), Name: "Физика лаб", Teacher: "Грищенко В.В.", RoomNumber: "лаб"}},
				{{Number: 5, TimeRange: time("12:10", "12:55"), Name: "Астрономия", Teacher: "Грищенко В.В.", RoomNumber: "214", IsReplaced: true}},
			},
		},
		"7а": {
			"05.01.2026": {{{Number: 1, TimeRange: time("08:30", "09:15"), Name: "Математика", Teacher: "Орлова А.А."}}},
		},
	}
	tests := []struct {
		name, date string
		words      []string
		expected   string
		found      bool
	}{
		{
			name:  "lessons across classes, shared and cancelled",
			date:  "05.01.2026",
			words: []string{"грищенко"},
			found: true,
			expected: "Грищенко В.В., 5 января: три урока, начало в 08:30.\n" +
				"1-й урок в 08:30 — 10-1, Физика, кабинет 214.\n" +
				"2-й урок в 09:25 — 10-1 и 10-2, Физика лаб, кабинет лаб.\n" +
				"4-й урок в 11:15 — 10-1, Физика, кабинет 214 — отменён.\n" +
				"5-й урок в 12:10 — 10-2, Астрономия, кабинет 214.\n" +
				"Уроки закончатся в 12:55.",
		},
		{
			name:     "lesson without a room",
			date:     "05.01.2026",
			words:    []string{"орловой"},
			found:    true,
			expected: "Орлова А.А., 5 января: один урок, начало в 08:30.\n1-й урок в 08:30 — 7а, Математика.\nУроки закончатся в 09:15.",
		},
		{
			name:     "day off",
			date:     "11.01.2026",
			words:    []string{"грищенко"},
			found:    true,
			expected: "Грищенко В.В., 11 января: уроков нет.",
		},
		{
			name:     "date not published",
			date:     "20.01.2026",
			words:    []string{"грищенко"},
			found:    true,
			expected: "Расписания на 20 января пока нет.",
		},
		{
			name:     "namesakes",
			date:     "05.01.2026",
			words:    []string{"орлова"},
			found:    true,
			expected: "Я знаю несколько таких учителей: Орлов И.В., Орлова А.А. Назовите учителя по фамилии, имени и отчеству.",
		},
		{
			name:  "no teacher named",
			date:  "05.01.2026",
			words: []string{"на", "завтра"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, found, err := FormatTeacherResponse(context.Background(), schedule, TeacherQuery{Words: tt.words}, tt.date)
			require.NoError(t, err)
			assert.Equal(t, tt.found, found)
			assert.Equal(t, tt.expected, text)
		})
	}
}

func TestFormatTeacherDayAllCancelled(t *testing.T) {
	text, err := FormatTeacherDay("Рабе Ю.А.", "05.01.2026", []teacherLesson{
		{Number: 3, TimeRange: [2]string{"10:15", "11:00"}, Name: "История", Classes: []string{"9б"}, IsCancelled: true},
	})
	require.NoError(t, err)
	assert.Equal(t, "Рабе Ю.А., 5 января: все уроки отменены.\n3-й урок в 10:15 — 9б, История — отменён.", text)
}

func TestFormatTeacherDayMovedLessons(t *testing.T) {
	text, err := FormatTeacherDay("Гмерина Л.С.", "24.12.2026", []teacherLesson{
		{Number: 1, TimeRange: [2]string{"8:15", "9:00"}, Name: "Алгебра", RoomNumber: "228", Classes: []string{"8а"}, IsCancelled: true},
		{Number: 2, TimeRange: [2]string{"9:10", "9:55"}, Name: "Геометрия", RoomNumber: "228", Classes: []string{"8б"}, IsCancelled: true},
		{Number: 3, TimeRange: [2]string{"10:15", "11:00"}, Name: "Алгебра", RoomNumber: "228", Classes: []string{"8б"}, IsReplaced: true},
		{Number: 5, TimeRange: [2]string{"12:10", "12:55"}, Name: "Алгебра", RoomNumber: "228", Classes: []string{"8а"}, IsReplaced: true},
		{Number: 6, TimeRange: [2]string{"13:05", "13:50"}, Name: "Разговор о важном", RoomNumber: "228", Classes: []string{"8а"}, IsReplaced: true},
		{Number: 7, TimeRange: [2]string{"14:00", "14:40"}, Name: "Разговор о важном", RoomNumber: "228", Classes: []string{"8а"}, IsCancelled: true},
	})
	require.NoError(t, err)
	assert.Equal(t, "Гмерина Л.С., 24 декабря: три урока, начало в 10:15.\n"+
		"2-й урок в 9:10 — 8б, Геометрия, кабинет 228 — отменён.\n"+
		"3-й урок в 10:15 — 8б, Алгебра, кабинет 228.\n"+
		"5-й урок в 12:10 — 8а, Алгебра, кабинет 228 — перенесли с 1-го урока.\n"+
		"6-й урок в 13:05 — 8а, Разговор о важном, кабинет 228 — перенесли с 7-го урока.\n"+
		"Уроки закончатся в 13:50.", text)
}

// A lesson shared by classes is moved only when it is replaced for all of them.
func TestTeacherDaySharedLessonReplacedForOneClass(t *testing.T) {
	time := func(start, end string) [2]string { return [2]string{start, end} }
	schedule := domain.Schedule{
		"10-1": {"05.01.2026": {
			{{Number: 1, TimeRange: time("08:30", "09:15"), Name: "Физика", Teacher: "Грищенко В.В.", IsCancelled: true}},
			{{Number: 3, TimeRange: time("10:20", "11:05"), Name: "Физика", Teacher: "Грищенко В.В.", IsReplaced: true}},
		}},
		"10-2": {"05.01.2026": {
			{{Number: 3, TimeRange: time("10:20", "11:05"), Name: "Физика", Teacher: "Грищенко В.В."}},
		}},
	}
	lessons := teacherDay(schedule, "Грищенко В.В.", "05.01.2026")
	require.Len(t, lessons, 2)
	assert.Equal(t, []string{"10-1", "10-2"}, lessons[1].Classes)
	assert.False(t, lessons[1].IsReplaced)
	assert.Empty(t, findMovedTeacherLessons(lessons))
}

// The teacher's day built from a real schedule fits the Alice reply limit.
func TestTeacherDayFromRealSchedule(t *testing.T) {
	data, err := os.ReadFile("../test/data/schedule_case1_out.json")
	require.NoError(t, err)
	var schedule domain.Schedule
	require.NoError(t, json.Unmarshal(data, &schedule))

	text, found, err := FormatTeacherResponse(context.Background(), schedule, TeacherQuery{Words: []string{"борисовой"}}, "01.09.2025")
	require.NoError(t, err)
	require.True(t, found)
	assert.Contains(t, text, "Борисова И.В., 1 сентября:")
	assert.Contains(t, text, "3-й урок в 10:15 — 10-1, Литература, кабинет 309.")

	for _, teacher := range teacherNames(schedule) {
		surname, _, _ := splitTeacherName(teacher)
		text, found, err := FormatTeacherResponse(context.Background(), schedule, TeacherQuery{Words: []string{surname}}, "02.09.2025")
		require.NoError(t, err)
		assert.True(t, found, teacher)
		assert.LessOrEqual(t, len([]rune(text)), 1024, teacher)
	}
}

func TestSoundKey(t *testing.T) {
	assert.Equal(t, soundKey("Цысс"), soundKey("цис"))
	assert.Equal(t, soundKey("кондратьевой"), soundKey("кондратьево"))
	assert.Equal(t, soundKey("Грачёва"), soundKey("грачева"))
	assert.NotEqual(t, soundKey("борисова"), soundKey("борисенко"))
}

// Requests from the logs whose surnames Alice misspelled are answered for the right teacher.
func TestHandlerAnswersMisheardTeachers(t *testing.T) {
	data, err := os.ReadFile("../test/data/schedule_case1_out.json")
	require.NoError(t, err)
	var schedule domain.Schedule
	require.NoError(t, json.Unmarshal(data, &schedule))

	tests := map[string]string{
		"request_teacher_tsiss_today.json":         "Цысс Е.С., 2 сентября:",
		"request_teacher_tsis_repeated_today.json": "Цысс Е.С., 2 сентября:",
		"request_teacher_kondratievo_today.json":   "Кондратьева И.Г., 2 сентября:",
	}
	for file, expected := range tests {
		t.Run(file, func(t *testing.T) {
			event := readEvent(t, "../test/data/requests/"+file)
			handler := NewAliceHandler(nil)
			// Tuesday morning in Novosibirsk.
			handler.TimeNowFunc = func() time.Time { return time.Date(2025, 9, 2, 2, 0, 0, 0, time.UTC) }
			handler.TeacherFetcher = func(ctx context.Context, query TeacherQuery, date string) (string, bool, error) {
				return FormatTeacherResponse(ctx, schedule, query, date)
			}

			response, err := handler.Handle(context.Background(), event)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(response.Response.Text, expected), response.Response.Text)
		})
	}
}
