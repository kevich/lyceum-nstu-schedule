package internal

import (
	"context"
	"fmt"
	"kevich/lyceum-nstu-schedule/domain"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TeacherQuery is what a request may say about a teacher: its words (a surname in any case,
// "Борисовой") and the first name and patronymic Alice recognised as a YANDEX.FIO entity.
type TeacherQuery struct {
	Words      []string
	FirstName  string
	Patronymic string
}

// teacherLesson is one lesson a teacher gives, possibly to several classes at once.
type teacherLesson struct {
	Number      int
	TimeRange   [2]string
	Name        string
	RoomNumber  string
	Classes     []string
	IsCancelled bool
	IsReplaced  bool
}

// FormatTeacherResponse answers for the teacher named in the query on a date ("02.01.2006").
// It reports false when the query names no teacher of the schedule.
func FormatTeacherResponse(ctx context.Context, schedule domain.Schedule, query TeacherQuery, date string) (string, bool, error) {
	teachers := FindTeachers(teacherNames(schedule), query)
	switch len(teachers) {
	case 0:
		return "", false, nil
	case 1:
	default:
		names := make([]string, len(teachers))
		for i, teacher := range teachers {
			names[i] = displayTeacherName(teacher)
		}
		LoggerFromContext(ctx).Warn("teacher ambiguous", "teachers", names, "date", date)
		// The names end with an initial's dot, which also ends the sentence.
		return fmt.Sprintf("Я знаю несколько таких учителей: %s. Назовите учителя по фамилии, имени и отчеству.",
			strings.TrimSuffix(strings.Join(names, ", "), ".")), true, nil
	}

	teacher := teachers[0]
	if !scheduleHasDate(schedule, date) {
		LoggerFromContext(ctx).Warn("date not in schedule", "teacher", teacher, "date", date)
		dateText, err := FormatDate(date)
		if err != nil {
			return "", true, err
		}
		return fmt.Sprintf("Расписания на %s пока нет.", dateText), true, nil
	}
	text, err := FormatTeacherDay(displayTeacherName(teacher), date, teacherDay(schedule, teacher, date))
	return text, true, err
}

// FormatTeacherDay lists the lessons of a teacher for a day by their numbers, with the classes
// and rooms. Cancelled lessons are listed but neither counted nor used for the start and end times.
// A lesson moved to another period, as findMovedTeacherLessons finds it, is told once, on the
// period it was moved to.
// Like the class reply, every line ends with punctuation because alice.yandex.ru drops line breaks.
func FormatTeacherDay(teacher string, date string, lessons []teacherLesson) (string, error) {
	dateText, err := FormatDate(date)
	if err != nil {
		return "", err
	}
	if len(lessons) == 0 {
		return fmt.Sprintf("%s, %s: уроков нет.", teacher, dateText), nil
	}

	movedFrom := findMovedTeacherLessons(lessons)
	movedAway := make(map[int]bool, len(movedFrom))
	for _, source := range movedFrom {
		movedAway[source] = true
	}

	activeNumbers := make(map[int]bool)
	var first, last *teacherLesson
	for i := range lessons {
		if lessons[i].IsCancelled {
			continue
		}
		activeNumbers[lessons[i].Number] = true
		if first == nil {
			first = &lessons[i]
		}
		last = &lessons[i]
	}

	lines := make([]string, 0, len(lessons)+2)
	if first == nil {
		lines = append(lines, fmt.Sprintf("%s, %s: все уроки отменены.", teacher, dateText))
	} else {
		lines = append(lines, fmt.Sprintf("%s, %s: %s, начало в %s.", teacher, dateText,
			LessonsFormatter().Sprintf("%d уроков", len(activeNumbers)), first.TimeRange[0]))
	}
	for i, lesson := range lessons {
		if movedAway[i] {
			continue
		}
		line := formatTeacherLesson(lesson)
		if source, ok := movedFrom[i]; ok {
			line = strings.TrimSuffix(line, ".") + " — перенесли " + fromLesson(lessons[source].Number) + "."
		}
		lines = append(lines, line)
	}
	if last != nil {
		lines = append(lines, fmt.Sprintf("Уроки закончатся в %s.", last.TimeRange[1]))
	}
	return strings.Join(lines, "\n"), nil
}

// findMovedTeacherLessons maps each lesson that was moved to another period to the index of
// the cancelled lesson it came from: a replacement with the same subject for the same classes.
// As in the class reply, each cancelled lesson pairs with at most one replacement, in order.
// Pairing within the teacher's own lessons also catches a move of one group of a class.
func findMovedTeacherLessons(lessons []teacherLesson) map[int]int {
	movedFrom := make(map[int]int)
	for source, cancelled := range lessons {
		if !cancelled.IsCancelled {
			continue
		}
		for target, replaced := range lessons {
			if _, taken := movedFrom[target]; taken || !replaced.IsReplaced || replaced.IsCancelled ||
				replaced.Name != cancelled.Name || !slices.Equal(replaced.Classes, cancelled.Classes) {
				continue
			}
			movedFrom[target] = source
			break
		}
	}
	return movedFrom
}

// formatTeacherLesson gives "3-й урок в 10:15 — 10-1, Литература, кабинет 309."
func formatTeacherLesson(lesson teacherLesson) string {
	parts := []string{strings.Join(lesson.Classes, " и "), lessonName(domain.Lesson{Name: lesson.Name})}
	if lesson.RoomNumber != "" {
		parts = append(parts, "кабинет "+lesson.RoomNumber)
	}
	text := fmt.Sprintf("%d-й урок", lesson.Number)
	if lesson.TimeRange[0] != "" {
		text += " в " + lesson.TimeRange[0]
	}
	text += " — " + strings.Join(parts, ", ")
	if lesson.IsCancelled {
		// The line starts with "3-й урок", so "отменён" agrees with it.
		text += " — отменён"
	}
	return text + "."
}

// teacherDay collects the lessons the teacher gives on a date across all classes. A lesson
// given to several classes (or groups) at once is listed once with all of them.
func teacherDay(schedule domain.Schedule, teacher string, date string) []teacherLesson {
	type lessonKey struct {
		number      int
		name, room  string
		isCancelled bool
	}
	byKey := make(map[lessonKey]*teacherLesson)
	var result []*teacherLesson
	for _, class := range classNames(schedule) {
		for _, slot := range schedule[class][date] {
			for _, lesson := range slot {
				if lesson.Teacher != teacher {
					continue
				}
				key := lessonKey{lesson.Number, lesson.Name, lesson.RoomNumber, lesson.IsCancelled}
				existing, ok := byKey[key]
				if !ok {
					existing = &teacherLesson{
						Number:      lesson.Number,
						TimeRange:   lesson.TimeRange,
						Name:        lesson.Name,
						RoomNumber:  lesson.RoomNumber,
						IsCancelled: lesson.IsCancelled,
						IsReplaced:  lesson.IsReplaced,
					}
					byKey[key] = existing
					result = append(result, existing)
				}
				// A shared lesson counts as replaced only when it is replaced for every class.
				existing.IsReplaced = existing.IsReplaced && lesson.IsReplaced
				if len(existing.Classes) == 0 || existing.Classes[len(existing.Classes)-1] != class {
					existing.Classes = append(existing.Classes, class)
				}
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Number < result[j].Number })
	lessons := make([]teacherLesson, len(result))
	for i, lesson := range result {
		lessons[i] = *lesson
	}
	return lessons
}

func scheduleHasDate(schedule domain.Schedule, date string) bool {
	for _, classSchedule := range schedule {
		if _, ok := classSchedule[date]; ok {
			return true
		}
	}
	return false
}

// teacherNames lists the teachers of the schedule as NIKA spells them ("Грачева  О.Н.").
// Entries that are not people ("НГТУ 1", "Физкультура 10") have no initials and are left out.
func teacherNames(schedule domain.Schedule) []string {
	seen := make(map[string]bool)
	var names []string
	for _, classSchedule := range schedule {
		for _, day := range classSchedule {
			for _, slot := range day {
				for _, lesson := range slot {
					if seen[lesson.Teacher] {
						continue
					}
					seen[lesson.Teacher] = true
					if _, _, ok := splitTeacherName(lesson.Teacher); ok {
						names = append(names, lesson.Teacher)
					}
				}
			}
		}
	}
	sort.Strings(names)
	return names
}

// splitTeacherName splits "Борисова И.В." into the lower-case surname and the initials ("ив").
func splitTeacherName(name string) (string, string, bool) {
	fields := strings.Fields(name)
	if len(fields) < 2 {
		return "", "", false
	}
	var initials []rune
	for _, r := range strings.Join(fields[1:], "") {
		if unicode.IsLetter(r) {
			initials = append(initials, unicode.ToLower(r))
		}
	}
	first, _ := utf8.DecodeRuneInString(fields[1])
	if !unicode.Is(unicode.Cyrillic, first) || !unicode.IsUpper(first) {
		return "", "", false
	}
	return normalizeWord(fields[0]), string(initials), true
}

// displayTeacherName collapses the stray spaces of NIKA names: "Грачева  О.Н." → "Грачева О.Н.".
func displayTeacherName(name string) string {
	return strings.Join(strings.Fields(name), " ")
}

func normalizeWord(word string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(word)), "ё", "е")
}

// FindTeachers returns the teachers whose surname, in any case, is one of the query words.
// When several match, the first name and patronymic narrow them down by the initials.
func FindTeachers(teachers []string, query TeacherQuery) []string {
	matched := matchSurnames(teachers, query.Words, normalizeWord)
	if len(matched) == 0 {
		// Alice spells unfamiliar surnames by ear: «Цысс» comes as «цисс», «Кондратьевой» as «кондратьево».
		matched = matchSurnames(teachers, query.Words, soundKey)
	}
	if len(matched) < 2 {
		return matched
	}
	var narrowed []string
	for _, teacher := range matched {
		_, initials, _ := splitTeacherName(teacher)
		if initialMatches(initials, 0, query.FirstName) && initialMatches(initials, 1, query.Patronymic) {
			narrowed = append(narrowed, teacher)
		}
	}
	if len(narrowed) == 0 {
		return matched
	}
	return narrowed
}

// matchSurnames returns the teachers with a surname form equal to one of the words, both put through key.
func matchSurnames(teachers []string, words []string, key func(string) string) []string {
	keys := make(map[string]bool, len(words))
	for _, word := range words {
		keys[key(word)] = true
	}
	var matched []string
	for _, teacher := range teachers {
		surname, _, ok := splitTeacherName(teacher)
		if !ok {
			continue
		}
		for _, form := range surnameForms(surname) {
			if keys[key(form)] {
				matched = append(matched, teacher)
				break
			}
		}
	}
	return matched
}

// soundKey spells a word the way it sounds, so that the spellings speech recognition mixes up agree:
// ы and и, unstressed о and а, a final й, soft and hard signs and doubled letters
// («цысс» and «цис», «кондратьевой» and «кондратьево» give the same key).
func soundKey(word string) string {
	replacer := strings.NewReplacer("ё", "е", "ы", "и", "о", "а", "ь", "", "ъ", "")
	runes := []rune(replacer.Replace(normalizeWord(word)))
	key := make([]rune, 0, len(runes))
	for _, r := range runes {
		if len(key) == 0 || key[len(key)-1] != r {
			key = append(key, r)
		}
	}
	return strings.TrimSuffix(string(key), "й")
}

// initialMatches reports whether a spoken name fits the initial at position i; an absent name fits any.
func initialMatches(initials string, i int, name string) bool {
	name = normalizeWord(name)
	if name == "" {
		return true
	}
	letters := []rune(initials)
	nameFirst, _ := utf8.DecodeRuneInString(name)
	return i < len(letters) && letters[i] == nameFirst
}

// surnameForms declines a lower-case Russian surname: "борисова" gives "борисовой", "борисову";
// "литвяков" gives "литвякова", "литвякову". The gender is unknown, so a surname ending in a
// consonant is declined as a man's, and indeclinable surnames ("грищенко", "белых") keep one form.
func surnameForms(surname string) []string {
	with := func(stem string, endings ...string) []string {
		forms := []string{surname}
		for _, ending := range endings {
			forms = append(forms, stem+ending)
		}
		return forms
	}
	trim := func(n int) string {
		runes := []rune(surname)
		return string(runes[:len(runes)-n])
	}
	hasSuffix := func(suffixes ...string) bool {
		for _, suffix := range suffixes {
			if strings.HasSuffix(surname, suffix) {
				return true
			}
		}
		return false
	}

	switch {
	case hasSuffix("ова", "ева", "ина", "ына"):
		return with(trim(1), "ой", "у", "ою")
	case hasSuffix("ая"):
		return with(trim(2), "ой", "ую")
	case hasSuffix("ов", "ев", "ин", "ын"):
		return with(surname, "а", "у", "ым", "е")
	case hasSuffix("ий", "ый", "ой"):
		return with(trim(2), "ого", "ому", "им", "ым", "ом")
	case hasSuffix("ых", "их", "о", "е", "и", "у", "ю", "э", "ы"):
		return []string{surname}
	case hasSuffix("а"):
		return with(trim(1), "ы", "и", "е", "у", "ой")
	case hasSuffix("я"):
		return with(trim(1), "и", "е", "ю", "ей")
	case hasSuffix("ь"):
		return with(trim(1), "я", "ю", "ем", "е", "и")
	default:
		return with(surname, "а", "у", "ом", "е")
	}
}

// teacherQueryFromNLU collects the request tokens and the YANDEX.FIO names.
func teacherQueryFromNLU(nlu domain.RequestNLU) TeacherQuery {
	query := TeacherQuery{Words: append([]string(nil), nlu.Tokens...)}
	for _, entity := range nlu.Entities {
		if entity.Type != domain.EntityYandexFio {
			continue
		}
		value, ok := entity.Value.(map[string]interface{})
		if !ok {
			continue
		}
		if lastName, ok := value["last_name"].(string); ok {
			query.Words = append(query.Words, lastName)
		}
		if firstName, ok := value["first_name"].(string); ok && query.FirstName == "" {
			query.FirstName = firstName
		}
		if patronymic, ok := value["patronymic_name"].(string); ok && query.Patronymic == "" {
			query.Patronymic = patronymic
		}
	}
	return query
}
