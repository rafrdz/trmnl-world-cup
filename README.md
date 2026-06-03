# World Cup 2026 — TRMNL Plugin

A [TRMNL](https://usetrmnl.com) private plugin that displays FIFA World Cup 2026 matches, live scores, group standings, and results on your e-ink display. Powered by [football-data.org](https://www.football-data.org/).

## Features

- **Live matches** — highlighted with current score and bold styling
- **Upcoming matches** — scheduled kickoff times (auto-converted to local time) with date column
- **Results** — most recent finished matches with final scores and date column
- **Group standings** — all 12 groups with W/D/L/Pts in a compact grid
- **Multi-panel layout** — full view shows Live, Upcoming, and Results side-by-side with vertical dividers
- **Team crests** — displays team emblems next to country codes (when supported by display)
- Supports all TRMNL mashup layouts: full, half horizontal, half vertical, and quadrant

## Architecture

The plugin uses a **webhook strategy** with a lightweight Go server that acts as middleware:

1. TRMNL calls your webhook server on each refresh interval
2. The server fetches both matches and standings from football-data.org (in parallel)
3. The server merges and transforms the data into a single lightweight JSON response
4. TRMNL renders the response using the Liquid templates

Each user provides their own football-data.org API key via the TRMNL plugin settings. The key is forwarded to the API via the `X-Auth-Token` header — no shared keys.

## Setup

### 1. Get a football-data.org API key

Register for a free API key at [football-data.org/client/register](https://www.football-data.org/client/register). The free tier includes World Cup data.

### 2. Deploy the webhook server

```bash
cd server
go build -o trmnl-wc-server .

# Run the server
PORT=3000 ./trmnl-wc-server
```

Deploy this to any hosting provider (e.g., a VPS, fly.io, Railway, etc.) and note the public URL.

### 3. Install the plugin on TRMNL

1. In the TRMNL web app, go to **Plugins → Private Plugin**
2. Import the plugin from this repository, or manually create it using the files in `src/`
3. Enter your **Webhook URL** (e.g., `https://your-server.com`)
4. Enter your **football-data.org API key**

## Plugin Structure

```
src/
  settings.yml          # Plugin config (webhook URL, headers, form fields)
  shared.liquid         # Shared CSS, JS, and reusable Liquid templates
  full.liquid           # Full-size view (800×480) — multi-panel layout
  half_horizontal.liquid # Half horizontal view (800×240)
  half_vertical.liquid  # Half vertical view (400×480)
  quadrant.liquid       # Quadrant view (400×240)
server/
  main.go               # Go webhook server (merges matches + standings)
  go.mod                # Go module definition
.trmnlp.yml             # Local dev config with sample match data
sandbox_transform.js    # Sandbox transform (passthrough for webhook data)
```

## Local Development

If you have [`trmnlp`](https://github.com/usetrmnl/trmnlp) installed:

```bash
# Install dependencies
bundle install

# Set your API key for local testing
export FOOTBALL_DATA_API_KEY=your-key-here

# Start both the Go server and TRMNL preview
script/dev
```

The dev script starts the Go webhook server and the TRMNL preview server together. The `.trmnlp.yml` file includes sample match data for previewing without an API key or running server.

## Data Source

The webhook server fetches from two [football-data.org v4 API](https://www.football-data.org/documentation/api) endpoints:

- **Matches**: `GET /v4/competitions/WC/matches`
- **Standings**: `GET /v4/competitions/WC/standings`
- **Auth**: `X-Auth-Token` header (per-user API key)
- **Refresh interval**: Every 15 minutes

## License

MIT
