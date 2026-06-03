package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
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

func TestHealthHandler(t *testing.T) {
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

func TestWebhookHandler_MissingAuthToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/webhook", nil)
	w := httptest.NewRecorder()

	webhookHandler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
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
						Status:   "TIMED",
						UTCDate:  "2026-06-11T19:00:00Z",
						Stage:    "GROUP_STAGE",
						Group:    "GROUP_A",
						Matchday: 1,
						HomeTeam: Team{TLA: "MEX", ShortName: "Mexico", Name: "Mexico", Crest: "https://crests.football-data.org/769.svg"},
						AwayTeam: Team{TLA: "RSA", ShortName: "South Africa", Name: "South Africa", Crest: "https://crests.football-data.org/9396.svg"},
					},
					{
						Status:   "TIMED",
						UTCDate:  "2026-06-12T02:00:00Z",
						Stage:    "GROUP_STAGE",
						Group:    "GROUP_A",
						Matchday: 1,
						HomeTeam: Team{TLA: "KOR", ShortName: "Korea Republic", Name: "South Korea", Crest: "https://crests.football-data.org/772.png"},
						AwayTeam: Team{TLA: "CZE", ShortName: "Czechia", Name: "Czechia", Crest: "https://crests.football-data.org/798.svg"},
					},
					{
						// Knockout match — teams TBD (all null from API, empty strings in Go)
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

func TestWebhookHandler_Success(t *testing.T) {
	withMockAPI(t, func() {
		req := httptest.NewRequest(http.MethodGet, "/webhook", nil)
		req.Header.Set("X-Auth-Token", "test-key")
		w := httptest.NewRecorder()

		webhookHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		var resp WebhookResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}

		// Should have 3 matches: 2 group stage + 1 knockout
		if len(resp.Matches) != 3 {
			t.Fatalf("matches count = %d, want 3", len(resp.Matches))
		}

		// Group stage match: MEX vs RSA
		m0 := resp.Matches[0]
		if m0.HomeTeam.TLA != "MEX" || m0.AwayTeam.TLA != "RSA" {
			t.Errorf("match 0: got %s vs %s, want MEX vs RSA", m0.HomeTeam.TLA, m0.AwayTeam.TLA)
		}
		if m0.HomeTeam.Crest != "https://crests.football-data.org/769.svg" {
			t.Errorf("match 0 home crest = %q", m0.HomeTeam.Crest)
		}
		if m0.Stage != "GROUP_STAGE" || m0.Group != "GROUP_A" {
			t.Errorf("match 0: stage=%q group=%q", m0.Stage, m0.Group)
		}

		// Group stage match: KOR vs CZE (ShortName differs from Name)
		m1 := resp.Matches[1]
		if m1.HomeTeam.TLA != "KOR" || m1.HomeTeam.ShortName != "Korea Republic" {
			t.Errorf("match 1 home: TLA=%q ShortName=%q, want KOR/Korea Republic", m1.HomeTeam.TLA, m1.HomeTeam.ShortName)
		}

		// Knockout TBD match: teams should fall back to TBD
		m2 := resp.Matches[2]
		if m2.HomeTeam.TLA != "TBD" || m2.AwayTeam.TLA != "TBD" {
			t.Errorf("knockout match: home=%q away=%q, want TBD/TBD", m2.HomeTeam.TLA, m2.AwayTeam.TLA)
		}
		if m2.Stage != "LAST_32" {
			t.Errorf("knockout match stage = %q, want LAST_32", m2.Stage)
		}

		// Only TOTAL standings should be included (HOME and AWAY filtered out)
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
		if s.Table[3].Team.TLA != "CZE" || s.Table[3].Points != 0 {
			t.Errorf("4th place: TLA=%q Points=%d, want CZE/0", s.Table[3].Team.TLA, s.Table[3].Points)
		}
	})
}

func TestWebhookHandler_APIError(t *testing.T) {
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	defer mockAPI.Close()

	original := footballAPIBase
	footballAPIBase = mockAPI.URL
	defer func() { footballAPIBase = original }()

	req := httptest.NewRequest(http.MethodGet, "/webhook", nil)
	req.Header.Set("X-Auth-Token", "test-key")
	w := httptest.NewRecorder()

	webhookHandler(w, req)

	if w.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadGateway)
	}
}
