package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type fakeDocker func(*http.Request) string

func (f fakeDocker) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f(req)))}, nil
}

func TestEverythingCreatedCarriesTheOwner(t *testing.T) {
	t.Parallel()

	var labels []string

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		var body struct {
			Labels map[string]string `json:"Labels"`
		}

		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}

		labels = append(labels, body.Labels[Label])

		return "{}"
	})}}

	if err := client.CreateVolume(t.Context(), "volume"); err != nil {
		t.Fatal(err)
	}

	if _, err := client.Create(t.Context(), Spec{Name: "container"}); err != nil {
		t.Fatal(err)
	}

	if want := []string{client.Owner, client.Owner}; !slices.Equal(labels, want) {
		t.Errorf("label values = %q, want %q", labels, want)
	}
}

func TestCleanFindsEveryOwner(t *testing.T) {
	t.Parallel()

	var filters []string

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		filters = append(filters, req.URL.Query().Get("filters"))

		if strings.HasSuffix(req.URL.Path, "/containers/json") {
			return "[]"
		}

		return "{}"
	})}}

	if _, err := client.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}

	current := `{"label":["` + Label + `"]}`
	momus := `{"label":["io.github.phuoctmse.momus"]}`

	if want := []string{current, current, momus, momus}; !slices.Equal(filters, want) {
		t.Errorf("filters = %q, want %q", filters, want)
	}
}

func TestCleanStopsAtTheFirstError(t *testing.T) {
	t.Parallel()

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		switch {
		case strings.Contains(req.URL.Query().Get("filters"), `"`+Label+`"`):
			return "not an answer"
		case strings.HasSuffix(req.URL.Path, "/containers/json"):
			return "[]"
		default:
			return "{}"
		}
	})}}

	if removed, err := client.Clean(t.Context()); err == nil {
		t.Errorf("removed %d and no error, want the error of the first label", removed)
	}
}

func TestCleanRemovesWhatMomusLeft(t *testing.T) {
	t.Parallel()

	const momus = "io.github.phuoctmse.momus"

	containers := map[string]string{"new": Label, "left-by-momus": momus, "foreign": "com.example.other"}
	volumes := map[string]string{"new-data": Label, "momus-data": momus, "foreign-data": "com.example.other"}

	var removals []string

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		if req.Method == http.MethodDelete {
			removals = append(removals, strings.TrimPrefix(req.URL.Path, "/v")+"?"+req.URL.RawQuery)

			return ""
		}

		if strings.HasSuffix(req.URL.Path, "/containers/json") {
			return listed(t, req, "Id", containers)
		}

		return `{"Volumes":` + listed(t, req, "Name", volumes) + `}`
	})}}

	removed, err := client.Clean(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"/containers/new?force=1&v=1", "/volumes/new-data?force=1",
		"/containers/left-by-momus?force=1&v=1", "/volumes/momus-data?force=1",
	}
	if removed != len(want) || !slices.Equal(removals, want) {
		t.Errorf("removed %d: %q, want %q", removed, removals, want)
	}
}

func listed(t *testing.T, req *http.Request, field string, labelOf map[string]string) string {
	t.Helper()

	var filters map[string][]string

	if err := json.Unmarshal([]byte(req.URL.Query().Get("filters")), &filters); err != nil {
		t.Error(err)
	}

	found := []map[string]string{}

	for name, label := range labelOf {
		if !slices.ContainsFunc(filters["label"], func(wanted string) bool { return wanted != label }) {
			found = append(found, map[string]string{field: name})
		}
	}

	encoded, err := json.Marshal(found)
	if err != nil {
		t.Error(err)
	}

	return string(encoded)
}
