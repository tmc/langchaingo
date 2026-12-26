package chains

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/internal/httprr"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/llms/openai"
)

// nolint
const MeteoDocs = `BASE URL: https://api.open-meteo.com/

API Documentation
The API endpoint /v1/forecast accepts a geographical coordinate, a list of weather variables and responds with a JSON hourly weather forecast for 7 days. Time always starts at 0:00 today and contains 168 hours. All URL parameters are listed below:

Parameter	Format	Required	Default	Description
latitude, longitude	Floating point	Yes		Geographical WGS84 coordinate of the location
hourly	String array	No		A list of weather variables which should be returned. Values can be comma separated, or multiple &hourly= parameter in the URL can be used.
daily	String array	No		A list of daily weather variable aggregations which should be returned. Values can be comma separated, or multiple &daily= parameter in the URL can be used. If daily weather variables are specified, parameter timezone is required.
current_weather	Bool	No	false	Include current weather conditions in the JSON output.
temperature_unit	String	No	celsius	If fahrenheit is set, all temperature values are converted to Fahrenheit.
windspeed_unit	String	No	kmh	Other wind speed speed units: ms, mph and kn
precipitation_unit	String	No	mm	Other precipitation amount units: inch
timeformat	String	No	iso8601	If format unixtime is selected, all time values are returned in UNIX epoch time in seconds. Please note that all timestamp are in GMT+0! For daily values with unix timestamps, please apply utc_offset_seconds again to get the correct date.
timezone	String	No	GMT	If timezone is set, all timestamps are returned as local-time and data is returned starting at 00:00 local-time. Any time zone name from the time zone database is supported. If auto is set as a time zone, the coordinates will be automatically resolved to the local time zone.
past_days	Integer (0-2)	No	0	If past_days is set, yesterday or the day before yesterday data are also returned.
start_date
end_date	String (yyyy-mm-dd)	No		The time interval to get weather data. A day must be specified as an ISO8601 date (e.g. 2022-06-30).
models	String array	No	auto	Manually select one or more weather models. Per default, the best suitable weather models will be combined.

Hourly Parameter Definition
The parameter &hourly= accepts the following values. Most weather variables are given as an instantaneous value for the indicated hour. Some variables like precipitation are calculated from the preceding hour as an average or sum.

Variable	Valid time	Unit	Description
temperature_2m	Instant	°C (°F)	Air temperature at 2 meters above ground
snowfall	Preceding hour sum	cm (inch)	Snowfall amount of the preceding hour in centimeters. For the water equivalent in millimeter, divide by 7. E.g. 7 cm snow = 10 mm precipitation water equivalent
rain	Preceding hour sum	mm (inch)	Rain from large scale weather systems of the preceding hour in millimeter
showers	Preceding hour sum	mm (inch)	Showers from convective precipitation in millimeters from the preceding hour
weathercode	Instant	WMO code	Weather condition as a numeric code. Follow WMO weather interpretation codes. See table below for details.
snow_depth	Instant	meters	Snow depth on the ground
freezinglevel_height	Instant	meters	Altitude above sea level of the 0°C level
visibility	Instant	meters	Viewing distance in meters. Influenced by low clouds, humidity and aerosols. Maximum visibility is approximately 24 km.`

func TestAPI(t *testing.T) {
	t.Skip("Temporarily skipping due to httprr format issue")
	t.Parallel()
	ctx := context.Background()

	httprr.SkipIfNoCredentialsAndRecordingMissing(t, "OPENAI_API_KEY")

	// Setup HTTP record/replay for both OpenAI and external API calls
	rr := httprr.OpenForTest(t, http.DefaultTransport)
	defer rr.Close()

	// Only run tests in parallel when not recording (to avoid rate limits)
	if rr.Replaying() {
		t.Parallel()
	}

	opts := []openai.Option{
		openai.WithHTTPClient(rr.Client()),
	}
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("test-api-key"))
	}
	llm, err := openai.New(opts...)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	chain := NewAPIChain(llm, rr.Client())
	q := map[string]any{
		"api_docs": MeteoDocs,
		"input":    "What is the weather like right now in Munich, Germany in degrees Fahrenheit?",
	}
	result, err := Call(ctx, chain, q)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	answer, ok := result["answer"].(string)
	if !ok {
		t.Fatal("expected answer to be a string")
	}
	if !strings.Contains(answer, "Munich") {
		t.Fatalf("Expected result to contain the keyword 'Munich'")
	}
}

type apiBodyTransport struct {
	t      *testing.T
	method string
	body   string
}

func (r apiBodyTransport) Do(req *http.Request) (*http.Response, error) {
	r.t.Helper()
	var data []byte
	if req.Body != nil {
		var err error
		data, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	if req.Method != r.method || string(data) != r.body {
		r.t.Errorf("request = %s %q, want %s %q", req.Method, data, r.method, r.body)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("updated"))}, nil
}
func TestAPIChainRequestBodyMethods(t *testing.T) {
	const payload = `{"name":"updated"}`
	tests := []struct {
		name   string
		method string
		body   string
		want   string
	}{
		{name: "get omitted", method: http.MethodGet},
		{name: "get null", method: http.MethodGet, body: "null"},
		{name: "get empty", method: http.MethodGet, body: "{}"},
		{name: "get populated", method: http.MethodGet, body: payload},
		{name: "head empty", method: http.MethodHead, body: "{}"},
		{name: "head populated", method: http.MethodHead, body: payload},
		{name: "options populated", method: http.MethodOptions, body: payload},
		{name: "patch populated", method: http.MethodPatch, body: payload, want: payload},
		{name: "patch omitted", method: http.MethodPatch},
		{name: "patch empty", method: http.MethodPatch, body: "{}"},
		{name: "delete populated", method: http.MethodDelete, body: payload, want: payload},
		{name: "delete empty", method: http.MethodDelete, body: "{}"},
		{name: "post populated", method: http.MethodPost, body: payload, want: payload},
		{name: "post omitted", method: http.MethodPost, want: "null"},
		{name: "put populated", method: http.MethodPut, body: payload, want: payload},
		{name: "put empty", method: http.MethodPut, body: "{}", want: "{}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{"method": tc.method, "url": "https://api.example.test/item/1"}
			if tc.body != "" {
				fields["body"] = json.RawMessage(tc.body)
			}
			request, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			model := fake.NewFakeLLM([]string{string(request), "done"})
			chain := NewAPIChain(model, apiBodyTransport{t, tc.method, tc.want})
			output, err := Call(context.Background(), chain, map[string]any{
				"input": "process item", "api_docs": "Item API",
			})
			if err != nil {
				t.Fatal(err)
			}
			if output["answer"] != "done" {
				t.Errorf("answer = %v", output["answer"])
			}
		})
	}
}
