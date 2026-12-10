package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const BaseUrl = "https://lyceum.nstu.ru"

// DefaultTimeout bounds a single HTTP request; Alice expects an answer within a few seconds.
const DefaultTimeout = 2 * time.Second

var (
	dataFileRe  = regexp.MustCompile(`src="(nika_data[^"]*\.js)"`)
	dataStartRe = regexp.MustCompile(`NIKA\s*=\s*`)
)

type ScheduleAPI struct {
	Client  *http.Client
	BaseURL string
}

// NewScheduleAPI returns a client for the lyceum site with a request timeout.
func NewScheduleAPI() *ScheduleAPI {
	return &ScheduleAPI{Client: &http.Client{Timeout: DefaultTimeout}, BaseURL: BaseUrl}
}

func (a *ScheduleAPI) url(path string) string {
	return strings.TrimRight(a.BaseURL, "/") + "/rasp/" + path
}

func (a *ScheduleAPI) get(ctx context.Context, url string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request %s: %w", url, err)
	}
	response, err := a.Client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	if response.Body == nil {
		return nil, fmt.Errorf("could not get schedule body")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: unexpected status %s", url, response.Status)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return body, nil
}

// ApiGetData downloads the schedule page, finds the NIKA data file it references
// and returns the JSON value assigned to NIKA in it.
func (a *ScheduleAPI) ApiGetData(ctx context.Context) ([]byte, error) {
	page, err := a.get(ctx, a.url("schedule.html"))
	if err != nil {
		return nil, err
	}
	matches := dataFileRe.FindSubmatch(page)
	if matches == nil {
		return nil, fmt.Errorf("could not find schedule file")
	}

	script, err := a.get(ctx, a.url(string(matches[1])))
	if err != nil {
		return nil, err
	}
	start := dataStartRe.FindIndex(script)
	if start == nil {
		return nil, fmt.Errorf("could not find schedule data")
	}
	// Decode exactly one JSON value, so whatever follows it in the script is ignored.
	var data json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(script[start[1]:])).Decode(&data); err != nil {
		return nil, fmt.Errorf("could not parse schedule data: %w", err)
	}
	return data, nil
}
