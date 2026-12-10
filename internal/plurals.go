package internal

import (
	"sync"
	"time"

	"github.com/goodsign/monday"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var registerLessonsMessage sync.Once

// LessonsFormatter returns a printer that renders "%d уроков" with the right Russian plural form.
func LessonsFormatter() *message.Printer {
	registerLessonsMessage.Do(func() {
		_ = message.Set(language.Russian, "%d уроков", plural.Selectf(
			1, "%d",
			"=1", "один урок",
			"=2", "два урока",
			"=3", "три урока",
			"=4", "четыре урока",
			"one", "%[1]d урок",
			"few", "%[1]d урока",
			"other", "%[1]d уроков",
		))
	})
	return message.NewPrinter(language.Russian)
}

// FormatDate turns "02.01.2006" into "2 января".
func FormatDate(dateString string) (string, error) {
	date, err := time.Parse(DateLayout, dateString)
	if err != nil {
		return "", err
	}
	return monday.Format(date, "2 January", monday.LocaleRuRU), nil
}
