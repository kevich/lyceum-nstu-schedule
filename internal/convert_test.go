package internal

import (
	"encoding/json"
	"kevich/lyceum-nstu-schedule/domain"
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReformatSchedule(t *testing.T) {
	tests := []struct {
		name             string
		inputJsonFile    string
		expectedJsonFile string
	}{
		{"test casual", "./../test/data/schedule_case1_in.json", "./../test/data/schedule_case1_out.json"},
		{"test with replacements", "./../test/data/schedule_replacement_case_in.json", "./../test/data/schedule_replacement_case_out.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inJsonTextBytes, err := os.ReadFile(tt.inputJsonFile)
			require.NoError(t, err, "Error reading local file")
			outJsonTextBytes, err := os.ReadFile(tt.expectedJsonFile)
			require.NoError(t, err, "Error reading local file")
			var input domain.ScheduleDataJSON
			require.NoError(t, json.Unmarshal(inJsonTextBytes, &input), "failed parsing input json")
			var output domain.Schedule
			require.NoError(t, json.Unmarshal(outJsonTextBytes, &output), "failed parsing expected json")

			reformattedSchedule, err := ReformatSchedule(input)
			require.NoError(t, err)
			if diff := cmp.Diff(output, reformattedSchedule); diff != "" {
				t.Errorf("ReformatSchedule() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// smallSchedule is one class (7а) with Monday lessons 2 and 3 in period "p" (05.01–11.01.2026).
func smallSchedule() domain.ScheduleDataJSON {
	return domain.ScheduleDataJSON{
		LESSONSINDAY: 3,
		CLASSES:      map[string]string{"1": "7а"},
		LESSON_TIMES: map[string][2]string{"1": {"8:00", "8:45"}, "2": {"9:00", "9:45"}, "3": {"10:00", "10:45"}},
		SUBJECTS:     map[string]string{"1": "Математика", "2": "Физика"},
		TEACHERS:     map[string]string{"1": "Иванов"},
		ROOMS:        map[string]string{"1": "101"},
		CLASS_SCHEDULE: map[string]map[string]domain.ClassScheduleJSON{"p": {"1": {
			"102": {Subject: []string{"1"}, Teacher: []string{"1"}, Room: []string{"1"}},
			"103": {Subject: []string{"2"}, Teacher: []string{"1"}, Room: []string{"1"}},
		}}},
		PERIODS: map[string]domain.PeriodsJSON{"p": {StartDate: "05.01.2026", EndDate: "11.01.2026"}},
	}
}

func TestReformatScheduleKeepsAllPeriods(t *testing.T) {
	input := smallSchedule()
	input.CLASS_SCHEDULE["q"] = input.CLASS_SCHEDULE["p"]
	input.PERIODS["q"] = domain.PeriodsJSON{StartDate: "12.01.2026", EndDate: "18.01.2026"}

	for i := 0; i < 20; i++ { // map order is random, so try several times
		schedule, err := ReformatSchedule(input)
		require.NoError(t, err)
		assert.Len(t, schedule["7а"]["05.01.2026"], 2, "first period")
		assert.Len(t, schedule["7а"]["12.01.2026"], 2, "second period")
	}
}

func TestReformatScheduleIncludesPeriodEndDate(t *testing.T) {
	input := smallSchedule()
	input.PERIODS["p"] = domain.PeriodsJSON{StartDate: "29.12.2025", EndDate: "05.01.2026"} // ends on a Monday

	schedule, err := ReformatSchedule(input)
	require.NoError(t, err)
	assert.Len(t, schedule["7а"]["05.01.2026"], 2)
}

func TestReformatScheduleRejectsBadDates(t *testing.T) {
	for _, period := range []domain.PeriodsJSON{
		{StartDate: "bad", EndDate: "11.01.2026"},
		{StartDate: "05.01.2026", EndDate: "bad"},
	} {
		input := smallSchedule()
		input.PERIODS["p"] = period
		_, err := ReformatSchedule(input)
		assert.Error(t, err, "%+v", period)
	}
}

func TestReformatScheduleIgnoresCancellationOfMissingLesson(t *testing.T) {
	input := smallSchedule()
	input.CLASS_EXCHANGE = map[string]domain.ReplacementClassDayJSON{"1": {"05.01.2026": {
		"1": {Subject: "F"},
	}}}

	schedule, err := ReformatSchedule(input)
	require.NoError(t, err)
	day := schedule["7а"]["05.01.2026"]
	require.Len(t, day, 2)
	assert.Equal(t, 2, day[0][0].Number)
}

func TestReformatScheduleCancellation(t *testing.T) {
	input := smallSchedule()
	input.CLASS_EXCHANGE = map[string]domain.ReplacementClassDayJSON{"1": {"05.01.2026": {
		"2": {Subject: "F"},
	}}}

	schedule, err := ReformatSchedule(input)
	require.NoError(t, err)
	day := schedule["7а"]["05.01.2026"]
	require.Len(t, day, 2)
	assert.Equal(t, "Математика", day[0][0].Name)
	assert.True(t, day[0][0].IsCancelled)
}

func TestReformatScheduleToleratesShortReplacementArrays(t *testing.T) {
	input := smallSchedule()
	input.CLASS_EXCHANGE = map[string]domain.ReplacementClassDayJSON{"1": {"05.01.2026": {
		"1": {Subject: []interface{}{"1", "2"}, Teacher: []string{"1"}},
	}}}

	schedule, err := ReformatSchedule(input)
	require.NoError(t, err)
	day := schedule["7а"]["05.01.2026"]
	require.Len(t, day, 3)
	assert.Equal(t, []domain.Lesson{
		{Number: 1, TimeRange: [2]string{"8:00", "8:45"}, Name: "Математика", Teacher: "Иванов", IsReplaced: true},
		{Number: 1, TimeRange: [2]string{"8:00", "8:45"}, Name: "Физика", IsReplaced: true},
	}, day[0])
}

func TestReformatScheduleSkipsEmptyReplacement(t *testing.T) {
	input := smallSchedule()
	input.CLASS_EXCHANGE = map[string]domain.ReplacementClassDayJSON{"1": {"05.01.2026": {
		"1": {Subject: []interface{}{}},
	}}}

	schedule, err := ReformatSchedule(input)
	require.NoError(t, err)
	assert.Len(t, schedule["7а"]["05.01.2026"], 2)
}

func TestReformatScheduleWithoutPeriods(t *testing.T) {
	_, err := ReformatSchedule(domain.ScheduleDataJSON{})
	assert.Error(t, err)
}

func TestGetReplacementSubject(t *testing.T) {
	assert.Equal(t, []string{"1", "2"}, getReplacementSubject([]interface{}{"1", 3.0, "2"}))
	assert.Equal(t, []string{"1"}, getReplacementSubject([]string{"1"}))
	assert.Nil(t, getReplacementSubject("F"))
	assert.Nil(t, getReplacementSubject(nil))
}
