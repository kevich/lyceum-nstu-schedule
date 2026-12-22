package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"kevich/lyceum-nstu-schedule/domain"
	"kevich/lyceum-nstu-schedule/internal"
	"kevich/lyceum-nstu-schedule/internal/api"
	"os"
	"strings"
	"time"
)

// scheduleTTL is how long a warm function instance reuses the downloaded schedule.
const scheduleTTL = 10 * time.Minute

var (
	scheduleAPI   = api.NewScheduleAPI()
	scheduleCache = internal.NewScheduleCache(scheduleTTL)
	// requestLogger writes JSON lines to stdout, which Yandex Cloud Functions sends to Cloud Logging.
	requestLogger = internal.NewJSONLogger(os.Stdout)
)

// Handler is the Yandex.Alice skill handler entry point
func Handler(ctx context.Context, event domain.Event) (*domain.Response, error) {
	handler := internal.NewAliceHandler(fetchDataAndReturnAliceResponse)
	handler.TeacherFetcher = fetchTeacherResponse
	handler.Logger = requestLogger
	return handler.Handle(ctx, event)
}

func fetchDataAndReturnAliceResponse(ctx context.Context, class string, date string) (string, error) {
	schedule, err := cachedSchedule(ctx)
	if err != nil {
		return "", err
	}
	return internal.FormatScheduleResponse(ctx, schedule, class, date)
}

func fetchTeacherResponse(ctx context.Context, query internal.TeacherQuery, date string) (string, bool, error) {
	schedule, err := cachedSchedule(ctx)
	if err != nil {
		return "", false, err
	}
	return internal.FormatTeacherResponse(ctx, schedule, query, date)
}

func cachedSchedule(ctx context.Context) (domain.Schedule, error) {
	return scheduleCache.Get(ctx, func(ctx context.Context) (domain.Schedule, error) {
		return loadSchedule(ctx, scheduleAPI)
	})
}

func fetchDataAndReturnAliceResponseWithClient(ctx context.Context, class string, date string, apiClient *api.ScheduleAPI) (string, error) {
	schedule, err := loadSchedule(ctx, apiClient)
	if err != nil {
		return "", err
	}
	return internal.FormatScheduleResponse(ctx, schedule, class, date)
}

func loadSchedule(ctx context.Context, apiClient *api.ScheduleAPI) (domain.Schedule, error) {
	jsonData, err := apiClient.ApiGetData(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed getting json: %w", err)
	}
	var input domain.ScheduleDataJSON
	if err := json.Unmarshal(jsonData, &input); err != nil {
		return nil, fmt.Errorf("failed parsing json: %w", err)
	}
	schedule, err := internal.ReformatSchedule(input)
	if err != nil {
		return nil, fmt.Errorf("could not reformat schedule: %w", err)
	}
	return schedule, nil
}

type Config struct {
	Class   string
	Teacher string
	Date    string
}

func parseFlags(args []string) (*Config, error) {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	class := fs.String("class", "7а", "schedule for a class")
	teacher := fs.String("teacher", "", "schedule for a teacher's surname in any case (overrides -class)")
	date := fs.String("date", "", "schedule for a date (DD.MM.YYYY), today if empty")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	return &Config{
		Class:   *class,
		Teacher: *teacher,
		Date:    *date,
	}, nil
}

func runQuery(ctx context.Context, config *Config) (string, error) {
	if config.Teacher == "" {
		return fetchDataAndReturnAliceResponse(ctx, config.Class, config.Date)
	}
	text, found, err := fetchTeacherResponse(ctx, internal.TeacherQuery{Words: strings.Fields(config.Teacher)}, config.Date)
	if err == nil && !found {
		err = fmt.Errorf("teacher %q not in schedule", config.Teacher)
	}
	return text, err
}

func main() {
	config, err := parseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error parsing flags:", err)
		os.Exit(2)
	}
	if config.Date == "" {
		config.Date = time.Now().Format(internal.DateLayout)
	}
	text, err := runQuery(context.Background(), config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	fmt.Print(text)
}
