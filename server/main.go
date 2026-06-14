package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	footballAPIBase = "https://api.football-data.org/v4"

	httpClient = &http.Client{Timeout: 30 * time.Second}

	defaultRefreshInterval = 15 * time.Minute
	liveRefreshInterval    = 5 * time.Minute
)

// Prometheus metrics
var (
	dataRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "data_requests_total",
			Help: "Total number of data requests",
		},
		[]string{"status"},
	)
	dataDuration = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "data_duration_seconds",
			Help:    "Total data request duration",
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
	prometheus.MustRegister(dataRequestsTotal)
	prometheus.MustRegister(dataDuration)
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
	Status    string          `json:"status"`
	UTCDate   string          `json:"utcDate"`
	LocalTime string          `json:"localTime,omitempty"`
	LocalDate string          `json:"localDate,omitempty"`
	Stage     string          `json:"stage"`
	Group     string          `json:"group"`
	Matchday  int             `json:"matchday"`
	HomeTeam  TransformedTeam `json:"homeTeam"`
	AwayTeam  TransformedTeam `json:"awayTeam"`
	Score     Score           `json:"score"`
}

// cachedMatch stores a transformed match along with its pre-parsed UTC time
// to avoid re-parsing on every data request.
type cachedMatch struct {
	TransformedMatch
	parsedTime time.Time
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

type DataResponse struct {
	Matches   []TransformedMatch `json:"matches"`
	Standings []GroupStanding    `json:"standings"`
}

// matchCache holds pre-fetched and transformed competition data.
type matchCache struct {
	mu             sync.RWMutex
	matches        []cachedMatch
	standings      []GroupStanding
	hasLiveMatches bool
	ready          bool
	lastUpdated    time.Time
	lastError      error
}

func (c *matchCache) snapshot() ([]cachedMatch, []GroupStanding, bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.ready {
		return nil, nil, false, c.lastError
	}
	return c.matches, c.standings, true, nil
}

func (c *matchCache) update(matches []cachedMatch, standings []GroupStanding, hasLive bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.matches = matches
	c.standings = standings
	c.hasLiveMatches = hasLive
	c.ready = true
	c.lastUpdated = time.Now()
	c.lastError = nil
}

func (c *matchCache) setError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastError = err
}

func (c *matchCache) isLive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hasLiveMatches
}

func (c *matchCache) isReady() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ready
}

func (c *matchCache) status() cacheStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := cacheStatus{
		Ready:          c.ready,
		HasLiveMatches: c.hasLiveMatches,
		MatchCount:     len(c.matches),
		GroupCount:     len(c.standings),
	}
	if !c.lastUpdated.IsZero() {
		s.LastUpdated = &c.lastUpdated
	}
	if c.lastError != nil {
		errStr := c.lastError.Error()
		s.LastError = &errStr
	}
	if c.hasLiveMatches {
		s.RefreshInterval = liveRefreshInterval.String()
	} else {
		s.RefreshInterval = defaultRefreshInterval.String()
	}
	return s
}

type cacheStatus struct {
	Ready           bool       `json:"ready"`
	LastUpdated     *time.Time `json:"last_updated,omitempty"`
	LastError       *string    `json:"last_error,omitempty"`
	HasLiveMatches  bool       `json:"has_live_matches"`
	RefreshInterval string     `json:"refresh_interval"`
	MatchCount      int        `json:"match_count"`
	GroupCount      int        `json:"group_count"`
}

var cache = &matchCache{}

func fetchFootballData(endpoint, apiKey string) ([]byte, error) {
	start := time.Now()
	req, err := http.NewRequest("GET", footballAPIBase+endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Auth-Token", apiKey)

	resp, err := httpClient.Do(req)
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

func transformMatches(apiMatches []Match) ([]cachedMatch, bool) {
	matches := make([]cachedMatch, 0, len(apiMatches))
	hasLive := false
	for _, m := range apiMatches {
		parsed, _ := time.Parse(time.RFC3339, m.UTCDate)
		if isLiveStatus(m.Status) {
			hasLive = true
		}
		matches = append(matches, cachedMatch{
			TransformedMatch: TransformedMatch{
				Status:   m.Status,
				UTCDate:  m.UTCDate,
				Stage:    m.Stage,
				Group:    m.Group,
				Matchday: m.Matchday,
				HomeTeam: transformTeam(m.HomeTeam),
				AwayTeam: transformTeam(m.AwayTeam),
				Score:    m.Score,
			},
			parsedTime: parsed,
		})
	}
	return matches, hasLive
}

func transformStandings(apiStandings []Standing) []GroupStanding {
	standings := make([]GroupStanding, 0)
	for _, s := range apiStandings {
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
	return standings
}

func isLiveStatus(status string) bool {
	return status == "IN_PLAY" || status == "PAUSED" || status == "LIVE"
}

// filterMatches returns matches within the date window plus any live matches.
// daysBack/daysAhead define calendar-day boundaries relative to now (truncated to midnight UTC).
// If loc is non-nil, each match's LocalTime is set to the time formatted in that timezone.
func filterMatches(matches []cachedMatch, now time.Time, daysBack, daysAhead int, loc *time.Location) []TransformedMatch {
	midnight := now.UTC().Truncate(24 * time.Hour)
	from := midnight.AddDate(0, 0, -daysBack)
	to := midnight.AddDate(0, 0, daysAhead+1) // +1 to include the full "ahead" day

	filtered := make([]TransformedMatch, 0)
	for _, m := range matches {
		include := false
		if isLiveStatus(m.Status) {
			include = true
		} else if !m.parsedTime.Before(from) && m.parsedTime.Before(to) {
			include = true
		}
		if include {
			tm := m.TransformedMatch
			if loc != nil && !m.parsedTime.IsZero() {
				local := m.parsedTime.In(loc)
				tm.LocalTime = local.Format("15:04")
				tm.LocalDate = local.Format("Jan 02")
			}
			filtered = append(filtered, tm)
		}
	}
	return filtered
}

// refreshCache fetches all competition data and atomically updates the cache.
// On failure, the previous cache is preserved.
func refreshCache(apiKey string) error {
	var (
		matchesBody   []byte
		standingsBody []byte
		matchesErr    error
		standingsErr  error
		wg            sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		matchesBody, matchesErr = fetchFootballData("/competitions/WC/matches", apiKey)
	}()
	go func() {
		defer wg.Done()
		standingsBody, standingsErr = fetchFootballData("/competitions/WC/standings", apiKey)
	}()
	wg.Wait()

	if matchesErr != nil {
		return fmt.Errorf("fetching matches: %w", matchesErr)
	}
	if standingsErr != nil {
		return fmt.Errorf("fetching standings: %w", standingsErr)
	}

	var matchesResp MatchesResponse
	if err := json.Unmarshal(matchesBody, &matchesResp); err != nil {
		return fmt.Errorf("parsing matches: %w", err)
	}

	var standingsResp StandingsResponse
	if err := json.Unmarshal(standingsBody, &standingsResp); err != nil {
		return fmt.Errorf("parsing standings: %w", err)
	}

	matches, hasLive := transformMatches(matchesResp.Matches)
	standings := transformStandings(standingsResp.Standings)
	cache.update(matches, standings, hasLive)

	log.Printf("Cache refreshed: %d matches, %d groups, live=%v", len(matches), len(standings), hasLive)
	return nil
}

// startCacheRefresh runs a background loop that refreshes the cache.
// It uses a shorter interval when live matches are detected.
func startCacheRefresh(apiKey string) {
	// Initial fetch
	if err := refreshCache(apiKey); err != nil {
		log.Printf("Initial cache refresh failed: %v", err)
		cache.setError(err)
	}

	go func() {
		for {
			interval := defaultRefreshInterval
			if cache.isLive() {
				interval = liveRefreshInterval
			}

			time.Sleep(interval)

			if err := refreshCache(apiKey); err != nil {
				log.Printf("Cache refresh failed: %v", err)
				cache.setError(err)
			}
		}
	}()
}

func dataHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	start := time.Now()

	matches, standings, ready, lastErr := cache.snapshot()
	if !ready {
		msg := "Cache not yet populated"
		if lastErr != nil {
			msg = fmt.Sprintf("Cache unavailable: %v", lastErr)
		}
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, msg), http.StatusServiceUnavailable)
		dataRequestsTotal.WithLabelValues("503").Inc()
		dataDuration.Observe(time.Since(start).Seconds())
		return
	}

	daysBack := parseIntParam(r, "days_back", 1)
	daysAhead := parseIntParam(r, "days_ahead", 1)

	var loc *time.Location
	if tz := r.URL.Query().Get("timezone"); tz != "" {
		if parsed, err := time.LoadLocation(tz); err == nil {
			loc = parsed
		}
	}

	filtered := filterMatches(matches, time.Now(), daysBack, daysAhead, loc)

	resp := DataResponse{
		Matches:   filtered,
		Standings: standings,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	dataRequestsTotal.WithLabelValues("200").Inc()
	dataDuration.Observe(time.Since(start).Seconds())
}

func parseIntParam(r *http.Request, name string, defaultVal int) int {
	val := r.URL.Query().Get(name)
	if val == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(val)
	if err != nil || n < 0 {
		return defaultVal
	}
	return n
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if !cache.isReady() {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"status":"unavailable","reason":"cache not ready"}`))
		return
	}
	w.Write([]byte(`{"status":"ok"}`))
}

func cacheStatusHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(cache.status())
}

// ipAllowlist holds the set of allowed IPs, refreshed periodically from TRMNL's API.
type ipAllowlist struct {
	mu      sync.RWMutex
	allowed map[string]bool
}

type trmnlIPResponse struct {
	Data struct {
		IPv4 []string `json:"ipv4"`
		IPv6 []string `json:"ipv6"`
	} `json:"data"`
}

func newIPAllowlist(extraIPs []string) *ipAllowlist {
	al := &ipAllowlist{allowed: make(map[string]bool)}
	for _, ip := range extraIPs {
		ip = strings.TrimSpace(ip)
		if ip != "" {
			al.allowed[ip] = true
		}
	}
	return al
}

func (al *ipAllowlist) refresh() error {
	resp, err := httpClient.Get("https://trmnl.com/api/ips")
	if err != nil {
		return fmt.Errorf("fetching TRMNL IPs: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TRMNL IPs API returned %d", resp.StatusCode)
	}

	var data trmnlIPResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return fmt.Errorf("parsing TRMNL IPs: %w", err)
	}

	al.mu.Lock()
	defer al.mu.Unlock()

	// Keep extra IPs, refresh TRMNL IPs
	newAllowed := make(map[string]bool)
	// Preserve non-TRMNL IPs from previous set by re-reading ALLOWED_IPS
	if extra := os.Getenv("ALLOWED_IPS"); extra != "" {
		for _, ip := range strings.Split(extra, ",") {
			ip = strings.TrimSpace(ip)
			if ip != "" {
				newAllowed[ip] = true
			}
		}
	}
	for _, ip := range data.Data.IPv4 {
		newAllowed[ip] = true
	}
	for _, ip := range data.Data.IPv6 {
		newAllowed[ip] = true
	}
	al.allowed = newAllowed
	log.Printf("IP allowlist refreshed: %d IPs", len(newAllowed))
	return nil
}

func (al *ipAllowlist) contains(ip string) bool {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.allowed[ip]
}

func (al *ipAllowlist) startRefresh() {
	if err := al.refresh(); err != nil {
		log.Printf("Initial IP allowlist refresh failed: %v", err)
	}
	go func() {
		for {
			time.Sleep(1 * time.Hour)
			if err := al.refresh(); err != nil {
				log.Printf("IP allowlist refresh failed: %v", err)
			}
		}
	}()
}

// extractClientIP returns the client IP from the request, checking
// X-Forwarded-For and X-Real-IP headers first (for reverse proxies).
func extractClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// First IP in the chain is the original client
		ip := strings.TrimSpace(strings.Split(xff, ",")[0])
		return ip
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func ipAllowlistMiddleware(al *ipAllowlist, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		clientIP := extractClientIP(r)
		if !al.contains(clientIP) {
			log.Printf("Blocked request from %s", clientIP)
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func main() {
	apiKey := os.Getenv("FOOTBALL_DATA_API_KEY")
	if apiKey == "" {
		log.Fatal("FOOTBALL_DATA_API_KEY environment variable is required")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	startCacheRefresh(apiKey)

	// Set up IP allowlist if ALLOWED_IPS is configured
	var allowlist *ipAllowlist
	if extraIPs := os.Getenv("ALLOWED_IPS"); extraIPs != "" {
		allowlist = newIPAllowlist(strings.Split(extraIPs, ","))
		allowlist.startRefresh()
		log.Println("IP allowlist enabled (TRMNL IPs + ALLOWED_IPS)")
	}

	if allowlist != nil {
		http.HandleFunc("/data", ipAllowlistMiddleware(allowlist, dataHandler))
	} else {
		http.HandleFunc("/data", dataHandler)
	}
	http.HandleFunc("/health", healthHandler)
	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/cache", cacheStatusHandler)

	log.Printf("TRMNL World Cup data server running on port %s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
