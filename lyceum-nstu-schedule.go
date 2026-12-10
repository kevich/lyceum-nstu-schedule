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
	handler.Logger = requestLogger
	return handler.Handle(ctx, event)
}

func fetchDataAndReturnAliceResponse(ctx context.Context, class string, date string) (string, error) {
	schedule, err := scheduleCache.Get(ctx, func(ctx context.Context) (domain.Schedule, error) {
		return loadSchedule(ctx, scheduleAPI)
	})
	if err != nil {
		return "", err
	}
	return internal.FormatScheduleResponse(ctx, schedule, class, date)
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
	Class string
	Date  string
}

func parseFlags(args []string) (*Config, error) {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	class := fs.String("class", "7а", "schedule for a class")
	date := fs.String("date", "", "schedule for a date (DD.MM.YYYY), today if empty")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	return &Config{
		Class: *class,
		Date:  *date,
	}, nil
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
	text, err := fetchDataAndReturnAliceResponse(context.Background(), config.Class, config.Date)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	fmt.Print(text)
}
