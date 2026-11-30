package mygram

import (
	"testing"
)

// Queries without search text (QueryMatchAll), the presence filters and the
// pre-send refusal of blank search text (MygramDB >= v1.14).

func TestSearchMatchAllSendsNoExpression(t *testing.T) {
	cases := []struct {
		name string
		opts SearchOptions
		want string
	}{
		{"bare", SearchOptions{QueryMode: QueryMatchAll}, "SEARCH threads LIMIT 1000"},
		{
			"filters and not terms",
			SearchOptions{
				QueryMode: QueryMatchAll,
				NotTerms:  []string{"spam"},
				Filters:   map[string]string{"status": "1"},
				Limit:     20,
				Offset:    40,
			},
			"SEARCH threads NOT spam FILTER status = 1 LIMIT 40,20",
		},
		{
			"primary key order",
			SearchOptions{QueryMode: QueryMatchAll, SortPrimaryKey: PrimaryKeySortAsc, Limit: 10},
			"SEARCH threads SORT ASC LIMIT 10",
		},
		{
			"sort column",
			SearchOptions{QueryMode: QueryMatchAll, SortColumn: "created_at", SortDesc: true, Limit: 10},
			"SEARCH threads SORT created_at DESC LIMIT 10",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, srv := connectRecording(t, "OK RESULTS 0\r\n")
			if _, err := c.Search("threads", "", tc.opts); err != nil {
				t.Fatalf("Search: %v", err)
			}
			if got := srv.lastCommand(); got != tc.want {
				t.Errorf("command = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCountMatchAllSendsNoExpression(t *testing.T) {
	cases := []struct {
		name string
		opts CountOptions
		want string
	}{
		{"bare", CountOptions{QueryMode: QueryMatchAll}, "COUNT threads"},
		{
			"filters",
			CountOptions{
				QueryMode:        QueryMatchAll,
				Filters:          map[string]string{"status": "1"},
				FilterConditions: []FilterCondition{{Key: "created_at", Op: FilterLessThan, Value: "2026-01-01"}},
			},
			"COUNT threads FILTER status = 1 FILTER created_at < 2026-01-01",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, srv := connectRecording(t, "OK COUNT 7\r\n")
			resp, err := c.Count("threads", "", tc.opts)
			if err != nil {
				t.Fatalf("Count: %v", err)
			}
			if resp.Count != 7 {
				t.Errorf("Count = %d, want 7", resp.Count)
			}
			if got := srv.lastCommand(); got != tc.want {
				t.Errorf("command = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPresenceFiltersSendNoValue(t *testing.T) {
	conditions := []FilterCondition{
		{Key: "deleted_at", Op: FilterIsNull},
		{Key: "cid", Op: FilterIsNotNull},
	}

	c, srv := connectRecording(t, "OK RESULTS 0\r\n")
	if _, err := c.Search("threads", "go", SearchOptions{FilterConditions: conditions, Limit: 5}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got, want := srv.lastCommand(), "SEARCH threads go FILTER deleted_at IS NULL FILTER cid IS NOT NULL LIMIT 5"; got != want {
		t.Errorf("command = %q, want %q", got, want)
	}

	c, srv = connectRecording(t, "OK COUNT 0\r\n")
	if _, err := c.Count("threads", "", CountOptions{QueryMode: QueryMatchAll, FilterConditions: conditions}); err != nil {
		t.Fatalf("Count: %v", err)
	}
	if got, want := srv.lastCommand(), "COUNT threads FILTER deleted_at IS NULL FILTER cid IS NOT NULL"; got != want {
		t.Errorf("command = %q, want %q", got, want)
	}

	c, srv = connectRecording(t, "OK FACET 0\r\n\r\n")
	if _, err := c.Facet("threads", "status", FacetOptions{FilterConditions: conditions[:1]}); err != nil {
		t.Fatalf("Facet: %v", err)
	}
	if got, want := srv.lastCommand(), "FACET threads status FILTER deleted_at IS NULL"; got != want {
		t.Errorf("command = %q, want %q", got, want)
	}
}

// U+200B is not White_Space, so it is search text and reaches the wire.
func TestSearchZeroWidthSpaceIsSearchText(t *testing.T) {
	c, srv := connectRecording(t, "OK RESULTS 0\r\n")
	if _, err := c.Search("threads", "\u200b", SearchOptions{Limit: 1}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got, want := srv.lastCommand(), "SEARCH threads \u200b LIMIT 1"; got != want {
		t.Errorf("command = %q, want %q", got, want)
	}
}

// Every refusal must happen before the client dials: the address is
// unreachable, so a request that got past validation reports a connection
// error instead of a ValidationError.
func expectValidationError(t *testing.T, err error) {
	t.Helper()
	if _, ok := err.(*ValidationError); !ok {
		t.Fatalf("expected *ValidationError, got %T (%v)", err, err)
	}
}

var blankQueries = []string{"", " ", "   ", "\u3000", "\u0085", "\u2003\u00a0", " \u205f\u3000"}

func TestSearchRefusesBlankQueryOutsideMatchAll(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for _, mode := range []QueryMode{QueryLiteral, QueryBoolean} {
		for _, q := range blankQueries {
			_, err := c.Search("threads", q, SearchOptions{QueryMode: mode})
			expectValidationError(t, err)
		}
	}
}

func TestCountRefusesBlankQueryOutsideMatchAll(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for _, mode := range []QueryMode{QueryLiteral, QueryBoolean} {
		for _, q := range blankQueries {
			_, err := c.Count("threads", q, CountOptions{QueryMode: mode})
			expectValidationError(t, err)
		}
	}
}

func TestSearchRawRefusesBlankExpression(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for _, q := range blankQueries {
		_, err := c.SearchRaw("threads", q, SearchRawOptions{})
		expectValidationError(t, err)
	}
}

func TestMatchAllRefusesQueryText(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for _, q := range []string{"go", " ", "\u3000"} {
		_, err := c.Search("threads", q, SearchOptions{QueryMode: QueryMatchAll})
		expectValidationError(t, err)
		_, err = c.Count("threads", q, CountOptions{QueryMode: QueryMatchAll})
		expectValidationError(t, err)
	}
}

func TestMatchAllRefusesClausesThatNeedSearchText(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for name, opts := range map[string]SearchOptions{
		"highlight": {QueryMode: QueryMatchAll, Highlight: &HighlightOptions{}},
		"fuzzy":     {QueryMode: QueryMatchAll, Fuzzy: 1},
		"score":     {QueryMode: QueryMatchAll, SortColumn: "_score"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := c.Search("threads", "", opts)
			expectValidationError(t, err)
		})
	}
	_, err := c.SearchWithHighlights("threads", "", SearchOptions{QueryMode: QueryMatchAll})
	expectValidationError(t, err)
}

func TestPresenceFilterRefusesValue(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	for _, op := range []FilterOp{FilterIsNull, FilterIsNotNull} {
		conditions := []FilterCondition{{Key: "deleted_at", Op: op, Value: "x"}}
		_, err := c.Search("threads", "go", SearchOptions{FilterConditions: conditions})
		expectValidationError(t, err)
		_, err = c.Count("threads", "", CountOptions{QueryMode: QueryMatchAll, FilterConditions: conditions})
		expectValidationError(t, err)
		_, err = c.Facet("threads", "status", FacetOptions{FilterConditions: conditions})
		expectValidationError(t, err)
	}
}

func TestCountEnforcesQueryLength(t *testing.T) {
	c := NewClient("127.0.0.1:1")
	c.config.MaxQueryLength = 4
	_, err := c.Count("threads", "", CountOptions{
		QueryMode: QueryMatchAll,
		Filters:   map[string]string{"status": "1"},
	})
	expectValidationError(t, err)
}

func TestParseInfoResponseReadinessReason(t *testing.T) {
	info, err := parseInfoResponse("OK INFO\n\n# Server\nversion: 1.13.0\ndata_initialized: false\n" +
		"readiness: not_ready\nreadiness_reason: Initial load is in progress\n\nEND")
	if err != nil {
		t.Fatal(err)
	}
	if info.ReadinessReason != "Initial load is in progress" {
		t.Errorf("ReadinessReason = %q", info.ReadinessReason)
	}

	info, err = parseInfoResponse("OK INFO\n\n# Server\nversion: 1.13.0\nreadiness: ready\n\nEND")
	if err != nil {
		t.Fatal(err)
	}
	if info.ReadinessReason != "" {
		t.Errorf("ready server reported ReadinessReason %q", info.ReadinessReason)
	}
}
