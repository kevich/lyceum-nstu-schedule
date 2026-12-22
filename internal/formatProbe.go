package internal

import "strings"

// TEMPORARY: replies to «формат 1»…«формат 3» with one sample schedule laid out three ways,
// to see which line breaks alice.yandex.ru (a Markdown chat) and the mobile app keep. Remove once decided.

var formatProbeLines = []string{
	"25 декабря будет 7 уроков, начало в 13:05.",
	"1. Разговор о важном.",
	"2. Алгебра.",
	"3. Алгебра.",
	"4. История.",
	"5. Физкультура.",
	"6. Труд (технология), все группы.",
	"7. 1 группа — Английский; 2 группа — Информатика.",
	"Уроки закончатся в 19:00.",
}

var formatProbeReplies = map[string]string{
	// A blank line between lines: a separate Markdown paragraph each.
	"формат 1":    "Вариант 1, пустая строка.\n\n" + strings.Join(formatProbeLines, "\n\n"),
	"формат один": "Вариант 1, пустая строка.\n\n" + strings.Join(formatProbeLines, "\n\n"),
	// Two trailing spaces before the newline: a Markdown hard line break.
	"формат 2":   "Вариант 2, два пробела.  \n" + strings.Join(formatProbeLines, "  \n"),
	"формат два": "Вариант 2, два пробела.  \n" + strings.Join(formatProbeLines, "  \n"),
	// Single newlines; the numbered lines form a Markdown ordered list, with blank lines around it.
	"формат 3":   formatProbeList(),
	"формат три": formatProbeList(),
}

func formatProbeList() string {
	last := len(formatProbeLines) - 1
	return "Вариант 3, нумерованный список.\n\n" + formatProbeLines[0] + "\n\n" +
		strings.Join(formatProbeLines[1:last], "\n") + "\n\n" + formatProbeLines[last]
}
