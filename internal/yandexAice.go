package internal

import (
	"context"
	"fmt"
	"kevich/lyceum-nstu-schedule/domain"
	"log/slog"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the cloud runtime may have no zoneinfo; user time zones must still resolve
)

// ScheduleFetcher returns the Alice reply with the schedule of a class for a date ("02.01.2006").
type ScheduleFetcher func(ctx context.Context, class string, date string) (string, error)

type AliceHandler struct {
	Fetcher     ScheduleFetcher
	TimeNowFunc func() time.Time // For testing, defaults to time.Now
	// Logger receives the requests the skill could not answer. Defaults to slog.Default().
	Logger *slog.Logger
}

func NewAliceHandler(fetcher ScheduleFetcher) *AliceHandler {
	return &AliceHandler{
		Fetcher:     fetcher,
		TimeNowFunc: time.Now,
		Logger:      slog.Default(),
	}
}

const (
	GreetingText = "Привет! Я подскажу расписание уроков Инженерного лицея НГТУ: какие уроки будут у класса, " +
		"когда они начинаются и заканчиваются, что заменили или отменили.\n" +
		"Назовите класс и день, например: «седьмой А на завтра», «пятый Б на понедельник» или «девятый В на 2 сентября».\n" +
		"Чтобы услышать подсказку ещё раз, скажите «помощь»."
	UnrecognizedText = "Простите, я не поняла. Назовите класс и день, например: «седьмой А на завтра». " +
		"Чтобы узнать, что я умею, скажите «помощь»."
	FetchErrorText    = "Не получилось загрузить расписание с сайта лицея. Попробуйте чуть позже."
	InternalErrorText = "Что-то пошло не так. Попробуйте спросить ещё раз."
	GoodbyeText       = "До свидания! Чтобы снова узнать расписание, попросите Алису запустить навык."
)

var exitCommands = map[string]bool{
	"хватит":    true,
	"стоп":      true,
	"выход":     true,
	"выйти":     true,
	"закончить": true,
}

var helpCommands = map[string]bool{
	"помощь":        true,
	"что ты умеешь": true,
}

// How far back a date named without a year may lie before it is taken to mean next year.
const pastDateTolerance = 2 // months

func (h *AliceHandler) Handle(ctx context.Context, event domain.Event) (response *domain.Response, err error) {
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With(requestAttrs(event))
	ctx = ContextWithLogger(ctx, logger)

	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Error("request panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			response, err = newResponse(event, InternalErrorText, false), nil
		}
	}()

	text, endSession := GoodbyeText, true
	if !exitCommands[event.Request.Command] {
		text, endSession = h.replyText(ctx, event), false
	}
	return newResponse(event, text, endSession), nil
}

func newResponse(event domain.Event, text string, endSession bool) *domain.Response {
	return &domain.Response{
		Version: event.Version,
		Session: domain.ResponseSession{
			SessionID: event.Session.SessionID,
			MessageID: event.Session.MessageID,
			UserID:    event.Session.UserID,
		},
		Response: domain.ResponsePayload{
			Text:       text,
			EndSession: endSession,
		},
	}
}

func (h *AliceHandler) replyText(ctx context.Context, event domain.Event) string {
	if helpCommands[event.Request.Command] {
		return domain.HelpText
	}

	logger := LoggerFromContext(ctx)
	slots := event.Request.NLU.Intents.ClassAndDate.Slots
	className, date := h.extractClassName(slots, event.Request.NLU.Entities), ""
	if className != "" {
		date = h.resolveDate(event.Meta.Timezone, slots.Date)
		if date == "" {
			date = h.resolveDayOfWeek(event.Meta.Timezone, slots.DayOfWeek)
		}
	}
	if className != "" && date != "" && h.Fetcher != nil {
		text, err := h.Fetcher(ctx, className, date)
		if err != nil {
			logger.Error("schedule request failed", "class", className, "date", date, "error", err.Error())
			return FetchErrorText
		}
		return text
	}

	// A launch without a command is a plain greeting, not a failure.
	if event.Session.MessageID == 0 && event.Request.Command == "" {
		return GreetingText
	}
	reason := "class not recognized"
	if className != "" {
		reason = "date not recognized"
	}
	logger.Warn("request not understood", "reason", reason, "class", className)
	if event.Session.MessageID == 0 {
		return GreetingText
	}
	return UnrecognizedText
}

func (h *AliceHandler) extractClassName(slots domain.SlotsClassAndDate, entities []domain.Entity) string {
	classNum, ok := classNumber(slots.ClassNumber.Value)
	if !ok && slots.ClassNumber.Value != nil {
		// A word the table does not know may still be a number Alice recognised itself.
		classNum, ok = numberEntityAt(entities, slots.ClassNumber.Tokens)
	}
	if !ok {
		return ""
	}
	classChar, ok := slots.ClassCharacter.Value.(string)
	if !ok {
		return ""
	}
	classChar = strings.ToLower(strings.TrimSpace(classChar))
	if digit, ok := spokenParallelDigits[classChar]; ok {
		// The string slot keeps the spoken word: "десять три" gives "три".
		classChar = digit
	}
	if isParallelDigit(classChar) {
		// Senior classes use numbered parallels: "10-1" ... "10-9".
		return fmt.Sprintf("%d-%s", int(classNum), classChar)
	}
	return fmt.Sprintf("%d%s", int(classNum), classChar)
}

// classNumber reads the class_number slot: a YANDEX.NUMBER gives a number, while the
// grammar's own list of numbers gives its %value as a string, either digits ("10") or
// the spoken word ("восьмой", "десять").
func classNumber(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case string:
		word := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(v)), "ё", "е")
		if number, ok := spokenClassNumbers[word]; ok {
			return float64(number), true
		}
		number, err := strconv.Atoi(word)
		return float64(number), err == nil
	}
	return 0, false
}

// numberEntityAt returns the YANDEX.NUMBER entity spanning exactly the given tokens.
func numberEntityAt(entities []domain.Entity, tokens domain.EntityTokens) (float64, bool) {
	for _, entity := range entities {
		if entity.Type != domain.EntityYandexNumber || entity.Tokens != tokens {
			continue
		}
		if number, ok := entity.Value.(float64); ok {
			return number, true
		}
	}
	return 0, false
}

// spokenClassNumbers maps spoken class numbers to digits: cardinals ("восемь") and
// ordinals in the cases a request uses ("восьмой", "восьмого", "восьмому", "восьмом", "восьмым").
var spokenClassNumbers = func() map[string]int {
	numbers := map[string]int{
		"один": 1, "два": 2, "три": 3, "четыре": 4, "пять": 5, "шесть": 6,
		"семь": 7, "восемь": 8, "девять": 9, "десять": 10, "одиннадцать": 11,
		"третий": 3, "третьего": 3, "третьему": 3, "третьем": 3, "третьим": 3,
	}
	ordinals := map[string]int{
		"перв": 1, "втор": 2, "четверт": 4, "пят": 5, "шест": 6,
		"седьм": 7, "восьм": 8, "девят": 9, "десят": 10, "одиннадцат": 11,
	}
	for stem, number := range ordinals {
		for _, ending := range []string{"ый", "ой", "ого", "ому", "ом", "ым"} {
			numbers[stem+ending] = number
		}
	}
	return numbers
}()

var spokenParallelDigits = map[string]string{
	"один": "1", "одна": "1", "первый": "1",
	"два": "2", "две": "2", "второй": "2",
	"три": "3", "третий": "3",
	"четыре": "4", "четвертый": "4", "четвёртый": "4",
	"пять": "5", "пятый": "5",
	"шесть": "6", "шестой": "6",
	"семь": "7", "седьмой": "7",
	"восемь": "8", "восьмой": "8",
	"девять": "9", "девятый": "9",
}

func isParallelDigit(s string) bool {
	return len(s) == 1 && s[0] >= '1' && s[0] <= '9'
}

var russianWeekdays = map[string]time.Weekday{
	"понедельник": time.Monday,
	"вторник":     time.Tuesday,
	"среда":       time.Wednesday,
	"среду":       time.Wednesday,
	"четверг":     time.Thursday,
	"пятница":     time.Friday,
	"пятницу":     time.Friday,
	"суббота":     time.Saturday,
	"субботу":     time.Saturday,
	"воскресенье": time.Sunday,
}

func location(timezone string) *time.Location {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// resolveDayOfWeek returns the nearest date falling on the named weekday, today included.
func (h *AliceHandler) resolveDayOfWeek(timezone string, dayOfWeekSlot domain.Slot) string {
	dayName, ok := dayOfWeekSlot.Value.(string)
	if !ok {
		return ""
	}

	targetWeekday, ok := russianWeekdays[strings.ToLower(dayName)]
	if !ok {
		return ""
	}

	now := h.TimeNowFunc().In(location(timezone))
	daysUntil := (int(targetWeekday) - int(now.Weekday()) + 7) % 7
	return now.AddDate(0, 0, daysUntil).Format(DateLayout)
}

// makeDate builds a date and reports false for impossible ones such as 31 February.
func makeDate(year, month, day int, loc *time.Location) (time.Time, bool) {
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
	return date, date.Year() == year && int(date.Month()) == month && date.Day() == day
}

func (h *AliceHandler) resolveDate(timezone string, dateSlot domain.Slot) string {
	valueMap, ok := dateSlot.Value.(map[string]interface{})
	if !ok {
		return ""
	}

	loc := location(timezone)
	now := h.TimeNowFunc().In(loc)

	if dayIsRelative, ok := valueMap["day_is_relative"].(bool); ok && dayIsRelative {
		if dayOffset, ok := valueMap["day"].(float64); ok {
			return now.AddDate(0, 0, int(dayOffset)).Format(DateLayout)
		}
		return ""
	}

	day, dayOk := valueMap["day"].(float64)
	month, monthOk := valueMap["month"].(float64)
	if !dayOk || !monthOk {
		return ""
	}

	if year, yearOk := valueMap["year"].(float64); yearOk {
		date, valid := makeDate(int(year), int(month), int(day), loc)
		if !valid {
			return ""
		}
		return date.Format(DateLayout)
	}

	// No year given: take this year's date unless it is well in the past
	// (in December "15 января" means next January).
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	date, valid := makeDate(now.Year(), int(month), int(day), loc)
	if !valid || date.Before(today.AddDate(0, -pastDateTolerance, 0)) {
		date, valid = makeDate(now.Year()+1, int(month), int(day), loc)
	}
	if !valid {
		return ""
	}
	return date.Format(DateLayout)
}

func hasNotCancelledLesson(lessons []domain.Lesson) bool {
	for _, lesson := range lessons {
		if !lesson.IsCancelled {
			return true
		}
	}
	return false
}

// FormatScheduleResponse answers for a class and date, including when either is not in the schedule.
// A class or date missing from the schedule is logged to the request logger in ctx.
func FormatScheduleResponse(ctx context.Context, schedule domain.Schedule, class string, date string) (string, error) {
	classSchedule, ok := schedule[class]
	if !ok {
		LoggerFromContext(ctx).Warn("class not in schedule", "class", class, "known_classes", classNames(schedule))
		return fmt.Sprintf("Я не нашла класс %s в расписании лицея. Назовите номер и букву класса, например: пятый А.", class), nil
	}
	daySchedule, ok := classSchedule[date]
	if !ok {
		LoggerFromContext(ctx).Warn("date not in schedule", "class", class, "date", date)
		dateText, err := FormatDate(date)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Расписания на %s пока нет.", dateText), nil
	}
	return FormatDayToAliceResponse(date, daySchedule)
}

// FormatDayToAliceResponse lists the lessons of a day. Cancelled lessons are listed
// but neither counted nor used for the start and end times.
func FormatDayToAliceResponse(day string, daySchedule domain.DaySchedule) (string, error) {
	dateText, err := FormatDate(day)
	if err != nil {
		return "", err
	}

	slots := make(domain.DaySchedule, 0, len(daySchedule))
	for _, lessons := range daySchedule {
		if len(lessons) > 0 {
			slots = append(slots, lessons)
		}
	}
	if len(slots) == 0 {
		return fmt.Sprintf("%s уроков нет\n", dateText), nil
	}

	firstActive, lastActive, activeCount := -1, -1, 0
	for i, lessons := range slots {
		if hasNotCancelledLesson(lessons) {
			if firstActive < 0 {
				firstActive = i
			}
			lastActive = i
			activeCount++
		}
	}

	var b strings.Builder
	if activeCount == 0 {
		fmt.Fprintf(&b, "%s все уроки отменены\n", dateText)
	} else {
		fmt.Fprintf(&b, "%s будет %s\n", dateText, LessonsFormatter().Sprintf("%d уроков", activeCount))
		fmt.Fprintf(&b, "Уроки начинаются в %s\n", slots[firstActive][0].TimeRange[0])
	}

	for _, lessons := range slots {
		for index, lesson := range lessons {
			name := lesson.Name
			if name == "" {
				name = "нет урока"
			}
			if lesson.IsCancelled {
				name += " - отменен"
			}
			if len(lessons) > 1 {
				fmt.Fprintf(&b, "%d группа - %s\n", index+1, name)
			} else {
				fmt.Fprintf(&b, "%s\n", name)
			}
		}
	}

	if activeCount > 0 {
		fmt.Fprintf(&b, "Уроки закончатся в %s\n", slots[lastActive][0].TimeRange[1])
	}
	return b.String(), nil
}
