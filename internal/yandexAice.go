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
	_ "time/tzdata"
	"unicode"
	"unicode/utf8" // the cloud runtime may have no zoneinfo; user time zones must still resolve
)

// ScheduleFetcher returns the Alice reply with the schedule of a class for a date ("02.01.2006").
type ScheduleFetcher func(ctx context.Context, class string, date string) (string, error)

// TeacherFetcher returns the Alice reply with the schedule of the teacher named in the query
// for a date ("02.01.2006"), or false when the query names no teacher of the lyceum.
type TeacherFetcher func(ctx context.Context, query TeacherQuery, date string) (string, bool, error)

type AliceHandler struct {
	Fetcher ScheduleFetcher
	// TeacherFetcher answers requests that name a teacher instead of a class; nil disables them.
	TeacherFetcher TeacherFetcher
	TimeNowFunc    func() time.Time // For testing, defaults to time.Now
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
	GreetingText = "Привет! Я подскажу расписание уроков Инженерного лицея НГТУ: какие уроки будут у класса или учителя, " +
		"когда они начинаются и заканчиваются, что заменили или отменили.\n" +
		"Назовите класс и день, например: «седьмой А на завтра», «пятый Б на понедельник» или «девятый В на 2 сентября». " +
		"Могу подсказать и уроки учителя: «расписание Борисовой на пятницу».\n" +
		"Чтобы услышать подсказку ещё раз, скажите «помощь»."
	UnrecognizedText = "Простите, я не поняла. Назовите класс и день, например: «седьмой А на завтра». " +
		"Чтобы узнать, что я умею, скажите «помощь»."
	FetchErrorText    = "Не получилось загрузить расписание с сайта лицея. Попробуйте чуть позже."
	InternalErrorText = "Что-то пошло не так. Попробуйте спросить ещё раз."
	GoodbyeText       = "До свидания! Чтобы снова узнать расписание, попросите Алису запустить навык."
	// PongText answers the health-check pings Yandex sends to see that the skill is up.
	PongText = "pong"
)

// pingUtterance marks a Yandex health check in original_utterance; it is answered without logging.
const pingUtterance = "ping"

var exitCommands = map[string]bool{
	"хватит":    true,
	"стоп":      true,
	"выход":     true,
	"выйти":     true,
	"закончить": true,
}

// helpCommands map the auxiliary commands to their replies; «помощь» and «что ты умеешь» must answer differently.
var helpCommands = map[string]string{
	"помощь":        domain.HelpText,
	"помоги":        domain.HelpText,
	"справка":       domain.HelpText,
	"что ты умеешь": domain.CapabilitiesText,
	"что ты можешь": domain.CapabilitiesText,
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
	if event.Request.OriginalUtterance == pingUtterance {
		return PongText
	}
	if text, ok := helpCommands[event.Request.Command]; ok {
		return text
	}

	logger := LoggerFromContext(ctx)
	nlu := event.Request.NLU
	slots := nlu.Intents.ClassAndDate.Slots
	className, date := h.extractClassName(slots, nlu.Entities), ""
	if className == "" {
		// The intent grammar misses some phrasings ("десять три на пятницу"), so read the tokens.
		className = classNameFromTokens(nlu.Tokens, nlu.Entities)
	}
	if className != "" || h.TeacherFetcher != nil {
		date = h.requestDate(event.Meta.Timezone, slots, nlu)
	}
	if className != "" && date != "" && h.Fetcher != nil {
		text, err := h.Fetcher(ctx, className, date)
		if err != nil {
			logger.Error("schedule request failed", "class", className, "date", date, "error", err.Error())
			return FetchErrorText
		}
		return text
	}
	if className == "" && date != "" && h.TeacherFetcher != nil {
		// Without a class the request may name a teacher: "расписание Борисовой на завтра".
		text, found, err := h.TeacherFetcher(ctx, teacherQueryFromNLU(nlu), date)
		if err != nil {
			logger.Error("schedule request failed", "date", date, "error", err.Error())
			return FetchErrorText
		}
		if found {
			return text
		}
	}

	// A launch without a command is a plain greeting, not a failure.
	if event.Session.MessageID == 0 && event.Request.Command == "" {
		return GreetingText
	}
	reason := "class or teacher not recognized"
	if className != "" {
		reason = "date not recognized"
	}
	logger.Warn("request not understood", "reason", reason, "class", className)
	if event.Session.MessageID == 0 {
		return GreetingText
	}
	return UnrecognizedText
}

// requestDate finds the day of the request in the intent slots, then in the NLU tokens and entities.
func (h *AliceHandler) requestDate(timezone string, slots domain.SlotsClassAndDate, nlu domain.RequestNLU) string {
	if date := h.resolveDate(timezone, slots.Date); date != "" {
		return date
	}
	if date := h.resolveDayOfWeek(timezone, slots.DayOfWeek); date != "" {
		return date
	}
	return h.dateFromNLU(timezone, nlu.Tokens, nlu.Entities)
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
	return formatClassName(classNum, classChar)
}

// formatClassName joins a class number and its letter or numbered parallel: "8а", "10-3".
func formatClassName(classNum float64, classChar string) string {
	classChar = classParallel(classChar)
	if isParallelDigit(classChar) {
		// Senior classes use numbered parallels: "10-1" ... "10-9".
		return fmt.Sprintf("%d-%s", int(classNum), classChar)
	}
	return fmt.Sprintf("%d%s", int(classNum), classChar)
}

// classParallel normalises a class letter, turning a spoken parallel ("три") into its digit.
func classParallel(classChar string) string {
	classChar = strings.ToLower(strings.TrimSpace(classChar))
	if digit, ok := spokenParallelDigits[classChar]; ok {
		// The string slot keeps the spoken word: "десять три" gives "три".
		return digit
	}
	return classChar
}

// classNameFromTokens finds a class in the request tokens when the intent did not match:
// a class number (1-11) followed by a letter ("8 а") or a numbered parallel ("10 3").
// Tokens that are part of a date ("6 декабря") are skipped.
func classNameFromTokens(tokens []string, entities []domain.Entity) string {
	for i := 0; i+1 < len(tokens); i++ {
		if inDateEntity(entities, i) || inDateEntity(entities, i+1) {
			continue
		}
		classNum, ok := classNumber(tokens[i])
		if !ok || classNum < 1 || classNum > 11 {
			continue
		}
		classChar := classParallel(tokens[i+1])
		if isParallelDigit(classChar) || isCyrillicLetter(classChar) {
			return formatClassName(classNum, classChar)
		}
	}
	return ""
}

func inDateEntity(entities []domain.Entity, token int) bool {
	for _, entity := range entities {
		if entity.Type == domain.EntityYandexDateTime && entity.Tokens.Start <= token && token < entity.Tokens.End {
			return true
		}
	}
	return false
}

func isCyrillicLetter(s string) bool {
	r, size := utf8.DecodeRuneInString(s)
	return size > 0 && size == len(s) && unicode.Is(unicode.Cyrillic, r) && unicode.IsLetter(r)
}

// dateFromNLU finds the date when the intent did not match: a YANDEX.DATETIME entity
// ("завтра", "6 декабря") or a weekday token ("пятницу").
func (h *AliceHandler) dateFromNLU(timezone string, tokens []string, entities []domain.Entity) string {
	for _, entity := range entities {
		if entity.Type != domain.EntityYandexDateTime {
			continue
		}
		if date := h.resolveDate(timezone, domain.Slot{Value: entity.Value}); date != "" {
			return date
		}
	}
	for _, token := range tokens {
		if date := h.resolveDayOfWeek(timezone, domain.Slot{Value: token}); date != "" {
			return date
		}
	}
	return ""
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

// FormatDayToAliceResponse lists the lessons of a day. Cancelled lessons are neither counted
// nor used for the start and end times. A cancelled lesson between two held ones stays in the
// list, since it leaves a gap in the day; cancelled lessons before the first or after the last
// held one are told in a sentence of their own next to the start or end time, so the list
// starts and ends with lessons that take place.
//
// A cancelled lesson whose subject and teacher are put in as a replacement on another period of
// the day was moved there: the replacement says where it came from, and the cancelled period is
// left out, or told as "нет урока" when it falls between held lessons.
//
// alice.yandex.ru shows the reply as one paragraph, dropping every line break, so each line
// ends with punctuation and the lessons are numbered: the text stays readable when flattened
// and the voice pauses between lessons. Lessons keep their number in the timetable.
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
		return fmt.Sprintf("%s уроков нет.", dateText), nil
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

	lines := make([]string, 0, len(slots)+2)
	if activeCount == 0 {
		lines = append(lines, fmt.Sprintf("%s все уроки отменены.", dateText))
		for i, lessons := range slots {
			lines = append(lines, fmt.Sprintf("%d. %s.", slotNumber(slots, i), formatSlot(lessons)))
		}
		return strings.Join(lines, "\n"), nil
	}

	movedFrom := findMovedLessons(slots)
	movedAway := make(map[int]bool, len(movedFrom))
	for _, source := range movedFrom {
		movedAway[source] = true
	}

	lines = append(lines, fmt.Sprintf("%s будет %s, начало в %s.", dateText,
		LessonsFormatter().Sprintf("%d уроков", activeCount), slots[firstActive][0].TimeRange[0]))
	for i := 0; i < firstActive; i++ {
		if !movedAway[i] {
			lines = append(lines, cancelledSlotLine(slots, i))
		}
	}
	for i := firstActive; i <= lastActive; i++ {
		text := formatSlot(slots[i])
		if movedAway[i] {
			text = "Нет урока"
		} else if source, ok := movedFrom[i]; ok {
			// "перенесли" has no gender, so it agrees with any subject.
			text += " — перенесли " + fromLesson(slotNumber(slots, source))
		}
		lines = append(lines, fmt.Sprintf("%d. %s.", slotNumber(slots, i), text))
	}
	lines = append(lines, fmt.Sprintf("Уроки закончатся в %s.", slots[lastActive][0].TimeRange[1]))
	for i := lastActive + 1; i < len(slots); i++ {
		if !movedAway[i] {
			lines = append(lines, cancelledSlotLine(slots, i))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// findMovedLessons maps each period that received a moved lesson to the period it was moved
// from. NIKA has no notion of a move: it cancels the lesson on one period and puts the same
// subject with the same teacher as a replacement on another. Each cancelled period pairs with
// at most one replacement, in order, so a moved double lesson (1, 2 → 3, 4) pairs as 1→3, 2→4.
func findMovedLessons(slots domain.DaySchedule) map[int]int {
	movedFrom := make(map[int]int)
	for source, cancelled := range slots {
		if !allLessons(cancelled, func(l domain.Lesson) bool { return l.IsCancelled }) {
			continue
		}
		for target, replaced := range slots {
			if _, taken := movedFrom[target]; taken || !sameLessons(cancelled, replaced) ||
				!allLessons(replaced, func(l domain.Lesson) bool { return l.IsReplaced && !l.IsCancelled }) {
				continue
			}
			movedFrom[target] = source
			break
		}
	}
	return movedFrom
}

func allLessons(lessons []domain.Lesson, test func(domain.Lesson) bool) bool {
	for _, lesson := range lessons {
		if !test(lesson) {
			return false
		}
	}
	return true
}

// sameLessons reports whether two periods have the same subjects and teachers, group by group.
func sameLessons(a, b []domain.Lesson) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Teacher != b[i].Teacher {
			return false
		}
	}
	return true
}

// fromLesson gives "с 1-го урока", or "со 2-го урока", which is read "со второго".
func fromLesson(number int) string {
	preposition := "с"
	if number == 2 {
		preposition = "со"
	}
	return fmt.Sprintf("%s %d-го урока", preposition, number)
}

// slotNumber is the lesson number of a period in the timetable, or its place in the day
// when the number is unknown.
func slotNumber(slots domain.DaySchedule, i int) int {
	if number := slots[i][0].Number; number > 0 {
		return number
	}
	return i + 1
}

// cancelledSlotLine tells of a cancelled period outside the list: "1-й урок отменён: Алгебра."
func cancelledSlotLine(slots domain.DaySchedule, i int) string {
	lessons := slots[i]
	name := lessonName(lessons[0])
	if len(lessons) > 1 {
		if sameLessonForAllGroups(lessons) {
			name += ", все группы"
		} else {
			names := make([]string, len(lessons))
			for j, lesson := range lessons {
				names[j] = fmt.Sprintf("%d группа: %s", j+1, lessonName(lesson))
			}
			name = strings.Join(names, "; ")
		}
	}
	return fmt.Sprintf("%d-й урок отменён: %s.", slotNumber(slots, i), name)
}

// formatSlot names the lesson of one period; groups with the same lesson are named once.
func formatSlot(lessons []domain.Lesson) string {
	if len(lessons) == 1 {
		return formatLesson(lessons[0])
	}
	if sameLessonForAllGroups(lessons) {
		return withCancellation(lessonName(lessons[0])+", все группы", lessons[0].IsCancelled)
	}
	groups := make([]string, len(lessons))
	for i, lesson := range lessons {
		groups[i] = fmt.Sprintf("%d группа: %s", i+1, formatLesson(lesson))
	}
	return strings.Join(groups, "; ")
}

func sameLessonForAllGroups(lessons []domain.Lesson) bool {
	for _, lesson := range lessons[1:] {
		if lesson.Name != lessons[0].Name || lesson.IsCancelled != lessons[0].IsCancelled {
			return false
		}
	}
	return true
}

func formatLesson(lesson domain.Lesson) string {
	return withCancellation(lessonName(lesson), lesson.IsCancelled)
}

func lessonName(lesson domain.Lesson) string {
	if lesson.Name == "" {
		return "нет урока"
	}
	return lesson.Name
}

func withCancellation(text string, cancelled bool) string {
	if cancelled {
		// "урок отменён" agrees with any subject: "Алгебра — отменён" does not.
		return text + " — урок отменён"
	}
	return text
}
