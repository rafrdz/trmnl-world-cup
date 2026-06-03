package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var footballAPIBase = "https://api.football-data.org/v4"

// Prometheus metrics
var (
	webhookRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "webhook_requests_total",
			Help: "Total number of webhook requests",
		},
		[]string{"status"},
	)
	webhookDuration = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "webhook_duration_seconds",
			Help:    "Total webhook request duration",
			Buckets: prometheus.DefBuckets,
		},
	)
	apiRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "api_requests_total",
			Help: "Total requests to football-data.org",
		},
		[]string{"endpoint", "status"},
	)
	apiDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "api_duration_seconds",
			Help:    "Duration of football-data.org API calls",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"endpoint"},
	)
)

func init() {
	prometheus.MustRegister(webhookRequestsTotal)
	prometheus.MustRegister(webhookDuration)
	prometheus.MustRegister(apiRequestsTotal)
	prometheus.MustRegister(apiDuration)
}

// API response types

type Team struct {
	TLA       string `json:"tla"`
	ShortName string `json:"shortName"`
	Name      string `json:"name"`
	Crest     string `json:"crest"`
}

type Score struct {
	Winner   *string  `json:"winner"`
	FullTime FullTime `json:"fullTime"`
}

type FullTime struct {
	Home *int `json:"home"`
	Away *int `json:"away"`
}

type Match struct {
	Status   string `json:"status"`
	UTCDate  string `json:"utcDate"`
	Stage    string `json:"stage"`
	Group    string `json:"group"`
	Matchday int    `json:"matchday"`
	HomeTeam Team   `json:"homeTeam"`
	AwayTeam Team   `json:"awayTeam"`
	Score    Score  `json:"score"`
}

type MatchesResponse struct {
	Matches []Match `json:"matches"`
}

type StandingEntry struct {
	Position       int  `json:"position"`
	Team           Team `json:"team"`
	PlayedGames    int  `json:"playedGames"`
	Won            int  `json:"won"`
	Draw           int  `json:"draw"`
	Lost           int  `json:"lost"`
	GoalDifference int  `json:"goalDifference"`
	Points         int  `json:"points"`
}

type Standing struct {
	Type  string          `json:"type"`
	Group string          `json:"group"`
	Table []StandingEntry `json:"table"`
}

type StandingsResponse struct {
	Standings []Standing `json:"standings"`
}

// Transformed output types

type TransformedTeam struct {
	TLA       string `json:"tla"`
	ShortName string `json:"shortName"`
	Crest     string `json:"crest,omitempty"`
}

type TransformedMatch struct {
	Status   string          `json:"status"`
	UTCDate  string          `json:"utcDate"`
	Stage    string          `json:"stage"`
	Group    string          `json:"group"`
	Matchday int             `json:"matchday"`
	HomeTeam TransformedTeam `json:"homeTeam"`
	AwayTeam TransformedTeam `json:"awayTeam"`
	Score    Score           `json:"score"`
}

type TableEntry struct {
	Position int             `json:"position"`
	Team     TransformedTeam `json:"team"`
	Played   int             `json:"played"`
	Won      int             `json:"won"`
	Draw     int             `json:"draw"`
	Lost     int             `json:"lost"`
	GD       int             `json:"gd"`
	Points   int             `json:"points"`
}

type GroupStanding struct {
	Group string       `json:"group"`
	Table []TableEntry `json:"table"`
}

type WebhookResponse struct {
	Matches   []TransformedMatch `json:"matches"`
	Standings []GroupStanding    `json:"standings"`
}

func fetchFootballData(endpoint, apiKey string) ([]byte, error) {
	start := time.Now()
	req, err := http.NewRequest("GET", footballAPIBase+endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Auth-Token", apiKey)

	resp, err := http.DefaultClient.Do(req)
	duration := time.Since(start).Seconds()
	if err != nil {
		apiRequestsTotal.WithLabelValues(endpoint, "error").Inc()
		apiDuration.WithLabelValues(endpoint).Observe(duration)
		return nil, err
	}
	defer resp.Body.Close()

	statusLabel := fmt.Sprintf("%d", resp.StatusCode)
	apiRequestsTotal.WithLabelValues(endpoint, statusLabel).Inc()
	apiDuration.WithLabelValues(endpoint).Observe(duration)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, resp.Status)
	}

	return io.ReadAll(resp.Body)
}

func transformTeam(t Team) TransformedTeam {
	tla := t.TLA
	if tla == "" {
		tla = t.ShortName
	}
	if tla == "" {
		tla = "TBD"
	}
	shortName := t.ShortName
	if shortName == "" {
		shortName = t.Name
	}
	if shortName == "" {
		shortName = "TBD"
	}
	return TransformedTeam{
		TLA:       tla,
		ShortName: shortName,
		Crest:     t.Crest,
	}
}

func webhookHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()

	apiKey := r.Header.Get("X-Auth-Token")
	if apiKey == "" {
		webhookRequestsTotal.WithLabelValues("401").Inc()
		webhookDuration.Observe(time.Since(start).Seconds())
		http.Error(w, `{"error":"Missing X-Auth-Token header"}`, http.StatusUnauthorized)
		return
	}

	var (
		matchesBody   []byte
		standingsBody []byte
		matchesErr    error
		standingsErr  error
		wg            sync.WaitGroup
	)

	now := time.Now().UTC()
	dateFrom := now.AddDate(0, 0, -1).Format("2006-01-02")
	dateTo := now.AddDate(0, 0, 1).Format("2006-01-02")
	matchesEndpoint := fmt.Sprintf("/competitions/WC/matches?dateFrom=%s&dateTo=%s", dateFrom, dateTo)

	wg.Add(2)
	go func() {
		defer wg.Done()
		matchesBody, matchesErr = fetchFootballData(matchesEndpoint, apiKey)
	}()
	go func() {
		defer wg.Done()
		standingsBody, standingsErr = fetchFootballData("/competitions/WC/standings", apiKey)
	}()
	wg.Wait()

	if matchesErr != nil {
		webhookRequestsTotal.WithLabelValues("502").Inc()
		webhookDuration.Observe(time.Since(start).Seconds())
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, matchesErr.Error()), http.StatusBadGateway)
		return
	}
	if standingsErr != nil {
		webhookRequestsTotal.WithLabelValues("502").Inc()
		webhookDuration.Observe(time.Since(start).Seconds())
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, standingsErr.Error()), http.StatusBadGateway)
		return
	}

	var matchesResp MatchesResponse
	if err := json.Unmarshal(matchesBody, &matchesResp); err != nil {
		webhookRequestsTotal.WithLabelValues("500").Inc()
		webhookDuration.Observe(time.Since(start).Seconds())
		http.Error(w, `{"error":"Failed to parse matches"}`, http.StatusInternalServerError)
		return
	}

	var standingsResp StandingsResponse
	if err := json.Unmarshal(standingsBody, &standingsResp); err != nil {
		webhookRequestsTotal.WithLabelValues("500").Inc()
		webhookDuration.Observe(time.Since(start).Seconds())
		http.Error(w, `{"error":"Failed to parse standings"}`, http.StatusInternalServerError)
		return
	}

	// Transform matches
	matches := make([]TransformedMatch, 0, len(matchesResp.Matches))
	for _, m := range matchesResp.Matches {
		matches = append(matches, TransformedMatch{
			Status:   m.Status,
			UTCDate:  m.UTCDate,
			Stage:    m.Stage,
			Group:    m.Group,
			Matchday: m.Matchday,
			HomeTeam: transformTeam(m.HomeTeam),
			AwayTeam: transformTeam(m.AwayTeam),
			Score:    m.Score,
		})
	}

	// Transform standings (only TOTAL type)
	standings := make([]GroupStanding, 0)
	for _, s := range standingsResp.Standings {
		if s.Type != "TOTAL" {
			continue
		}
		table := make([]TableEntry, 0, len(s.Table))
		for _, entry := range s.Table {
			table = append(table, TableEntry{
				Position: entry.Position,
				Team:     transformTeam(entry.Team),
				Played:   entry.PlayedGames,
				Won:      entry.Won,
				Draw:     entry.Draw,
				Lost:     entry.Lost,
				GD:       entry.GoalDifference,
				Points:   entry.Points,
			})
		}
		standings = append(standings, GroupStanding{
			Group: s.Group,
			Table: table,
		})
	}

	resp := WebhookResponse{
		Matches:   matches,
		Standings: standings,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	webhookRequestsTotal.WithLabelValues("200").Inc()
	webhookDuration.Observe(time.Since(start).Seconds())
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"status":"ok"}`))
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	http.HandleFunc("/webhook", webhookHandler)
	http.HandleFunc("/health", healthHandler)
	http.Handle("/metrics", promhttp.Handler())

	log.Printf("TRMNL World Cup webhook server running on port %s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
