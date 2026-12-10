package internal

import (
	"errors"
	"fmt"
	"kevich/lyceum-nstu-schedule/domain"
	"strconv"
	"time"
)

// DateLayout is the date format used by the NIKA data and as schedule keys.
const DateLayout = "02.01.2006"

// cancelledSubject is the replacement subject NIKA uses for a cancelled lesson.
const cancelledSubject = "F"

func isCancelledSubject(subject interface{}) bool {
	s, ok := subject.(string)
	return ok && s == cancelledSubject
}

func getReplacementSubject(replacement interface{}) []string {
	switch items := replacement.(type) {
	case []string:
		return items
	case []interface{}:
		result := make([]string, 0, len(items))
		for _, item := range items {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	default:
		return nil
	}
}

// at returns ids[i], or "" when the list is shorter than the subject list.
func at(ids []string, i int) string {
	if i < len(ids) {
		return ids[i]
	}
	return ""
}

func getLesson(jsonData domain.ScheduleDataJSON, lessonNumber int, timeRange [2]string, subject []string, teacher []string, roomNumber []string, isCancelled bool, isReplaced bool) []domain.Lesson {
	lessons := make([]domain.Lesson, len(subject))

	for i := range subject {
		lessons[i] = domain.Lesson{
			Number:      lessonNumber,
			TimeRange:   timeRange,
			Name:        jsonData.SUBJECTS[subject[i]],
			Teacher:     jsonData.TEACHERS[at(teacher, i)],
			RoomNumber:  jsonData.ROOMS[at(roomNumber, i)],
			IsCancelled: isCancelled,
			IsReplaced:  isReplaced,
		}
	}

	return lessons
}

func ReformatSchedule(jsonData domain.ScheduleDataJSON) (domain.Schedule, error) {
	if len(jsonData.PERIODS) == 0 {
		return nil, errors.New("could not find schedule data")
	}
	schedule := make(domain.Schedule)
	for periodKey, period := range jsonData.PERIODS {
		startDate, err := time.Parse(DateLayout, period.StartDate)
		if err != nil {
			return nil, fmt.Errorf("period %s: invalid start date: %w", periodKey, err)
		}
		endDate, err := time.Parse(DateLayout, period.EndDate)
		if err != nil {
			return nil, fmt.Errorf("period %s: invalid end date: %w", periodKey, err)
		}
		for classKey, class := range jsonData.CLASS_SCHEDULE[periodKey] {
			reformatWeek(jsonData, classKey, schedule, startDate, endDate, class)
		}
	}

	return schedule, nil
}

// reformatWeek fills the class schedule for every day of a period, end date included.
func reformatWeek(jsonData domain.ScheduleDataJSON, classKey string, schedule domain.Schedule, startDate time.Time, endDate time.Time, class domain.ClassScheduleJSON) {
	className := jsonData.CLASSES[classKey]
	if schedule[className] == nil {
		schedule[className] = make(domain.ClassSchedule)
	}
	for currentDate := startDate; !currentDate.After(endDate); currentDate = currentDate.AddDate(0, 0, 1) {
		reformatDay(jsonData, classKey, schedule, currentDate, class, className)
	}
}

func reformatDay(jsonData domain.ScheduleDataJSON, classKey string, schedule domain.Schedule, currentDay time.Time, class domain.ClassScheduleJSON, className string) {
	dayNumber := int(currentDay.Weekday())
	dayOfWeekString := currentDay.Format(DateLayout)
	schedule[className][dayOfWeekString] = make([][]domain.Lesson, 0)
	for lessonNumber := 1; lessonNumber <= jsonData.LESSONSINDAY; lessonNumber++ {
		reformatLesson(jsonData, classKey, schedule, dayNumber, lessonNumber, class, dayOfWeekString, className)
	}
}

func reformatLesson(jsonData domain.ScheduleDataJSON, classKey string, schedule domain.Schedule, dayNumber int, lessonNumber int, class domain.ClassScheduleJSON, dayOfWeekString string, className string) {
	dayLesson := fmt.Sprintf("%d%.2d", dayNumber, lessonNumber)
	jsonClassDaySchedule, found := class[dayLesson]
	replacement := jsonData.CLASS_EXCHANGE[classKey][dayOfWeekString][strconv.Itoa(lessonNumber)]
	var (
		subject     []string
		teacher     []string
		room        []string
		isCancelled bool
		isReplaced  bool
	)

	switch {
	case isCancelledSubject(replacement.Subject):
		// A cancellation only means something for a lesson that is in the timetable.
		if !found {
			return
		}
		subject = jsonClassDaySchedule.Subject
		teacher = jsonClassDaySchedule.Teacher
		room = jsonClassDaySchedule.Room
		isCancelled = true

	case replacement.Subject != nil:
		subject = getReplacementSubject(replacement.Subject)
		teacher = replacement.Teacher
		room = replacement.Room
		isReplaced = true

	case found:
		subject = jsonClassDaySchedule.Subject
		teacher = jsonClassDaySchedule.Teacher
		room = jsonClassDaySchedule.Room

	default:
		return
	}

	lessons := getLesson(jsonData, lessonNumber, jsonData.LESSON_TIMES[strconv.Itoa(lessonNumber)], subject, teacher, room, isCancelled, isReplaced)
	if len(lessons) == 0 {
		return
	}
	schedule[className][dayOfWeekString] = append(schedule[className][dayOfWeekString], lessons)
}
