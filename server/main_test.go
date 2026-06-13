package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTransformTeam(t *testing.T) {
	tests := []struct {
		name      string
		input     Team
		wantTLA   string
		wantName  string
		wantCrest string
	}{
		{
			name:      "group stage team with all fields",
			input:     Team{TLA: "MEX", ShortName: "Mexico", Name: "Mexico", Crest: "https://crests.football-data.org/769.svg"},
			wantTLA:   "MEX",
			wantName:  "Mexico",
			wantCrest: "https://crests.football-data.org/769.svg",
		},
		{
			name:      "team where shortName differs from name",
			input:     Team{TLA: "KOR", ShortName: "Korea Republic", Name: "South Korea", Crest: "https://crests.football-data.org/772.png"},
			wantTLA:   "KOR",
			wantName:  "Korea Republic",
			wantCrest: "https://crests.football-data.org/772.png",
		},
		{
			name:     "knockout TBD team with all null/empty fields",
			input:    Team{},
			wantTLA:  "TBD",
			wantName: "TBD",
		},
		{
			name:     "missing TLA falls back to ShortName",
			input:    Team{ShortName: "Bosnia-H.", Name: "Bosnia-Herzegovina"},
			wantTLA:  "Bosnia-H.",
			wantName: "Bosnia-H.",
		},
		{
			name:     "missing TLA and ShortName falls back to Name",
			input:    Team{Name: "Bosnia-Herzegovina"},
			wantTLA:  "TBD",
			wantName: "Bosnia-Herzegovina",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := transformTeam(tt.input)
			if got.TLA != tt.wantTLA {
				t.Errorf("TLA = %q, want %q", got.TLA, tt.wantTLA)
			}
			if got.ShortName != tt.wantName {
				t.Errorf("ShortName = %q, want %q", got.ShortName, tt.wantName)
			}
			if got.Crest != tt.wantCrest {
				t.Errorf("Crest = %q, want %q", got.Crest, tt.wantCrest)
			}
		})
	}
}

func TestHealthHandler_CacheReady(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()

	cache.update([]cachedMatch{}, []GroupStanding{}, false)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	healthHandler(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %q, want %q", body["status"], "ok")
	}
}

func TestHealthHandler_CacheNotReady(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()
	*cache = matchCache{}

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	healthHandler(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}

func TestCacheStatusHandler(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()

	cache.update(
		[]cachedMatch{{TransformedMatch: TransformedMatch{Status: "IN_PLAY"}}},
		[]GroupStanding{{Group: "A"}, {Group: "B"}},
		true,
	)

	req := httptest.NewRequest(http.MethodGet, "/cache", nil)
	w := httptest.NewRecorder()

	cacheStatusHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var status cacheStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !status.Ready {
		t.Error("expected ready=true")
	}
	if !status.HasLiveMatches {
		t.Error("expected has_live_matches=true")
	}
	if status.MatchCount != 1 {
		t.Errorf("match_count = %d, want 1", status.MatchCount)
	}
	if status.GroupCount != 2 {
		t.Errorf("group_count = %d, want 2", status.GroupCount)
	}
	if status.RefreshInterval != liveRefreshInterval.String() {
		t.Errorf("refresh_interval = %q, want %q", status.RefreshInterval, liveRefreshInterval.String())
	}
	if status.LastUpdated == nil {
		t.Error("expected last_updated to be set")
	}
	if status.LastError != nil {
		t.Errorf("expected no last_error, got %q", *status.LastError)
	}
}

func TestDataHandler_MethodNotAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/data", nil)
	w := httptest.NewRecorder()

	dataHandler(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func TestDataHandler_CacheNotReady(t *testing.T) {
	// Reset cache to empty state
	oldCache := *cache
	defer func() { *cache = oldCache }()
	*cache = matchCache{}

	req := httptest.NewRequest(http.MethodGet, "/data", nil)
	w := httptest.NewRecorder()

	dataHandler(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}

func newMockAPI(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Auth-Token") != "test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/competitions/WC/matches":
			json.NewEncoder(w).Encode(MatchesResponse{
				Matches: []Match{
					{
						Status:   "FINISHED",
						UTCDate:  "2026-06-11T19:00:00Z",
						Stage:    "GROUP_STAGE",
						Group:    "GROUP_A",
						Matchday: 1,
						HomeTeam: Team{TLA: "MEX", ShortName: "Mexico", Name: "Mexico", Crest: "https://crests.football-data.org/769.svg"},
						AwayTeam: Team{TLA: "RSA", ShortName: "South Africa", Name: "South Africa", Crest: "https://crests.football-data.org/9396.svg"},
					},
					{
						Status:   "IN_PLAY",
						UTCDate:  "2026-06-12T02:00:00Z",
						Stage:    "GROUP_STAGE",
						Group:    "GROUP_A",
						Matchday: 1,
						HomeTeam: Team{TLA: "KOR", ShortName: "Korea Republic", Name: "South Korea", Crest: "https://crests.football-data.org/772.png"},
						AwayTeam: Team{TLA: "CZE", ShortName: "Czechia", Name: "Czechia", Crest: "https://crests.football-data.org/798.svg"},
					},
					{
						Status:   "TIMED",
						UTCDate:  "2026-06-13T19:00:00Z",
						Stage:    "GROUP_STAGE",
						Group:    "GROUP_B",
						Matchday: 1,
						HomeTeam: Team{TLA: "BRA", ShortName: "Brazil", Name: "Brazil"},
						AwayTeam: Team{TLA: "ARG", ShortName: "Argentina", Name: "Argentina"},
					},
					{
						// Knockout match — teams TBD
						Status:  "TIMED",
						UTCDate: "2026-06-28T19:00:00Z",
						Stage:   "LAST_32",
					},
				},
			})
		case "/competitions/WC/standings":
			json.NewEncoder(w).Encode(StandingsResponse{
				Standings: []Standing{
					{
						Type:  "TOTAL",
						Group: "GROUP_A",
						Table: []StandingEntry{
							{Position: 1, Team: Team{TLA: "MEX", ShortName: "Mexico"}, PlayedGames: 1, Won: 1, Draw: 0, Lost: 0, GoalDifference: 1, Points: 3},
							{Position: 2, Team: Team{TLA: "KOR", ShortName: "Korea Republic"}, PlayedGames: 1, Won: 1, Draw: 0, Lost: 0, GoalDifference: 1, Points: 3},
							{Position: 3, Team: Team{TLA: "RSA", ShortName: "South Africa"}, PlayedGames: 1, Won: 0, Draw: 0, Lost: 1, GoalDifference: -1, Points: 0},
							{Position: 4, Team: Team{TLA: "CZE", ShortName: "Czechia"}, PlayedGames: 1, Won: 0, Draw: 0, Lost: 1, GoalDifference: -1, Points: 0},
						},
					},
					{
						Type:  "HOME",
						Group: "GROUP_A",
						Table: []StandingEntry{},
					},
					{
						Type:  "AWAY",
						Group: "GROUP_A",
						Table: []StandingEntry{},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func withMockAPI(t *testing.T, fn func()) {
	t.Helper()
	mock := newMockAPI(t)
	defer mock.Close()

	original := footballAPIBase
	footballAPIBase = mock.URL
	defer func() { footballAPIBase = original }()

	fn()
}

func TestRefreshCache(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()
	*cache = matchCache{}

	withMockAPI(t, func() {
		err := refreshCache("test-key")
		if err != nil {
			t.Fatalf("refreshCache failed: %v", err)
		}

		matches, standings, ready, _ := cache.snapshot()
		if !ready {
			t.Fatal("cache not ready after refresh")
		}
		if len(matches) != 4 {
			t.Fatalf("matches count = %d, want 4", len(matches))
		}
		if len(standings) != 1 {
			t.Fatalf("standings count = %d, want 1 (HOME/AWAY filtered)", len(standings))
		}
		if !cache.isLive() {
			t.Error("hasLiveMatches should be true (IN_PLAY match present)")
		}

		// Verify TBD handling in cached matches
		m3 := matches[3]
		if m3.HomeTeam.TLA != "TBD" || m3.AwayTeam.TLA != "TBD" {
			t.Errorf("knockout match: home=%q away=%q, want TBD/TBD", m3.HomeTeam.TLA, m3.AwayTeam.TLA)
		}
	})
}

func TestRefreshCache_APIError(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()
	*cache = matchCache{}

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	defer mockAPI.Close()

	original := footballAPIBase
	footballAPIBase = mockAPI.URL
	defer func() { footballAPIBase = original }()

	err := refreshCache("test-key")
	if err == nil {
		t.Fatal("expected error from refreshCache")
	}

	_, _, ready, _ := cache.snapshot()
	if ready {
		t.Error("cache should not be ready after failed refresh")
	}
}

func TestRefreshCache_PreservesOnFailure(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()

	// Pre-populate cache
	cache.update(
		[]cachedMatch{{TransformedMatch: TransformedMatch{Status: "FINISHED"}}},
		[]GroupStanding{{Group: "A"}},
		false,
	)

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	defer mockAPI.Close()

	original := footballAPIBase
	footballAPIBase = mockAPI.URL
	defer func() { footballAPIBase = original }()

	err := refreshCache("test-key")
	if err == nil {
		t.Fatal("expected error")
	}

	matches, standings, ready, _ := cache.snapshot()
	if !ready {
		t.Error("cache should still be ready (preserved from before)")
	}
	if len(matches) != 1 || len(standings) != 1 {
		t.Error("previous cache data should be preserved on failure")
	}
}

func TestFilterMatches(t *testing.T) {
	// Reference time: June 12, 2026 at noon UTC
	now := time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC)

	allMatches := []cachedMatch{
		{
			TransformedMatch: TransformedMatch{Status: "FINISHED", UTCDate: "2026-06-10T19:00:00Z"},
			parsedTime:       time.Date(2026, 6, 10, 19, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "FINISHED", UTCDate: "2026-06-11T19:00:00Z"},
			parsedTime:       time.Date(2026, 6, 11, 19, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "IN_PLAY", UTCDate: "2026-06-12T12:00:00Z"},
			parsedTime:       time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "TIMED", UTCDate: "2026-06-12T20:00:00Z"},
			parsedTime:       time.Date(2026, 6, 12, 20, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "TIMED", UTCDate: "2026-06-13T19:00:00Z"},
			parsedTime:       time.Date(2026, 6, 13, 19, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "TIMED", UTCDate: "2026-06-14T19:00:00Z"},
			parsedTime:       time.Date(2026, 6, 14, 19, 0, 0, 0, time.UTC),
		},
	}

	tests := []struct {
		name      string
		daysBack  int
		daysAhead int
		wantCount int
	}{
		{
			name:      "default 1 day back, 1 day ahead",
			daysBack:  1,
			daysAhead: 1,
			// June 11 00:00 to June 14 00:00 → June 11 FINISHED + IN_PLAY (live) + June 12 TIMED + June 13 TIMED
			wantCount: 4,
		},
		{
			name:      "0 days back, 0 days ahead (today only)",
			daysBack:  0,
			daysAhead: 0,
			wantCount: 2, // IN_PLAY + June 12 TIMED
		},
		{
			name:      "2 days back, 2 days ahead",
			daysBack:  2,
			daysAhead: 2,
			// June 10 00:00 to June 15 00:00 → all 6 matches
			wantCount: 6,
		},
		{
			name:      "live matches always included regardless of window",
			daysBack:  0,
			daysAhead: 0,
			wantCount: 2, // IN_PLAY always shows + today's TIMED
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := filterMatches(allMatches, now, tt.daysBack, tt.daysAhead, nil)
			if len(got) != tt.wantCount {
				dates := make([]string, len(got))
				for i, m := range got {
					dates[i] = m.UTCDate + " (" + m.Status + ")"
				}
				t.Errorf("count = %d, want %d. Got: %v", len(got), tt.wantCount, dates)
			}
		})
	}
}

func TestFilterMatches_LiveAlwaysIncluded(t *testing.T) {
	// Live match is far in the past but should still be included
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	matches := []cachedMatch{
		{
			TransformedMatch: TransformedMatch{Status: "IN_PLAY", UTCDate: "2026-06-12T12:00:00Z"},
			parsedTime:       time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC),
		},
		{
			TransformedMatch: TransformedMatch{Status: "PAUSED", UTCDate: "2026-06-12T14:00:00Z"},
			parsedTime:       time.Date(2026, 6, 12, 14, 0, 0, 0, time.UTC),
		},
	}

	got := filterMatches(matches, now, 1, 1, nil)
	if len(got) != 2 {
		t.Errorf("live matches should always be included, got %d", len(got))
	}
}

func TestFilterMatches_TimezoneConversion(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	matches := []cachedMatch{
		{
			TransformedMatch: TransformedMatch{Status: "TIMED", UTCDate: "2026-06-15T18:00:00Z"},
			parsedTime:       time.Date(2026, 6, 15, 18, 0, 0, 0, time.UTC),
		},
	}

	// Without timezone, localTime should be empty
	got := filterMatches(matches, now, 0, 1, nil)
	if len(got) != 1 || got[0].LocalTime != "" {
		t.Errorf("without timezone, localTime should be empty, got %q", got[0].LocalTime)
	}

	// With timezone, localTime and localDate should be converted
	loc, _ := time.LoadLocation("America/Chicago")
	got = filterMatches(matches, now, 0, 1, loc)
	if len(got) != 1 || got[0].LocalTime != "13:00" {
		t.Errorf("with America/Chicago, expected localTime=13:00, got %q", got[0].LocalTime)
	}
	if got[0].LocalDate != "Jun 15" {
		t.Errorf("with America/Chicago, expected localDate=Jun 15, got %q", got[0].LocalDate)
	}
}

func TestDataHandler_WithCache(t *testing.T) {
	oldCache := *cache
	defer func() { *cache = oldCache }()

	withMockAPI(t, func() {
		err := refreshCache("test-key")
		if err != nil {
			t.Fatalf("refreshCache failed: %v", err)
		}

		// Request with large window to get all matches
		req := httptest.NewRequest(http.MethodGet, "/data?days_back=30&days_ahead=30", nil)
		w := httptest.NewRecorder()

		dataHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		var resp DataResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}

		// Should have all 4 matches from mock (large date window)
		if len(resp.Matches) != 4 {
			t.Fatalf("matches count = %d, want 4", len(resp.Matches))
		}

		// MEX vs RSA
		m0 := resp.Matches[0]
		if m0.HomeTeam.TLA != "MEX" || m0.AwayTeam.TLA != "RSA" {
			t.Errorf("match 0: got %s vs %s, want MEX vs RSA", m0.HomeTeam.TLA, m0.AwayTeam.TLA)
		}
		if m0.HomeTeam.Crest != "https://crests.football-data.org/769.svg" {
			t.Errorf("match 0 home crest = %q", m0.HomeTeam.Crest)
		}

		// KOR vs CZE
		m1 := resp.Matches[1]
		if m1.HomeTeam.TLA != "KOR" || m1.HomeTeam.ShortName != "Korea Republic" {
			t.Errorf("match 1 home: TLA=%q ShortName=%q", m1.HomeTeam.TLA, m1.HomeTeam.ShortName)
		}

		// TBD knockout
		m3 := resp.Matches[3]
		if m3.HomeTeam.TLA != "TBD" || m3.AwayTeam.TLA != "TBD" {
			t.Errorf("knockout match: home=%q away=%q, want TBD/TBD", m3.HomeTeam.TLA, m3.AwayTeam.TLA)
		}

		// Standings: only TOTAL type
		if len(resp.Standings) != 1 {
			t.Fatalf("standings count = %d, want 1", len(resp.Standings))
		}
		s := resp.Standings[0]
		if s.Group != "GROUP_A" {
			t.Errorf("group = %q, want GROUP_A", s.Group)
		}
		if len(s.Table) != 4 {
			t.Fatalf("table entries = %d, want 4", len(s.Table))
		}
		if s.Table[0].Team.TLA != "MEX" || s.Table[0].Points != 3 {
			t.Errorf("1st place: TLA=%q Points=%d, want MEX/3", s.Table[0].Team.TLA, s.Table[0].Points)
		}
	})
}

func TestParseIntParam(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		param      string
		defaultVal int
		want       int
	}{
		{"missing param uses default", "/data", "days_back", 1, 1},
		{"valid param", "/data?days_back=3", "days_back", 1, 3},
		{"zero is valid", "/data?days_back=0", "days_back", 1, 0},
		{"negative falls back to default", "/data?days_back=-1", "days_back", 1, 1},
		{"non-numeric falls back to default", "/data?days_back=abc", "days_back", 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.query, nil)
			got := parseIntParam(req, tt.param, tt.defaultVal)
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestIsLiveStatus(t *testing.T) {
	if !isLiveStatus("IN_PLAY") {
		t.Error("IN_PLAY should be live")
	}
	if !isLiveStatus("PAUSED") {
		t.Error("PAUSED should be live")
	}
	if !isLiveStatus("LIVE") {
		t.Error("LIVE should be live")
	}
	if isLiveStatus("FINISHED") {
		t.Error("FINISHED should not be live")
	}
	if isLiveStatus("TIMED") {
		t.Error("TIMED should not be live")
	}
}
